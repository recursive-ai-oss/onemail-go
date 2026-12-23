package ndb

import (
	"errors"
	"fmt"
	"io"
)

// ErrNIDSpace is returned when a type of node has no index left.
var ErrNIDSpace = errors.New("pst: no node identifier left")

// maxNIDIndex is the largest index 27 bits hold.
const maxNIDIndex = 1<<27 - 1

// undo puts back one entry of a tree, or gives back space.
type undo struct {
	tree  *editTree
	key   uint64
	had   bool
	old   leafEntry
	space extent // of an allocation, with tree nil
	freed int    // length of freed before the change
}

// Mark is a point in the changes of an [Editor] that [Editor.RevertTo] can
// return to. It is valid until the next commit or rollback.
type Mark int

// Mark returns the current point.
func (e *Editor) Mark() Mark { return Mark(len(e.journal)) }

// RevertTo undoes what was changed since the mark, so that an operation of
// several steps that fails half-way leaves no part of itself behind.
func (e *Editor) RevertTo(m Mark) error {
	if err := e.usable(); err != nil {
		return err
	}
	defer e.stopOnPanic()
	for len(e.journal) > max(int(m), 0) {
		u := e.journal[len(e.journal)-1]
		e.journal = e.journal[:len(e.journal)-1]
		var err error
		switch {
		case u.tree == nil:
			err = e.giveBack(u.space)
		case u.had:
			err = u.tree.set(u.key, u.old)
		default:
			err = u.tree.remove(u.key)
		}
		if err != nil {
			return e.fail(err)
		}
		e.freed = e.freed[:min(u.freed, len(e.freed))]
	}
	return nil
}

func (e *Editor) put(t *editTree, key uint64, v leafEntry) error {
	old, had, err := t.get(key)
	if err != nil {
		return err
	}
	e.journal = append(e.journal, undo{tree: t, key: key, had: had, old: old, freed: len(e.freed)})
	return t.set(key, v)
}

func (e *Editor) delete(t *editTree, key uint64) error {
	old, had, err := t.get(key)
	if err != nil || !had {
		return err
	}
	e.journal = append(e.journal, undo{tree: t, key: key, had: true, old: old, freed: len(e.freed)})
	return t.remove(key)
}

// write puts bytes in the file. A failure stops the editor, as what is on disk
// is then not known.
func (e *Editor) write(p []byte, at int64) error {
	if err := writeAll(e.s, p, at); err != nil {
		return e.fail(err)
	}
	e.length = max(e.length, at+int64(len(p)))
	e.view.size = max(e.view.size, e.length)
	return nil
}

func (e *Editor) truncate(n int64) error {
	if err := e.s.Truncate(n); err != nil {
		return e.fail(err)
	}
	e.length, e.view.size = n, n
	return nil
}

func (e *Editor) sync() error {
	if err := e.s.Sync(); err != nil {
		return e.fail(err)
	}
	return nil
}

// writeAll is WriteAt that also takes a short write without an error, which
// io.WriterAt does not allow, for a failure.
func writeAll(w io.WriterAt, p []byte, at int64) error {
	n, err := w.WriteAt(p, at)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return err
}

var zeros [64 << 10]byte

func (e *Editor) wipe(x extent) error {
	for x.n > 0 {
		n := min(x.n, len(zeros))
		if err := e.write(zeros[:n], x.at); err != nil {
			return err
		}
		x.at, x.n = x.at+int64(n), x.n-n
	}
	return nil
}

// findRun returns the first run of n free slots that starts on a multiple of
// step, or -1.
func (m *slotMap) findRun(n, step int) int {
	for first := 0; first+n <= rangeSlots; {
		if m[first/8] == 0xff {
			first = (first/8 + 1) * 8
			first = (first + step - 1) / step * step
			continue
		}
		i := 0
		for ; i < n; i++ {
			s := first + i
			if m[s/8]&(0x80>>(s%8)) != 0 {
				break
			}
		}
		if i == n {
			return first
		}
		first = (first + i + step) / step * step
	}
	return -1
}

func (m *slotMap) clearRun(first, n int) {
	for i := first; i < first+n; i++ {
		m[i/8] &^= 0x80 >> (i % 8)
	}
}

// alloc takes n bytes of free space aligned to align, growing the file by a
// range when no range has room.
func (e *Editor) alloc(n, align int) (int64, error) {
	slots, step := (n+slotSize-1)/slotSize, align/slotSize
	at := int64(-1)
	for k := range len(e.maps) {
		i := (e.current + k) % len(e.maps)
		m := &e.maps[i]
		if m.free < slots || m.noFit > 0 && slots >= m.noFit {
			continue
		}
		first := m.bits.findRun(slots, step)
		if first < 0 {
			// Only a failed search for the finest alignment says anything
			// of other requests.
			if step == 1 {
				m.noFit = slots
			}
			continue
		}
		at = firstAMap + int64(i)*rangeSize + int64(first)*slotSize
		e.current = i
		break
	}
	if at < 0 {
		if err := e.addRange(); err != nil {
			return 0, err
		}
		i := len(e.maps) - 1
		first := e.maps[i].bits.findRun(slots, step)
		if first < 0 {
			return 0, fmt.Errorf("%w: %d bytes in one piece", ErrInvalid, n)
		}
		at = firstAMap + int64(i)*rangeSize + int64(first)*slotSize
		e.current = i
	}
	m := &e.maps[e.current]
	m.bits.set(int((at-firstAMap)%rangeSize)/slotSize, slots)
	m.free, m.dirty = m.free-slots, true
	e.journal = append(e.journal, undo{space: extent{at, n}, freed: len(e.freed)})
	if at+int64(n) > e.end {
		e.end = firstAMap + int64(e.current+1)*rangeSize
		if e.length < e.end {
			if err := e.truncate(e.end); err != nil {
				return 0, err
			}
		}
	}
	return at, nil
}

func (e *Editor) addRange() error {
	i := len(e.maps)
	start := firstAMap + int64(i)*rangeSize
	end := start + rangeSize
	// Anything past the header's end of file is in no tree.
	if e.length > start {
		if err := e.wipe(extent{start, int(min(e.length, end) - start)}); err != nil {
			return err
		}
	}
	types := mapPages(i)
	m := rangeMap{dirty: true}
	m.bits.set(0, len(types)*pageSize/slotSize)
	m.free = m.bits.free()
	if e.length < end {
		if err := e.truncate(end); err != nil {
			return err
		}
	}
	for n, typ := range types[1:] {
		at := start + int64((n+1)*pageSize)
		p := make([]byte, pageSize)
		for j := range p[:pageSize-16] {
			p[j] = 0xff
		}
		sealPage(p, typ, BID(at), at)
		if err := e.write(p, at); err != nil {
			return err
		}
	}
	e.maps = append(e.maps, m)
	e.end = max(e.end, end)
	return nil
}

// giveBack frees space taken since the last commit.
func (e *Editor) giveBack(x extent) error {
	i := int((x.at - firstAMap) / rangeSize)
	slots := (x.n + slotSize - 1) / slotSize
	m := &e.maps[i]
	m.bits.clearRun(int((x.at-firstAMap)%rangeSize)/slotSize, slots)
	m.free, m.noFit = m.free+slots, 0
	if e.cfg.keep {
		return nil
	}
	return e.wipe(extent{x.at, slots * slotSize})
}

func (e *Editor) takeBID(internal bool) BID {
	id := MakeBID(e.nextBlock, internal)
	e.nextBlock++
	return id
}

func (e *Editor) place(b *NewBlock) error {
	if err := e.usable(); err != nil {
		return err
	}
	at, err := e.alloc(b.Extent(), slotSize)
	if err != nil {
		return err
	}
	e.buf = b.AppendImage(e.buf[:0], at)
	if err := e.write(e.buf, at); err != nil {
		return err
	}
	return e.put(&e.bbt, b.BID.key(), leafEntry{block: Block{BID: b.BID, Offset: at, Size: len(b.Data), Refs: BlockRefs}})
}

// Blocks returns the builder whose blocks go into this file. A new block has
// one reference to give: to a node, a subnode entry or a tree above it.
func (e *Editor) Blocks() *BlockBuilder { return e.blocks }

// NextBlockBID takes a block identifier that nothing has.
func (e *Editor) NextBlockBID(internal bool) BID { return e.takeBID(internal) }

// AddRef adds a reference to a block that something further is about to name.
func (e *Editor) AddRef(id BID) error {
	if err := e.usable(); err != nil {
		return err
	}
	if id == 0 {
		return nil
	}
	v, ok, err := e.bbt.get(id.key())
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: no block %#x", ErrInvalid, uint64(id))
	}
	if v.block.Refs == 0xffff {
		return fmt.Errorf("%w: block %#x has no reference left", ErrInvalid, uint64(id))
	}
	v.block.Refs++
	return e.put(&e.bbt, id.key(), v)
}

// Release drops a reference to a block. When none is left the block is freed,
// and for a data or subnode tree the references it holds are dropped in turn.
// A block that cannot be found is ignored.
func (e *Editor) Release(id BID) error {
	if err := e.usable(); err != nil {
		return err
	}
	stack := []BID{id}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == 0 || e.pinAll || e.pinned[id.key()] {
			continue
		}
		v, ok, err := e.bbt.get(id.key())
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if v.block.Refs > BlockRefs {
			v.block.Refs--
			if err := e.put(&e.bbt, id.key(), v); err != nil {
				return err
			}
			continue
		}
		var leaves, trees []BID
		if id.IsInternal() {
			// Read past the limits of reading, which must not decide what
			// is freed.
			data, err := e.view.ReadBlock(v.block)
			if err != nil {
				return err
			}
			leaves, trees, _ = blockRefs(data)
		}
		if err := e.delete(&e.bbt, id.key()); err != nil {
			return err
		}
		e.freed = append(e.freed, extent{v.block.Offset, Unicode.BlockExtent(v.block.Size)})
		stack = append(append(stack, leaves...), trees...)
	}
	return nil
}

// Node looks up a node as it is with the changes.
func (e *Editor) Node(id NID) (Node, bool, error) { return e.view.Node(id) }

// CommittedNode looks up a node as the file has it, without the changes.
func (e *Editor) CommittedNode(id NID) (Node, bool, error) {
	p, i, err := e.view.find(PageNodeBTree, uint64(id))
	if p == nil || err != nil {
		return Node{}, false, err
	}
	return p.Nodes[i], true, nil
}

// SetNode adds a node or replaces the one with its identifier. The node takes
// over a reference to its data and subnode blocks; what it had before and no
// longer names is released.
func (e *Editor) SetNode(n Node) error {
	if err := e.usable(); err != nil {
		return err
	}
	if n.NID == 0 {
		return fmt.Errorf("%w: node zero", ErrInvalid)
	}
	old, had, err := e.nbt.get(uint64(n.NID))
	if err != nil {
		return err
	}
	if err := e.put(&e.nbt, uint64(n.NID), leafEntry{node: n}); err != nil {
		return err
	}
	e.noteNID(n.NID)
	if had && old.node.Data != n.Data {
		if err := e.Release(old.node.Data); err != nil {
			return err
		}
	}
	if had && old.node.Sub != n.Sub {
		return e.Release(old.node.Sub)
	}
	return nil
}

// RemoveNode removes a node and releases its blocks. It reports whether there
// was one.
func (e *Editor) RemoveNode(id NID) (bool, error) {
	if err := e.usable(); err != nil {
		return false, err
	}
	old, had, err := e.nbt.get(uint64(id))
	if err != nil || !had {
		return false, err
	}
	if err := e.delete(&e.nbt, uint64(id)); err != nil {
		return false, err
	}
	if err := e.Release(old.node.Data); err != nil {
		return false, err
	}
	return true, e.Release(old.node.Sub)
}

// SetParent changes the folder a node belongs to. It reports whether there is
// such a node.
func (e *Editor) SetParent(id, parent NID) (bool, error) {
	if err := e.usable(); err != nil {
		return false, err
	}
	v, ok, err := e.nbt.get(uint64(id))
	if err != nil || !ok {
		return false, err
	}
	v.node.Parent = parent
	return true, e.put(&e.nbt, uint64(id), v)
}

// Counter returns the highest index given out for a type of node.
func (e *Editor) Counter(t NIDType) uint32 { return e.counters[t&31] }

// noteNID raises the counter of the identifier's type to its index.
func (e *Editor) noteNID(id NID) {
	if t := id.Type(); id.Index() > e.counters[t] {
		e.counters[t] = id.Index()
	}
}

// AllocateNID takes an identifier of the type that no node has: the next after
// the header's counter. A rollback does not give it back.
func (e *Editor) AllocateNID(t NIDType) (NID, error) {
	if err := e.usable(); err != nil {
		return 0, err
	}
	for {
		n := e.counters[t&31]
		if n >= maxNIDIndex {
			return 0, ErrNIDSpace
		}
		e.counters[t&31] = n + 1
		id := NID((n+1)<<5) | NID(t&31)
		_, taken, err := e.nbt.get(uint64(id))
		if err != nil {
			return 0, err
		}
		if !taken {
			return id, nil
		}
	}
}
