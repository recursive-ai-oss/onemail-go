package pst

// The index recovery reads by: the B-trees of the header where they are whole,
// and what a scan finds where they are not.

import (
	"cmp"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/ndb"
)

// headerBytes is the length of the longest header.
const headerBytes = 564

// layoutSample is how much of a file without a header is scanned to tell its
// form.
const layoutSample = 32 << 20

// maxPlaces bounds the places remembered for one identifier, and the damaged
// ranges of it: a store has one of each, and crafted files must not make every
// item pay for thousands.
const maxPlaces = 8

func (s *blockState) harmed(v item.Range) {
	if len(s.damaged) < maxPlaces {
		s.damaged = append(s.damaged, v)
	}
}

// blockState is one block identifier: where it may lie, and once looked at,
// where it does.
type blockState struct {
	places      []ndb.Block
	damaged     []item.Range
	good        ndb.Block
	checked, ok bool
	inTree      bool // listed by the block B-tree of the header
}

func (r *Recovery) state(id ndb.BID) *blockState {
	s := r.blocks[key(id)]
	if s == nil {
		s = &blockState{}
		r.blocks[key(id)] = s
	}
	return s
}

// extent is the range of a block, clipped to the file; ok is false when
// nothing of it is inside.
func (r *Recovery) extent(b ndb.Block) (item.Range, bool) {
	if b.Offset < 0 || b.Offset >= r.size || b.Size < 0 || b.Size > r.header.Layout.MaxBlockData() {
		return item.Range{}, false
	}
	return item.Range{Offset: b.Offset, Length: min(int64(r.header.Layout.BlockExtent(b.Size)), r.size-b.Offset)}, true
}

// verify reports whether the bytes at a block's place are that block, whole.
func (r *Recovery) verify(b ndb.Block) (bool, error) {
	e, ok := r.extent(b)
	if !ok || e.Length != int64(r.header.Layout.BlockExtent(b.Size)) {
		return false, nil
	}
	raw := make([]byte, e.Length)
	if err := r.readAt(raw, e.Offset); err != nil {
		return false, err
	}
	s, ok, _ := ndb.ParseBlock(raw, r.header.Layout, b.Offset)
	return ok && s.Checks.Signature && s.Checks.CRC && key(s.BID) == key(b.BID) && s.DataLength == b.Size, nil
}

// block gives the place where a block reads back whole.
func (r *Recovery) block(id ndb.BID) (ndb.Block, bool, error) {
	s := r.blocks[key(id)]
	if s == nil {
		return ndb.Block{}, false, nil
	}
	if !s.checked {
		for _, b := range s.places {
			ok, err := r.verify(b)
			if err != nil {
				return ndb.Block{}, false, err
			}
			if ok {
				s.good, s.ok = b, true
				break
			}
			if e, in := r.extent(b); in {
				s.harmed(e)
			}
		}
		s.checked = true
	}
	return s.good, s.ok, nil
}

func (r *Recovery) index() error {
	head := make([]byte, min(r.size, headerBytes))
	if err := r.readAt(head, 0); err != nil {
		return err
	}
	if _, _, err := ndb.ParseHeader(head); err == nil {
		f, err := ndb.NewFile(r.src, r.size)
		if err != nil {
			return err
		}
		r.header, r.headerUsable = f.Header(), true
	} else if err := r.inferLayout(); err != nil {
		return err
	}
	r.reader = r.file(nil, nil)
	if r.headerUsable {
		var err error
		r.nodesClean, err = r.walkTree(r.header.Root.NodeBTree, ndb.PageNodeBTree, func(t ndb.BTreePage) {
			for _, n := range t.Nodes {
				r.live[n.NID] = n
				r.current[n.NID] = n
			}
		})
		if err != nil {
			return err
		}
		r.bClean, err = r.walkTree(r.header.Root.BlockTree, ndb.PageBlockBTree, func(t ndb.BTreePage) {
			for _, b := range t.Blocks {
				s := r.state(b.BID)
				s.inTree = true
				if len(s.places) < maxPlaces {
					s.places = append(s.places, b)
				}
			}
		})
		if err != nil {
			return err
		}
	}
	r.stats.ReachedNodes = len(r.live)
	if !r.headerUsable {
		r.report(DefectHeaderUnusable, 0)
	}
	if !r.nodesClean {
		r.report(DefectNodeIndexRebuilt, -1)
	}
	if !r.bClean {
		r.report(DefectBlockIndexRebuilt, -1)
	}
	if r.cfg.forensic || r.IndexRebuilt() {
		if err := r.scan(); err != nil {
			return err
		}
	}
	r.stats.Blocks = 0
	for _, s := range r.blocks {
		if len(s.places) > 0 {
			r.stats.Blocks++
		}
	}
	r.stats.Nodes = len(r.current)
	for id := range r.older {
		if _, ok := r.current[id]; !ok {
			r.stats.Nodes++
		}
	}
	var places int64
	for _, s := range r.blocks {
		places += int64(len(s.places))
	}
	// Blocks are shared between copies of an item; this stops many nodes that
	// name one large tree from multiplying the work without bound.
	r.budget = 64*places + 1<<20
	r.visits = r.budget
	if !r.headerUsable {
		if len(r.blocks) == 0 && len(r.current) == 0 {
			return ErrFormat
		}
		return r.inferEncryption()
	}
	return nil
}

// inferLayout tries the three forms on the start of a file whose header cannot
// be used. A wrong form finds next to nothing: a trailer needs a matching
// signature and checksum.
func (r *Recovery) inferLayout() error {
	best := 0
	for _, l := range []ndb.Layout{ndb.Unicode, ndb.ANSI, ndb.Unicode4K} {
		n := 0
		for _, err := range ndb.ScanContext(r.ctx, r.src, min(r.size, layoutSample), l) {
			if err != nil {
				return err
			}
			n++
		}
		if n > best {
			best, r.header.Layout = n, l
		}
	}
	if best == 0 {
		return ErrFormat
	}
	r.header.ClientMagic = ndb.MagicPST
	return nil
}

// heapSignatures are the client signatures of a heap (MS-PST section 2.3.1.2).
var heapSignatures = []byte{0x6c, 0x7c, 0x8c, 0x9c, 0xa5, 0xac, 0xb5, 0xbc, 0xcc}

func startsHeap(b []byte) bool {
	return len(b) >= 12 && b[2] == 0xec && slices.Contains(heapSignatures, b[3])
}

// encryptionSample is the number of data blocks tried to tell the encoding.
const encryptionSample = 600

// inferEncryption picks the encoding under which the most data blocks start a
// heap.
func (r *Recovery) inferEncryption() error {
	var ids []ndb.BID
	for id := range r.blocks {
		if !id.IsInternal() {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	step := max(len(ids)/encryptionSample, 1)
	var counts [3]int
	for i := 0; i < len(ids); i += step {
		b, ok, err := r.block(ids[i])
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		data, err := r.reader.ReadBlock(b)
		if err != nil {
			return err
		}
		for e := range counts {
			t := slices.Clone(data)
			ndb.Decode(t, ndb.Encryption(e), b.BID)
			if startsHeap(t) {
				counts[e]++
			}
		}
	}
	best := 0
	for e := range counts {
		if counts[e] > counts[best] {
			best = e
		}
	}
	r.header.Encryption = ndb.Encryption(best)
	r.reader = r.file(nil, nil)
	return nil
}

// walkTree gives the leaves of a B-tree to leaf. It reports whether the tree is
// whole and not empty. A page that fails any check is passed over: what it
// lists is not taken to be reached.
func (r *Recovery) walkTree(root ndb.BREF, typ ndb.PageType, leaf func(ndb.BTreePage)) (bool, error) {
	type step struct {
		ref   ndb.BREF
		level int
	}
	clean, entries := true, 0
	stack := []step{{root, -1}}
	visited := map[int64]bool{}
	for len(stack) > 0 {
		if err := r.ctx.Err(); err != nil {
			return false, err
		}
		at := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[at.ref.Offset] {
			clean = false
			continue
		}
		visited[at.ref.Offset] = true
		t, p, ok, err := r.page(at.ref.Offset)
		if err != nil {
			return false, err
		}
		c := p.Checks
		if !ok || p.Type != typ || !c.Type || !c.Signature || !c.CRC || key(p.BID) != key(at.ref.BID) ||
			at.level >= 0 && t.Level != at.level {
			clean = false
			continue
		}
		if t.Level > 0 {
			for i := len(t.Children) - 1; i >= 0; i-- {
				stack = append(stack, step{t.Children[i], t.Level - 1})
			}
			continue
		}
		entries += len(t.Keys)
		leaf(t)
	}
	return clean && entries > 0, nil
}

// page reads the B-tree page at offset. ok is false when there is none whose
// entries can be read without complaint.
func (r *Recovery) page(offset int64) (ndb.BTreePage, ndb.Page, bool, error) {
	size := int64(r.header.Layout.PageSize())
	if offset < 0 || offset > r.size-size {
		return ndb.BTreePage{}, ndb.Page{}, false, nil
	}
	b := make([]byte, size)
	if err := r.readAt(b, offset); err != nil {
		return ndb.BTreePage{}, ndb.Page{}, false, err
	}
	p, ok, _ := ndb.ParsePage(b, r.header.Layout, offset)
	if !ok {
		return ndb.BTreePage{}, p, false, nil
	}
	t, ok, defects := ndb.ParseBTreePage(p, r.header.Layout, offset)
	return t, p, ok && len(defects) == 0, nil
}

// pageRef is a leaf page found by the scan.
type pageRef struct {
	bid    ndb.BID
	offset int64
	whole  bool
}

// scan finds every page and block of the file and takes into the index what
// the B-trees did not give.
func (r *Recovery) scan() error {
	r.scanned = true
	var found []ndb.Found
	for f, err := range ndb.ScanContext(r.ctx, r.src, r.size, r.header.Layout, ndb.ScanDamaged()) {
		if err != nil {
			return err
		}
		found = append(found, f)
	}
	slices.SortStableFunc(found, func(a, b ndb.Found) int {
		return cmp.Or(cmp.Compare(a.Offset, b.Offset), cmp.Compare(b.Size, a.Size))
	})
	var nodePages, blockPages []pageRef
	// A structure wholly inside the data of a whole block is that block's data,
	// such as a store attached to a message, and not part of this store.
	var dataEnd int64
	for _, f := range found {
		whole := f.Checks.Signature && f.Checks.CRC && f.Checks.BID
		if f.Offset+int64(f.Size) <= dataEnd {
			continue
		}
		if f.Kind == ndb.FoundPage {
			r.stats.Pages++
			if !whole {
				r.stats.DamagedPages++
			}
			switch f.PageType {
			case ndb.PageNodeBTree:
				nodePages = append(nodePages, pageRef{f.BID, f.Offset, whole})
			case ndb.PageBlockBTree:
				if whole {
					blockPages = append(blockPages, pageRef{f.BID, f.Offset, true})
				}
			}
			continue
		}
		s := r.state(f.BID)
		b := ndb.Block{BID: f.BID, Offset: f.Offset, Size: f.DataSize}
		if !whole {
			s.harmed(item.Range{Offset: f.Offset, Length: int64(f.Size)})
			r.stats.DamagedBlocks++
			r.report(DefectBlockDamaged, f.Offset)
			continue
		}
		dataEnd = max(dataEnd, f.Offset+int64(f.DataSize))
		if len(s.places) < maxPlaces && !slices.Contains(s.places, b) {
			s.places = append(s.places, b)
		}
	}
	// Page identifiers are given out in increasing order: the newest first.
	newest := func(a, b pageRef) int { return cmp.Or(cmp.Compare(b.bid, a.bid), cmp.Compare(a.offset, b.offset)) }
	slices.SortFunc(blockPages, newest)
	slices.SortFunc(nodePages, newest)
	// The block leaf pages say where a destroyed block was, which makes it
	// damaged rather than missing.
	for _, p := range blockPages {
		t, _, ok, err := r.page(p.offset)
		if err != nil {
			return err
		}
		if !ok || t.Level != 0 {
			continue
		}
		for _, b := range t.Blocks {
			// Only of blocks not found elsewhere.
			if s := r.state(b.BID); len(s.places) == 0 {
				s.places = append(s.places, b)
			}
		}
	}
	kept := false
	type content struct {
		nid       ndb.NID
		data, sub ndb.BID
	}
	versions := map[content]bool{}
	for id, n := range r.current {
		versions[content{id, key(n.Data), key(n.Sub)}] = true
	}
	for _, p := range nodePages {
		t, _, ok, err := r.page(p.offset)
		if err != nil {
			return err
		}
		if !ok || t.Level != 0 {
			continue
		}
		for _, n := range t.Nodes {
			if !p.whole {
				if !r.listed(n.Data) || n.Sub != 0 && !r.listed(n.Sub) {
					continue
				}
				kept = true
			}
			c := content{n.NID, key(n.Data), key(n.Sub)}
			if versions[c] {
				continue
			}
			versions[c] = true
			_, has := r.current[n.NID]
			switch {
			case !has && !r.nodesClean:
				r.current[n.NID] = n
			default:
				if !has && len(r.older[n.NID]) == 0 {
					r.stats.StaleNodes++
				} else {
					r.stats.SupersededVersions++
				}
				r.older[n.NID] = append(r.older[n.NID], n)
			}
		}
	}
	if kept {
		r.report(DefectDamagedPageEntriesKept, -1)
	}
	return nil
}

// listed reports whether a place is known for a block.
func (r *Recovery) listed(id ndb.BID) bool {
	s := r.blocks[key(id)]
	return s != nil && len(s.places) > 0
}

// closure is every block of a node: its data tree and its subnode tree.
type closure struct {
	blocks          []ndb.Block
	have            map[ndb.BID]bool // the blocks that read back
	ranges, lost    []item.Range
	damaged, absent bool
	over            bool
}

func (c *closure) whole() bool { return !c.damaged && !c.absent && !c.over }

// children returns the blocks an internal block names: those of its own tree
// and, for a subnode tree, the roots of the trees of its subnodes.
func (r *Recovery) children(b ndb.Block) (same, roots []ndb.BID, ok bool, err error) {
	raw, err := r.reader.ReadBlock(b)
	if err != nil || len(raw) == 0 {
		return nil, nil, false, err
	}
	switch raw[0] {
	case 1:
		t, ok, _ := ndb.ParseDataTreeBlock(raw, r.header.Layout)
		return t.Children, nil, ok, nil
	case 2:
		t, ok, _ := ndb.ParseSubnodeBlock(raw, r.header.Layout)
		for _, e := range t.Entries {
			roots = append(roots, e.Data, e.Sub)
		}
		return t.Children, roots, ok, nil
	}
	return nil, nil, false, nil
}

// closure reads the blocks of a node, the data block first: at most perTree of
// each data tree and subnode tree, and total altogether. A negative number is no
// bound.
func (r *Recovery) closure(data, sub ndb.BID, perTree int, total int64) (*closure, error) {
	return r.closureOf(map[ndb.BID]bool{0: true}, data, sub, perTree, total)
}

// closureOf is closure leaving out the blocks already met, which gives the union
// of many nodes without walking a shared tree again.
func (r *Recovery) closureOf(met map[ndb.BID]bool, data, sub ndb.BID, perTree int, total int64) (*closure, error) {
	type next struct {
		id   ndb.BID
		tree int
	}
	c := &closure{have: map[ndb.BID]bool{}}
	queue := []next{{data, 0}, {sub, 1}}
	sizes := []int{0, 0}
	for i := 0; i < len(queue); i++ {
		id, tree := key(queue[i].id), queue[i].tree
		if met[id] {
			continue
		}
		met[id] = true
		if total >= 0 && int64(len(c.blocks)) >= total {
			c.over = true
			break
		}
		if perTree >= 0 && sizes[tree] >= perTree {
			c.over = true
			continue
		}
		sizes[tree]++
		b, ok, err := r.block(id)
		if err != nil {
			return nil, err
		}
		if !ok {
			if s := r.blocks[id]; s != nil && len(s.damaged) > 0 {
				c.damaged = true
				c.lost = append(c.lost, s.damaged...)
			} else {
				c.absent = true
			}
			continue
		}
		c.have[id] = true
		c.blocks = append(c.blocks, b)
		if e, in := r.extent(b); in {
			c.ranges = append(c.ranges, e)
		}
		if !id.IsInternal() {
			continue
		}
		same, roots, ok, err := r.children(b)
		if err != nil {
			return nil, err
		}
		if !ok {
			c.damaged = true
		}
		for _, child := range same {
			queue = append(queue, next{child, tree})
		}
		for _, root := range roots {
			if root != 0 {
				queue = append(queue, next{root, len(sizes)})
				sizes = append(sizes, 0)
			}
		}
	}
	c.ranges, c.lost = mergeRanges(c.ranges), mergeRanges(c.lost)
	return c, nil
}

func mergeRanges(list []item.Range) []item.Range {
	slices.SortFunc(list, func(a, b item.Range) int { return cmp.Compare(a.Offset, b.Offset) })
	out := list[:0]
	for _, v := range list {
		if n := len(out); n > 0 && v.Offset <= out[n-1].Offset+out[n-1].Length {
			out[n-1].Length = max(out[n-1].Length, v.Offset+v.Length-out[n-1].Offset)
			continue
		}
		out = append(out, v)
	}
	return out
}

func recoveryDefects(codes []item.Code) []item.Defect {
	var out []item.Defect
	for _, c := range codes {
		out = append(out, item.Defect{Family: RecoveryFamily, Code: c, Offset: -1})
	}
	return out
}
