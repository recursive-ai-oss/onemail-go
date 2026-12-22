package ndb

import (
	"io"
	"iter"
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/internal/filelock"
)

// File is the node database of one store. It is safe for concurrent use if its
// io.ReaderAt is, as *os.File and *bytes.Reader are.
type File struct {
	r      io.ReaderAt
	size   int64
	closer io.Closer
	header Header
	limits Limits
	log    *defectLog

	// live is the editor whose changes this view shows, or nil.
	live *Editor
	// index, when not nil, takes the place of the B-trees.
	index *index

	mu    sync.Mutex
	pages map[pageKey]*BTreePage
}

// cachedPages bounds the B-tree pages kept in memory.
const cachedPages = 256

type pageKey struct {
	ref   BREF
	typ   PageType
	level int
}

// Open opens the named store for reading. Close it when done.
func Open(name string, opts ...Option) (*File, error) {
	o, err := filelock.OpenReader(name)
	if err != nil {
		return nil, err
	}
	info, err := o.Stat()
	if err != nil {
		o.Close()
		return nil, err
	}
	f, err := NewFile(o, info.Size(), opts...)
	if err != nil {
		o.Close()
		return nil, err
	}
	f.closer = o
	return f, nil
}

// NewFile reads a store of size bytes from r. It returns [ErrFormat] when there
// is no usable header.
func NewFile(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	limits := newLimits(opts)
	f := &File{r: r, size: max(size, 0), limits: limits, log: &defectLog{max: limits.MaxDefects}}
	head := make([]byte, min(f.size, headerSizeUnicode))
	if err := f.read(head, 0); err != nil {
		return nil, err
	}
	h, defects, err := ParseHeader(head)
	if err != nil {
		return nil, err
	}
	f.header = *h
	for _, d := range defects {
		f.log.add(d)
	}
	if h.Version > 36 {
		if err := f.probeLayout(); err != nil {
			return nil, err
		}
	}
	if h.Root.FileEOF != uint64(f.size) {
		f.report(DefectFileSizeMismatch, 0)
	}
	for _, ref := range []BREF{h.Root.NodeBTree, h.Root.BlockTree} {
		if ref.Offset < 0 || ref.Offset >= f.size {
			f.report(DefectRootOutOfRange, 0)
		}
	}
	return f, nil
}

// probeLayout finds the page size of a version that does not fix it, by where
// the node B-tree root repeats its page type.
func (f *File) probeLayout() error {
	at := f.header.Root.NodeBTree.Offset
	shows := func(l Layout) (bool, error) {
		g := l.geometry()
		if at < 0 || at > f.size-int64(g.page) {
			return false, nil
		}
		var b [2]byte
		err := f.read(b[:], at+int64(g.page-g.pageTrailer))
		return b == [2]byte{byte(PageNodeBTree), byte(PageNodeBTree)}, err
	}
	small, err := shows(Unicode)
	if err != nil {
		return err
	}
	large, err := shows(Unicode4K)
	if err != nil {
		return err
	}
	if small == large {
		f.report(DefectAmbiguousPageSize, 0)
	}
	if !large || small {
		f.header.Layout = Unicode
	}
	return nil
}

// Close closes the file if [Open] opened it.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// Header returns the file's header.
func (f *File) Header() Header { return f.header }

// Layout returns the on-disk form of the file.
func (f *File) Layout() Layout { return f.header.Layout }

// Size returns the length of the file.
func (f *File) Size() int64 { return f.size }

// Defects returns what has been found wrong so far. Reading is lazy, so the
// list grows as the file is read.
func (f *File) Defects() []item.Defect { return f.log.defects() }

func (f *File) report(c item.Code, offset int64) { f.log.add(defect(c, offset)) }

// read fills b from offset, which the caller has checked to be in range.
func (f *File) read(b []byte, offset int64) error {
	if len(b) == 0 {
		return nil
	}
	n, err := f.r.ReadAt(b, offset)
	if n == len(b) {
		return nil
	}
	if err == nil || err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// page reads a B-tree page; level is the level it must have, -1 for a root. It
// returns nil, having reported why, when the page cannot be used.
func (f *File) page(ref BREF, typ PageType, level int) (*BTreePage, error) {
	key := pageKey{ref, typ, level}
	f.mu.Lock()
	p, ok := f.pages[key]
	f.mu.Unlock()
	if ok {
		return p, nil
	}
	p, err := f.loadPage(ref, typ, level)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	if f.pages == nil || len(f.pages) >= cachedPages {
		f.pages = make(map[pageKey]*BTreePage)
	}
	f.pages[key] = p
	f.mu.Unlock()
	return p, nil
}

func (f *File) loadPage(ref BREF, typ PageType, level int) (*BTreePage, error) {
	size := int64(f.header.Layout.PageSize())
	if ref.Offset < 0 || ref.Offset >= f.size {
		if level >= 0 {
			f.report(DefectPageOutOfRange, ref.Offset)
		}
		return nil, nil
	}
	if ref.Offset > f.size-size {
		f.report(DefectPageTruncated, ref.Offset)
		return nil, nil
	}
	b := make([]byte, size)
	if err := f.read(b, ref.Offset); err != nil {
		return nil, err
	}
	p, ok, defects := ParsePage(b, f.header.Layout, ref.Offset)
	if !ok || p.Type != typ {
		f.report(DefectPageTypeMismatch, ref.Offset)
		return nil, nil
	}
	for _, d := range defects {
		f.log.add(d)
	}
	if p.BID.key() != ref.BID.key() {
		f.report(DefectPageBIDMismatch, ref.Offset)
	}
	t, ok, defects := ParseBTreePage(p, f.header.Layout, ref.Offset)
	for _, d := range defects {
		f.log.add(d)
	}
	if !ok {
		return nil, nil
	}
	if level >= 0 && t.Level != level {
		f.report(DefectBTreeLevelMismatch, ref.Offset)
		return nil, nil
	}
	return &t, nil
}

func (f *File) root(typ PageType) BREF {
	if typ == PageNodeBTree {
		return f.header.Root.NodeBTree
	}
	return f.header.Root.BlockTree
}

// find descends to the leaf that would hold key.
func (f *File) find(typ PageType, key uint64) (*BTreePage, int, error) {
	ref, level := f.root(typ), -1
	for {
		p, err := f.page(ref, typ, level)
		if p == nil || err != nil {
			return nil, 0, err
		}
		i, ok := slices.BinarySearch(p.Keys, key)
		if p.Level == 0 {
			if !ok {
				return nil, 0, nil
			}
			return p, i, nil
		}
		if !ok {
			i--
		}
		if i < 0 {
			return nil, 0, nil
		}
		ref, level = p.Children[i], p.Level-1
	}
}

// walk visits the leaf entries with keys from from on, in key order.
func (f *File) walk(typ PageType, from uint64, yield func(*BTreePage, int) bool) error {
	type frame struct {
		p *BTreePage
		i int
	}
	var stack []frame
	// A tree cannot have more pages than the file holds; pages listed under
	// several parents must not multiply the work.
	budget := f.size/int64(f.header.Layout.PageSize()) + 8
	var last uint64
	started := false
	push := func(ref BREF, level int) error {
		if budget--; budget < 0 {
			f.report(DefectBTreeTooManyPages, ref.Offset)
			return nil
		}
		p, err := f.page(ref, typ, level)
		if p == nil || err != nil {
			return err
		}
		i, ok := slices.BinarySearch(p.Keys, from)
		if p.Level > 0 && !ok && i > 0 {
			i--
		}
		stack = append(stack, frame{p, i})
		return nil
	}
	if err := push(f.root(typ), -1); err != nil {
		return err
	}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.i >= len(top.p.Keys) {
			stack = stack[:len(stack)-1]
			continue
		}
		p, i := top.p, top.i
		top.i++
		if p.Level > 0 {
			if budget < 0 {
				return nil
			}
			if err := push(p.Children[i], p.Level-1); err != nil {
				return err
			}
			continue
		}
		if key := p.Keys[i]; key >= from {
			if started && key <= last {
				f.report(DefectBTreeKeyOrder, -1)
				continue
			}
			last, started = key, true
			if !yield(p, i) {
				return nil
			}
		}
	}
	return nil
}

// Node looks up a node. ok is false when the node B-tree does not list it.
func (f *File) Node(id NID) (n Node, ok bool, err error) {
	if f.index != nil {
		n, ok = f.index.nodes[id]
		return n, ok, nil
	}
	if f.live != nil {
		v, ok, err := f.live.nbt.get(uint64(id))
		return v.node, ok, err
	}
	p, i, err := f.find(PageNodeBTree, uint64(id))
	if p == nil || err != nil {
		return Node{}, false, err
	}
	return p.Nodes[i], true, nil
}

// Block looks up a block. ok is false when the block B-tree does not list it.
func (f *File) Block(id BID) (b Block, ok bool, err error) {
	if f.index != nil {
		b, ok = f.index.blocks[id.key()]
		return b, ok, nil
	}
	if f.live != nil {
		v, ok, err := f.live.bbt.get(id.key())
		return v.block, ok, err
	}
	p, i, err := f.find(PageBlockBTree, id.key())
	if p == nil || err != nil {
		return Block{}, false, err
	}
	return p.Blocks[i], true, nil
}

// Nodes lists the nodes with identifiers from from on, in order. An error is an
// I/O failure and ends the sequence.
func (f *File) Nodes(from NID) iter.Seq2[Node, error] {
	return func(yield func(Node, error) bool) {
		if ix := f.index; ix != nil {
			i, _ := slices.BinarySearch(ix.sorted, from)
			for _, id := range ix.sorted[i:] {
				if !yield(ix.nodes[id], nil) {
					return
				}
			}
			return
		}
		if f.live != nil {
			if err := f.live.nbt.walk(uint64(from), func(v leafEntry) bool { return yield(v.node, nil) }); err != nil {
				yield(Node{}, err)
			}
			return
		}
		err := f.walk(PageNodeBTree, uint64(from), func(p *BTreePage, i int) bool {
			return yield(p.Nodes[i], nil)
		})
		if err != nil {
			yield(Node{}, err)
		}
	}
}

// Blocks lists the blocks with identifiers from from on, in order. An error is
// an I/O failure and ends the sequence.
func (f *File) Blocks(from BID) iter.Seq2[Block, error] {
	return func(yield func(Block, error) bool) {
		if ix := f.index; ix != nil {
			i, _ := slices.BinarySearch(ix.bids, from.key())
			for _, id := range ix.bids[i:] {
				if !yield(ix.blocks[id], nil) {
					return
				}
			}
			return
		}
		if f.live != nil {
			if err := f.live.bbt.walk(from.key(), func(v leafEntry) bool { return yield(v.block, nil) }); err != nil {
				yield(Block{}, err)
			}
			return
		}
		err := f.walk(PageBlockBTree, from.key(), func(p *BTreePage, i int) bool {
			return yield(p.Blocks[i], nil)
		})
		if err != nil {
			yield(Block{}, err)
		}
	}
}
