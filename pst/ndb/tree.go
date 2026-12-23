package ndb

import (
	"cmp"
	"io"
	"slices"
	"sort"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// subnodesWhole reports whether [File.Subnodes] gives every entry of the tree
// at id: every block reads, none is cut off by a limit, and no identifier is
// there twice. A writer that rebuilds the tree from that list would otherwise
// free what the list leaves out.
func (f *File) subnodesWhole(id BID) (bool, error) {
	if id == 0 {
		return true, nil
	}
	read := func(id BID) (SubnodeBlock, bool, error) {
		b, ok, err := f.Block(id)
		if !ok || err != nil {
			return SubnodeBlock{}, false, err
		}
		raw, err := f.ReadBlock(b)
		if raw == nil || err != nil {
			return SubnodeBlock{}, false, err
		}
		t, ok, defects := ParseSubnodeBlock(raw, f.header.Layout)
		return t, ok && len(defects) == 0, nil
	}
	root, ok, err := read(id)
	if !ok || err != nil {
		return false, err
	}
	nids, listed := map[NID]bool{}, map[BID]bool{}
	add := func(entries []Subnode) bool {
		for _, e := range entries {
			if nids[e.NID] || len(nids) >= f.limits.MaxSubnodes {
				return false
			}
			nids[e.NID] = true
		}
		return true
	}
	if !add(root.Entries) {
		return false, nil
	}
	for _, c := range root.Children {
		if listed[c] {
			return false, nil
		}
		listed[c] = true
		leaf, ok, err := read(c)
		if !ok || err != nil || leaf.Level != 0 || !add(leaf.Entries) {
			return false, err
		}
	}
	return true, nil
}

// DataTreeBlock is the content of an XBLOCK or XXBLOCK (MS-PST section
// 2.2.2.8.3.2).
type DataTreeBlock struct {
	// Level is 1 for an XBLOCK, whose children are data blocks, and 2 for an
	// XXBLOCK, whose children are XBLOCKs.
	Level int
	// Total is the number of data bytes below, as the block states it.
	Total    uint32
	Children []BID
}

// ParseDataTreeBlock reads the data of an internal block of a data tree. ok is
// false when it is not one.
func ParseDataTreeBlock(b []byte, layout Layout) (t DataTreeBlock, ok bool, defects []item.Defect) {
	report := func(c item.Code) { defects = append(defects, defect(c, -1)) }
	if len(b) < 8 || b[0] != 1 || b[1] == 0 {
		report(DefectDataTreeBadHeader)
		return t, false, defects
	}
	if b[1] > 2 {
		report(DefectDataTreeTooDeep)
		return t, false, defects
	}
	w := layout.geometry().idSize
	count := int(le.Uint16(b[2:]))
	if count > (len(b)-8)/w {
		report(DefectDataTreeBadHeader)
		return t, false, defects
	}
	t = DataTreeBlock{Level: int(b[1]), Total: le.Uint32(b[4:]), Children: make([]BID, count)}
	for i := range t.Children {
		t.Children[i] = readID(b[8+i*w:], w)
	}
	return t, true, nil
}

func readID(b []byte, w int) BID {
	if w == 4 {
		return BID(le.Uint32(b))
	}
	return BID(le.Uint64(b))
}

// Data is the data of a node: one block, or the blocks an XBLOCK or XXBLOCK
// lists. It reads blocks as they are asked for. It is safe for concurrent use,
// and is an [item.Content].
type Data struct {
	f      *File
	blocks []dataBlock
	size   int64
	// short reports that part of the data the tree stands for is not there.
	short bool

	mu     sync.Mutex
	cached int // index of the block in cache
	cache  []byte
}

type dataBlock struct {
	id  BID
	end int64 // offset in the data just past this block
}

var _ item.Content = (*Data)(nil)

// Data returns the data whose root block is id; 0 is no data. A block that is
// missing or unreadable keeps its place, with no bytes. The error is an I/O
// failure only.
func (f *File) Data(id BID) (*Data, error) {
	d := &Data{f: f, cached: -1}
	if id == 0 {
		return d, nil
	}
	if !id.IsInternal() {
		b, ok, err := f.lookup(id)
		if err != nil {
			return nil, err
		}
		if !ok {
			d.short = true
			return d, nil
		}
		err = d.add(b)
		d.short = d.size == 0 && b.Size != 0
		return d, err
	}
	root, ok, err := f.dataTreeBlock(id, DefectBlockNotFound)
	if !ok || err != nil {
		d.short = true
		return d, err
	}
	full := false
	listed := map[BID]bool{}
	leaves := func(ids []BID) error {
		for _, c := range ids {
			if len(d.blocks) >= f.limits.MaxDataTreeBlocks {
				f.report(DefectDataTreeTooLarge, -1)
				full = true
				return nil
			}
			if c.IsInternal() {
				f.report(DefectDataTreeBadHeader, -1)
				continue
			}
			b, ok, err := f.Block(c)
			if err != nil {
				return err
			}
			if listed[c] {
				n := 0
				if ok {
					if n, err = f.dataLength(b); err != nil {
						return err
					}
				}
				if n == 0 || d.size+int64(n) > f.repeatable() {
					f.report(DefectDataTreeTooLarge, -1)
					full = true
					return nil
				}
			}
			listed[c] = true
			if !ok {
				f.report(DefectDataTreeChildMissing, -1)
				d.blocks = append(d.blocks, dataBlock{0, d.size})
				continue
			}
			if err := d.add(b); err != nil {
				return err
			}
		}
		return nil
	}
	if root.Level == 1 {
		err = leaves(root.Children)
	} else {
		for _, c := range root.Children {
			if full {
				break
			}
			x, ok, err := f.dataTreeBlock(c, DefectDataTreeChildMissing)
			if err != nil {
				return nil, err
			}
			if !ok {
				d.short = true
				if f.index != nil {
					break
				}
				continue
			}
			if x.Level != 1 {
				f.report(DefectDataTreeBadHeader, -1)
				continue
			}
			if err := leaves(x.Children); err != nil {
				return nil, err
			}
			if full {
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if !full && int64(root.Total) != d.size {
		f.report(DefectDataTreeSizeMismatch, -1)
		d.short = d.short || int64(root.Total) > d.size
	}
	previous := int64(0)
	for _, b := range d.blocks {
		d.short = d.short || b.end == previous
		previous = b.end
	}
	d.short = d.short || full
	return d, nil
}

func (f *File) dataTreeBlock(id BID, missing item.Code) (DataTreeBlock, bool, error) {
	b, ok, err := f.Block(id)
	if err != nil {
		return DataTreeBlock{}, false, err
	}
	if !ok {
		f.report(missing, -1)
		return DataTreeBlock{}, false, nil
	}
	raw, err := f.ReadBlock(b)
	if raw == nil || err != nil {
		return DataTreeBlock{}, false, err
	}
	t, ok, defects := ParseDataTreeBlock(raw, f.header.Layout)
	for _, d := range defects {
		f.report(d.Code, b.Offset)
	}
	return t, ok, nil
}

func (d *Data) add(b Block) error {
	n, err := d.f.dataLength(b)
	if err != nil {
		return err
	}
	if n == 0 {
		// Reading it says why it holds nothing.
		if _, err := d.f.ReadBlock(b); err != nil {
			return err
		}
	}
	d.size += int64(n)
	d.blocks = append(d.blocks, dataBlock{b.BID, d.size})
	return nil
}

// Size returns the number of bytes of the data. The error is always nil.
func (d *Data) Size() (int64, error) { return d.size, nil }

// Incomplete reports that part of the data is not there: a block is missing or
// unreadable, the tree states another length, or what it lists was cut.
func (d *Data) Incomplete() bool { return d.short }

// repeatable is how far a data tree that lists a block again is followed: as
// far as the file holds, or, where blocks are compressed, can expand to. A
// small file would otherwise describe any length.
func (f *File) repeatable() int64 {
	if f.header.Layout == Unicode4K {
		return max(min(f.size, 1<<55)*32, 64<<20)
	}
	return f.size
}

// Len returns the number of bytes of the data.
func (d *Data) Len() int64 { return d.size }

// Blocks returns the number of data blocks.
func (d *Data) Blocks() int { return len(d.blocks) }

// BlockSize returns the length of data block i, which must be below Blocks.
func (d *Data) BlockSize(i int) int {
	if i == 0 {
		return int(d.blocks[0].end)
	}
	return int(d.blocks[i].end - d.blocks[i-1].end)
}

// BlockID returns the identifier of data block i; ok is false when i is out of
// range or the block is missing.
func (d *Data) BlockID(i int) (id BID, ok bool) {
	if i < 0 || i >= len(d.blocks) || d.blocks[i].id == 0 {
		return 0, false
	}
	return d.blocks[i].id, true
}

// Block returns data block i, or nil when it is out of range or cannot be read.
// The caller must not modify the result.
func (d *Data) Block(i int) ([]byte, error) {
	if i < 0 || i >= len(d.blocks) || d.BlockSize(i) == 0 {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cached == i {
		return d.cache, nil
	}
	b, err := d.f.BlockData(d.blocks[i].id)
	if err != nil {
		return nil, err
	}
	d.cached, d.cache = i, b
	return b, nil
}

// ReadAt implements io.ReaderAt over the data. A block that can no longer be
// read ends the data with [io.ErrUnexpectedEOF].
func (d *Data) ReadAt(p []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	i := sort.Search(len(d.blocks), func(i int) bool { return d.blocks[i].end > off })
	for n < len(p) {
		if i >= len(d.blocks) {
			return n, io.EOF
		}
		size := d.BlockSize(i)
		if size == 0 {
			i++
			continue
		}
		b, err := d.Block(i)
		if err != nil {
			return n, err
		}
		if len(b) != size {
			return n, io.ErrUnexpectedEOF
		}
		at := off + int64(n) - (d.blocks[i].end - int64(size))
		n += copy(p[n:], b[at:])
		i++
	}
	return n, nil
}

// section reads the data. It tells its length, so that the whole can be read
// into one buffer.
type section struct{ *io.SectionReader }

func (section) Close() error { return nil }

// Open returns a reader of the data from its start.
func (d *Data) Open() (io.ReadCloser, error) {
	return section{io.NewSectionReader(d, 0, d.size)}, nil
}

// Subnode is an entry of a subnode tree (MS-PST section 2.2.2.8.3.3).
type Subnode struct {
	NID       NID
	Data, Sub BID
}

// Subnodes is the entries of a subnode tree, in NID order.
type Subnodes []Subnode

// Find returns the entry with the identifier id.
func (s Subnodes) Find(id NID) (Subnode, bool) {
	i, ok := slices.BinarySearchFunc(s, id, func(e Subnode, id NID) int { return cmp.Compare(e.NID, id) })
	if !ok {
		return Subnode{}, false
	}
	return s[i], true
}

// SubnodeBlock is the content of an SLBLOCK or SIBLOCK.
type SubnodeBlock struct {
	// Level is 0 for an SLBLOCK, which holds Entries, and 1 for an SIBLOCK,
	// which holds Children.
	Level    int
	Entries  []Subnode
	Children []BID
}

// ParseSubnodeBlock reads the data of an internal block of a subnode tree. ok
// is false when it is not one.
func ParseSubnodeBlock(b []byte, layout Layout) (t SubnodeBlock, ok bool, defects []item.Defect) {
	bad := []item.Defect{defect(DefectSubnodeBadHeader, -1)}
	w := layout.geometry().idSize
	// The entries follow the four header bytes, padded to 8 in the 64-bit
	// forms.
	if len(b) < w || b[0] != 2 || b[1] > 1 {
		return t, false, bad
	}
	t.Level = int(b[1])
	count := int(le.Uint16(b[2:]))
	size := 3 * w
	if t.Level == 1 {
		size = 2 * w
	}
	if count > (len(b)-w)/size {
		return SubnodeBlock{}, false, bad
	}
	for i := range count {
		e := b[w+i*size:]
		if t.Level == 1 {
			t.Children = append(t.Children, readID(e[w:], w))
		} else {
			t.Entries = append(t.Entries, Subnode{NID(readID(e, w)), readID(e[w:], w), readID(e[2*w:], w)})
		}
	}
	return t, true, nil
}

// Subnodes reads the subnode tree whose root block is id; 0 is no tree. The
// error is an I/O failure only.
func (f *File) Subnodes(id BID) (Subnodes, error) {
	if id == 0 {
		return nil, nil
	}
	read := func(id BID, missing item.Code) (SubnodeBlock, bool, error) {
		b, ok, err := f.Block(id)
		if err != nil {
			return SubnodeBlock{}, false, err
		}
		if !ok {
			f.report(missing, -1)
			return SubnodeBlock{}, false, nil
		}
		raw, err := f.ReadBlock(b)
		if raw == nil || err != nil {
			return SubnodeBlock{}, false, err
		}
		t, ok, defects := ParseSubnodeBlock(raw, f.header.Layout)
		for _, d := range defects {
			f.report(d.Code, b.Offset)
		}
		return t, ok, nil
	}
	root, ok, err := read(id, DefectBlockNotFound)
	if !ok || err != nil {
		return nil, err
	}
	var all Subnodes
	full := false
	add := func(entries []Subnode) {
		if room := f.limits.MaxSubnodes - len(all); len(entries) > room {
			f.report(DefectSubnodeTooLarge, -1)
			entries, full = entries[:room], true
		}
		all = append(all, entries...)
	}
	add(root.Entries)
	listed := map[BID]bool{}
	for _, c := range root.Children {
		if full {
			break
		}
		if listed[c] {
			// Its entries are in the list already.
			f.report(DefectSubnodeTooLarge, -1)
			continue
		}
		listed[c] = true
		leaf, ok, err := read(c, DefectSubnodeChildMissing)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if leaf.Level != 0 {
			f.report(DefectSubnodeBadHeader, -1)
			continue
		}
		add(leaf.Entries)
	}
	// Lookups need the order the format requires; a tree that breaks it still
	// gives all its entries, the first of equal ones winning.
	byNID := func(a, b Subnode) int { return cmp.Compare(a.NID, b.NID) }
	if !slices.IsSortedFunc(all, byNID) {
		slices.SortStableFunc(all, byNID)
	}
	return slices.CompactFunc(all, func(a, b Subnode) bool { return a.NID == b.NID }), nil
}
