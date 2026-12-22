package ndb

import "slices"

// editPage is a B-tree page held by an editor. One that is dirty is not on disk
// and gets a place at the next commit.
type editPage struct {
	ref   BREF
	level int
	dirty bool
	keys  []uint64
	// Above the leaves: where each child is, and the child once it is loaded.
	refs []BREF
	kids []*editPage
	// In the leaves, one of the two.
	nodes  []Node
	blocks []Block
}

func (p *editPage) max() int {
	switch {
	case p.level > 0:
		return entryBytes / indexEntrySize
	case p.nodes != nil:
		return entryBytes / nodeEntrySize
	}
	return entryBytes / blockEntrySize
}

// editTree is one of the two B-trees of an editor, its pages loaded as they are
// needed. A page is never changed where it lies: a changed page and all above it
// are written elsewhere.
type editTree struct {
	e    *Editor
	typ  PageType
	root *editPage
}

// leafEntry is the value of a key: a node or a block.
type leafEntry struct {
	node  Node
	block Block
}

func (t *editTree) load(ref BREF, level int) (*editPage, error) {
	p, ok, err := t.e.strictPage(ref, t.typ, level)
	if err != nil {
		return nil, err
	}
	if !ok {
		// The page was sound when the file was opened.
		return nil, t.e.fail(ErrState)
	}
	return p, nil
}

func (t *editTree) rootPage() (*editPage, error) {
	if t.root == nil {
		ref := t.e.view.header.Root.NodeBTree
		if t.typ == PageBlockBTree {
			ref = t.e.view.header.Root.BlockTree
		}
		p, err := t.load(ref, -1)
		if err != nil {
			return nil, err
		}
		t.root = p
	}
	return t.root, nil
}

func (t *editTree) child(p *editPage, i int) (*editPage, error) {
	if p.kids[i] == nil {
		c, err := t.load(p.refs[i], p.level-1)
		if err != nil {
			return nil, err
		}
		p.kids[i] = c
	}
	return p.kids[i], nil
}

type step struct {
	p *editPage
	i int // the child taken
}

// path descends to the leaf where key is or would be.
func (t *editTree) path(key uint64) ([]step, *editPage, error) {
	p, err := t.rootPage()
	if err != nil {
		return nil, nil, err
	}
	var path []step
	for p.level > 0 {
		i, ok := slices.BinarySearch(p.keys, key)
		if !ok {
			i = max(i-1, 0)
		}
		path = append(path, step{p, i})
		if p, err = t.child(p, i); err != nil {
			return nil, nil, err
		}
	}
	return path, p, nil
}

func (t *editTree) get(key uint64) (v leafEntry, ok bool, err error) {
	_, leaf, err := t.path(key)
	if err != nil {
		return v, false, err
	}
	i, ok := slices.BinarySearch(leaf.keys, key)
	if !ok {
		return v, false, nil
	}
	return leaf.entry(i), true, nil
}

func (p *editPage) entry(i int) (v leafEntry) {
	if p.nodes != nil {
		v.node = p.nodes[i]
	} else {
		v.block = p.blocks[i]
	}
	return v
}

// touch marks a page as changed. The copy it had on disk is freed at commit.
func (t *editTree) touch(p *editPage) {
	if !p.dirty {
		p.dirty = true
		t.e.stale = append(t.e.stale, extent{p.ref.Offset, pageSize})
	}
}

// set adds or replaces the entry of key.
func (t *editTree) set(key uint64, v leafEntry) error {
	path, leaf, err := t.path(key)
	if err != nil {
		return err
	}
	i, found := slices.BinarySearch(leaf.keys, key)
	for _, s := range path {
		t.touch(s.p)
	}
	t.touch(leaf)
	switch {
	case t.typ == PageNodeBTree && found:
		leaf.nodes[i] = v.node
	case t.typ == PageNodeBTree:
		leaf.nodes = slices.Insert(leaf.nodes, i, v.node)
		leaf.keys = slices.Insert(leaf.keys, i, key)
	case found:
		leaf.blocks[i] = v.block
	default:
		leaf.blocks = slices.Insert(leaf.blocks, i, v.block)
		leaf.keys = slices.Insert(leaf.keys, i, key)
	}
	// Split what is now too full, upwards.
	p := leaf
	for d := len(path) - 1; d >= -1; d-- {
		var right *editPage
		limit := entryBytes / indexEntrySize
		if p.level == 0 {
			if t.typ == PageNodeBTree {
				limit = entryBytes / nodeEntrySize
			} else {
				limit = entryBytes / blockEntrySize
			}
		}
		if len(p.keys) > limit {
			right = p.split(len(p.keys) / 2)
		}
		if d < 0 {
			if right != nil {
				t.root = &editPage{level: p.level + 1, dirty: true, keys: []uint64{p.keys[0], right.keys[0]},
					refs: make([]BREF, 2), kids: []*editPage{p, right}}
			}
			break
		}
		up, at := path[d].p, path[d].i
		up.keys[at] = p.keys[0]
		if right != nil {
			up.keys = slices.Insert(up.keys, at+1, right.keys[0])
			up.refs = slices.Insert(up.refs, at+1, BREF{})
			up.kids = slices.Insert(up.kids, at+1, right)
		}
		p = up
	}
	return nil
}

func (p *editPage) split(at int) *editPage {
	r := &editPage{level: p.level, dirty: true, keys: slices.Clone(p.keys[at:])}
	p.keys = p.keys[:at]
	switch {
	case p.level > 0:
		r.refs, r.kids = slices.Clone(p.refs[at:]), slices.Clone(p.kids[at:])
		p.refs, p.kids = p.refs[:at], p.kids[:at]
	case p.nodes != nil:
		r.nodes = slices.Clone(p.nodes[at:])
		p.nodes = p.nodes[:at]
	default:
		r.blocks = slices.Clone(p.blocks[at:])
		p.blocks = p.blocks[:at]
	}
	return r
}

// remove deletes the entry of key, dropping pages that empty and joining a page
// to its neighbour when the two fit in one (MS-PST section 2.6.1.1.8).
func (t *editTree) remove(key uint64) error {
	path, leaf, err := t.path(key)
	if err != nil {
		return err
	}
	i, found := slices.BinarySearch(leaf.keys, key)
	if !found {
		return nil
	}
	for _, s := range path {
		t.touch(s.p)
	}
	t.touch(leaf)
	limit := leaf.max()
	leaf.keys = slices.Delete(leaf.keys, i, i+1)
	if t.typ == PageNodeBTree {
		leaf.nodes = slices.Delete(leaf.nodes, i, i+1)
	} else {
		leaf.blocks = slices.Delete(leaf.blocks, i, i+1)
	}
	p := leaf
	for d := len(path) - 1; d >= 0; d-- {
		up, at := path[d].p, path[d].i
		switch {
		case len(p.keys) == 0:
			up.drop(at)
		default:
			up.keys[at] = p.keys[0]
			if len(p.keys) < limit/2 && len(up.keys) > 1 {
				left := max(at-1, 0)
				a, err := t.child(up, left)
				if err != nil {
					return err
				}
				b, err := t.child(up, left+1)
				if err != nil {
					return err
				}
				if len(a.keys)+len(b.keys) <= limit {
					t.touch(a)
					t.touch(b)
					a.keys = append(a.keys, b.keys...)
					a.refs, a.kids = append(a.refs, b.refs...), append(a.kids, b.kids...)
					a.nodes, a.blocks = append(a.nodes, b.nodes...), append(a.blocks, b.blocks...)
					up.drop(left + 1)
				}
			}
		}
		p, limit = up, entryBytes/indexEntrySize
	}
	root := t.root
	for root.level > 0 && len(root.keys) == 1 {
		c, err := t.child(root, 0)
		if err != nil {
			return err
		}
		t.touch(c)
		root = c
	}
	if root.level > 0 && len(root.keys) == 0 {
		root = &editPage{dirty: true}
		if t.typ == PageNodeBTree {
			root.nodes = []Node{}
		} else {
			root.blocks = []Block{}
		}
	}
	t.root = root
	return nil
}

func (p *editPage) drop(i int) {
	p.keys = slices.Delete(p.keys, i, i+1)
	p.refs = slices.Delete(p.refs, i, i+1)
	p.kids = slices.Delete(p.kids, i, i+1)
}

// walk visits the entries with keys from from on, in order.
func (t *editTree) walk(from uint64, yield func(leafEntry) bool) error {
	p, err := t.rootPage()
	if err != nil {
		return err
	}
	var stack []step
	push := func(p *editPage) {
		i, ok := slices.BinarySearch(p.keys, from)
		if p.level > 0 && !ok && i > 0 {
			i--
		}
		stack = append(stack, step{p, i})
	}
	push(p)
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.i >= len(top.p.keys) {
			stack = stack[:len(stack)-1]
			continue
		}
		p, i := top.p, top.i
		top.i++
		if p.level > 0 {
			c, err := t.child(p, i)
			if err != nil {
				return err
			}
			push(c)
		} else if !yield(p.entry(i)) {
			return nil
		}
	}
	return nil
}

// flush writes the dirty pages, children before parents, and returns where the
// root is.
func (t *editTree) flush() (BREF, error) {
	root, err := t.rootPage()
	if err != nil {
		return BREF{}, err
	}
	if !root.dirty {
		return root.ref, nil
	}
	stack := []*editPage{root}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		ready := true
		for _, c := range p.kids {
			if c != nil && c.dirty {
				stack, ready = append(stack, c), false
			}
		}
		if !ready {
			continue
		}
		stack = stack[:len(stack)-1]
		if err := t.write(p); err != nil {
			return BREF{}, err
		}
	}
	return root.ref, nil
}

func (t *editTree) write(p *editPage) error {
	size := indexEntrySize
	if p.level == 0 {
		if t.typ == PageNodeBTree {
			size = nodeEntrySize
		} else {
			size = blockEntrySize
		}
	}
	entries := make([]byte, size*len(p.keys))
	for i, key := range p.keys {
		b := entries[size*i:]
		switch {
		case p.level > 0:
			if c := p.kids[i]; c != nil {
				p.refs[i] = c.ref
			}
			le.PutUint64(b, key)
			le.PutUint64(b[8:], uint64(p.refs[i].BID))
			le.PutUint64(b[16:], uint64(p.refs[i].Offset))
		case t.typ == PageNodeBTree:
			putNodeEntry(b, p.nodes[i])
		default:
			e := p.blocks[i]
			e.BID = BID(key)
			putBlockEntry(b, e)
		}
	}
	at, err := t.e.alloc(pageSize, pageSize)
	if err != nil {
		return err
	}
	id := BID(t.e.nextPage)
	t.e.nextPage++
	if err := t.e.write(buildPage(t.typ, p.level, entries, size, id, at), at); err != nil {
		return err
	}
	p.ref, p.dirty = BREF{id, at}, false
	return nil
}
