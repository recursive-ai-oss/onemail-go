package ltp

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/internal/ndbhook"
	"recursiveai.org/go/onemail/pst/ndb"
)

// ErrRewrite is returned for a property context or table that cannot be
// written again without losing something of it, being damaged or of a shape
// this package does not write.
var ErrRewrite = errors.New("pst: the structure cannot be rewritten without loss")

// Rewritten is a property context or table written again. The caller gives the
// node the data and a subnode tree of Subnodes and Kept together.
type Rewritten struct {
	Node
	// Kept are the subnodes of the old node that the new one still needs,
	// those this package does not know included. Their blocks gain a reference
	// from the new subnode tree.
	Kept []ndb.Subnode
}

// wholeSubnodes lists the subnodes of a heap that is to be written again. What
// the list lacked would be freed with the old tree, so it must lack nothing.
func wholeSubnodes(h *Heap) (ndb.Subnodes, error) {
	whole, err := ndbhook.SubnodesWhole(h.f, uint64(h.sub))
	if err != nil {
		return nil, err
	}
	if !whole {
		return nil, fmt.Errorf("%w: not every subnode can be read", ErrRewrite)
	}
	return h.Subnodes()
}

// PropertyEditor changes a property context. Properties not touched keep their
// type and bytes, whatever they are.
type PropertyEditor struct {
	h       *Heap
	b       *ndb.BlockBuilder
	records map[uint16]builtProperty
	set     map[uint16]item.Content
	subs    ndb.Subnodes
	dropped map[ndb.NID]bool
	sizeID  uint16
	below   int64
	sized   bool
}

// EditProperties opens the property context of h to be written again with
// blocks made by b. It returns ErrRewrite when not all of it can be read.
func EditProperties(h *Heap, b *ndb.BlockBuilder) (*PropertyEditor, error) {
	pc, err := h.PropertyContext()
	if err != nil {
		return nil, err
	}
	if pc == nil {
		return nil, ErrRewrite
	}
	subs, err := wholeSubnodes(h)
	if err != nil {
		return nil, err
	}
	e := &PropertyEditor{h: h, b: b, records: map[uint16]builtProperty{}, set: map[uint16]item.Content{},
		subs: subs, dropped: map[ndb.NID]bool{}}
	for r, err := range pc.t.Records() {
		if err != nil {
			return nil, err
		}
		if len(r.Key) != 2 || len(r.Value) != 6 {
			return nil, ErrRewrite
		}
		p := builtProperty{id: le.Uint16(r.Key), t: mapi.PropType(le.Uint16(r.Value)), hnid: le.Uint32(r.Value[2:])}
		if _, ok := e.records[p.id]; ok {
			return nil, ErrRewrite
		}
		if !inlineFixed(p.t) && p.hnid != 0 {
			if HNID(p.hnid).IsHID() {
				v, ok, err := h.Alloc(HID(p.hnid))
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, ErrRewrite
				}
				p.bytes, p.hnid = slices.Clone(v), 0
			} else if _, ok := subs.Find(ndb.NID(p.hnid)); !ok {
				return nil, ErrRewrite
			}
		}
		e.records[p.id] = p
	}
	if err := e.checkSubnodes(); err != nil {
		return nil, err
	}
	if len(h.Defects()) > 0 {
		return nil, ErrRewrite
	}
	return e, nil
}

// The subnodes of a message that hold its tables (MS-PST section 2.4.5).
const (
	attachmentTable ndb.NID = 0x671
	recipientTable  ndb.NID = 0x692
)

// checkSubnodes refuses properties that share a subnode, or that name one a
// message keeps its recipients or attachments in: rewriting or deleting one of
// them would take the data from the other.
func (e *PropertyEditor) checkSubnodes() error {
	named := map[ndb.NID]bool{}
	for _, p := range e.records {
		var n ndb.NID
		switch {
		case inlineFixed(p.t):
			continue
		case p.hnid != 0:
			n = ndb.NID(p.hnid)
		}
		// An object's value names the subnode that holds it (MS-PST section
		// 2.3.3.5), or in some files is that identifier alone.
		if p.t == mapi.TypeObject && len(p.bytes) >= 4 {
			n = ndb.NID(le.Uint32(p.bytes))
			if _, ok := e.subs.Find(n); !ok {
				continue
			}
		}
		if n == 0 {
			continue
		}
		if named[n] || n == attachmentTable || n == recipientTable || n.Type() == ndb.NIDTypeAttachment {
			return fmt.Errorf("%w: subnode %#x is used twice", ErrRewrite, uint32(n))
		}
		named[n] = true
	}
	return nil
}

// Has reports whether there is a property with the identifier.
func (e *PropertyEditor) Has(id uint16) bool {
	_, ok := e.records[id]
	return ok
}

// Delete removes a property.
func (e *PropertyEditor) Delete(id uint16) {
	if p, ok := e.records[id]; ok && !inlineFixed(p.t) && p.bytes == nil && p.hnid != 0 {
		e.dropped[ndb.NID(p.hnid)] = true
	}
	delete(e.records, id)
	delete(e.set, id)
}

// Set adds or replaces a property, its value as [Storable] takes it.
func (e *PropertyEditor) Set(id uint16, t mapi.PropType, value item.Content) error {
	var size int64
	if value != nil {
		var err error
		if size, err = value.Size(); err != nil {
			return err
		}
	}
	if !Storable(t, size) {
		return fmt.Errorf("%w: property %#04x of type %#04x and %d bytes", ndb.ErrInvalid, id, uint16(t), size)
	}
	e.Delete(id)
	e.records[id] = builtProperty{id: id, t: t}
	e.set[id] = value
	return nil
}

// SetTotalSize sets a 32-bit integer that Finish makes below plus the length of
// the heap, as the size of a message is counted.
func (e *PropertyEditor) SetTotalSize(id uint16, below int64) {
	e.Delete(id)
	e.sizeID, e.below, e.sized = id, below, true
}

// Finish writes the property context. next gives identifiers for new subnodes;
// those of the old node are passed over.
func (e *PropertyEditor) Finish(next func() ndb.NID) (Rewritten, error) {
	p := NewPropertyBuilder(e.b, unused(next, e.subs))
	if e.sized {
		if err := p.SetTotalSize(e.sizeID, e.below); err != nil {
			return Rewritten{}, err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(e.records)) {
		r := e.records[id]
		if v, ok := e.set[id]; ok {
			if err := p.Set(id, r.t, v); err != nil {
				return Rewritten{}, err
			}
		} else if err := p.add(r); err != nil {
			return Rewritten{}, err
		}
	}
	n, err := p.Finish()
	if err != nil {
		return Rewritten{}, err
	}
	return Rewritten{Node: n, Kept: e.Kept()}, nil
}

// Kept returns the subnodes of the old node that are still needed, with the
// changes made so far.
func (e *PropertyEditor) Kept() ndb.Subnodes {
	var out ndb.Subnodes
	for _, s := range e.subs {
		if !e.dropped[s.NID] {
			out = append(out, s)
		}
	}
	return out
}

// unused passes over the identifiers of existing subnodes.
func unused(next func() ndb.NID, taken ndb.Subnodes) func() ndb.NID {
	if next == nil {
		n := ndb.NID(0)
		next = func() ndb.NID {
			n++
			return n<<5 | ndb.NID(ndb.NIDTypeLTP)
		}
	}
	return func() ndb.NID {
		for {
			id := next()
			if _, ok := taken.Find(id); !ok {
				return id
			}
		}
	}
}

// TableEditor changes the rows of a table. The table keeps its columns; the
// whole of it is written again, a row at a time, so memory is that of the
// changes and not of the table. Rows come out in the order of their
// identifiers.
type TableEditor struct {
	tc *TableContext
	b  *ndb.BlockBuilder
	// changes holds the new cells of a row, or nil for one removed.
	changes map[uint32][]Cell
	rows    int
}

// EditTable opens a table to be changed, its blocks made by b. It returns
// ErrRewrite for a table whose layout cannot be reproduced.
func EditTable(tc *TableContext, b *ndb.BlockBuilder) (*TableEditor, error) {
	if tc == nil || tc.index == nil || len(tc.h.Defects()) > 0 {
		return nil, ErrRewrite
	}
	for _, c := range tc.columns {
		size := 4
		if n := typeSize(c.Type); n > 0 && n <= 8 {
			size = n
		}
		if c.Size != size || typeSize(c.Type) == 0 && !knownVariable(c.Type) {
			return nil, ErrRewrite
		}
	}
	return &TableEditor{tc: tc, b: b, changes: map[uint32][]Cell{}, rows: tc.Len()}, nil
}

// Columns returns the table's columns, which [Cell.Column] counts in.
func (e *TableEditor) Columns() []Column { return e.tc.columns }

// Len returns the number of rows with the changes.
func (e *TableEditor) Len() int { return e.rows }

// Changed reports whether any row has been removed, added or replaced.
func (e *TableEditor) Changed() bool { return len(e.changes) > 0 }

// Find reports whether there is a row with the identifier.
func (e *TableEditor) Find(id uint32) (bool, error) {
	if c, ok := e.changes[id]; ok {
		return c != nil, nil
	}
	_, ok, err := e.tc.Find(id)
	return ok, err
}

// Remove removes a row, if there is one.
func (e *TableEditor) Remove(id uint32) error {
	ok, err := e.Find(id)
	if ok {
		e.changes[id] = nil
		e.rows--
	}
	return err
}

// Upsert adds a row or replaces one. It returns ErrRewrite for a cell whose
// value its column cannot hold.
func (e *TableEditor) Upsert(id uint32, cells []Cell) error {
	for _, c := range cells {
		if c.Column < 0 || c.Column >= len(e.tc.columns) || c.Subnode != 0 {
			return ErrRewrite
		}
		var size int64
		if c.Value != nil {
			var err error
			if size, err = c.Value.Size(); err != nil {
				return err
			}
		}
		if !Storable(e.tc.columns[c.Column].Type, size) {
			return ErrRewrite
		}
	}
	ok, err := e.Find(id)
	if err != nil {
		return err
	}
	if !ok {
		e.rows++
	}
	e.changes[id] = append([]Cell{}, cells...)
	return nil
}

// Cells returns the cells of a row as they are now, for a row to be moved or
// changed in part.
func (e *TableEditor) Cells(id uint32) (cells []Cell, ok bool, err error) {
	if c, ok := e.changes[id]; ok {
		return slices.Clone(c), c != nil, nil
	}
	i, ok, err := e.tc.Find(id)
	if !ok || err != nil {
		return nil, false, err
	}
	row, ok, err := e.tc.Row(i)
	if err != nil {
		return nil, false, err
	}
	if !ok || row.ID() != id {
		return nil, false, ErrRewrite
	}
	cells, err = e.cells(row, nil)
	return cells, err == nil, err
}

// cells reads a row, noting in used the subnodes its cells are in.
func (e *TableEditor) cells(row Row, used map[ndb.NID]bool) ([]Cell, error) {
	var out []Cell
	for i, c := range e.tc.columns {
		v, ok := row.Cell(c)
		if !ok {
			continue
		}
		if used != nil && v.Storage() == InSubnode {
			used[ndb.NID(v.HNID())] = true
		}
		if c.ID == ColumnRowID {
			continue
		}
		// A long value stays where it is until it is copied.
		var value item.Content = v
		if v.Storage() == InSubnode {
			// A copy of what is partly missing would take its place.
			if v.Incomplete() {
				return nil, ErrRewrite
			}
		} else {
			b, err := v.Bytes()
			if err != nil {
				return nil, err
			}
			value = item.Bytes(b)
		}
		if len(e.tc.h.Defects()) > 0 {
			return nil, ErrRewrite
		}
		out = append(out, Cell{Column: i, Value: value})
	}
	return out, nil
}

// Finish writes the table with the changes. next gives identifiers for new
// subnodes; those of the old node are passed over.
func (e *TableEditor) Finish(next func() ndb.NID) (Rewritten, error) {
	subs, err := wholeSubnodes(e.tc.h)
	if err != nil {
		return Rewritten{}, err
	}
	tags := make([]mapi.Tag, len(e.tc.columns))
	for i, c := range e.tc.columns {
		tags[i] = mapi.MakeTag(mapi.ID(c.ID), c.Type)
	}
	t, err := NewTableBuilder(e.b, tags, TableOptions{Ascending: true, NextSubnode: unused(next, subs)})
	if err != nil {
		return Rewritten{}, fmt.Errorf("%w: %w", ErrRewrite, err)
	}
	// to maps a column of the old table to its place in the new one.
	to := make([]int, len(tags))
	for i, c := range e.tc.columns {
		to[i] = slices.IndexFunc(t.Columns(), func(n Column) bool { return n.ID == c.ID && n.Type == c.Type })
		if to[i] < 0 {
			return Rewritten{}, ErrRewrite
		}
	}
	add := func(id uint32, cells []Cell) error {
		for i := range cells {
			cells[i].Column = to[cells[i].Column]
		}
		return t.AddRow(id, cells)
	}
	changed := slices.Sorted(maps.Keys(e.changes))
	// addChanged adds the new and replaced rows below limit.
	addChanged := func(limit uint64) error {
		for len(changed) > 0 && uint64(changed[0]) < limit {
			if c := e.changes[changed[0]]; c != nil {
				if err := add(changed[0], slices.Clone(c)); err != nil {
					return err
				}
			}
			changed = changed[1:]
		}
		return nil
	}
	// Rows of a damaged table may all name one long value, which each would
	// get a copy of. Sound ones have each their own, within the file's size.
	var copied int64
	used := map[ndb.NID]bool{}
	if e.tc.matrixID != 0 && !e.tc.matrixID.IsHID() {
		used[ndb.NID(e.tc.matrixID)] = true
	}
	read, last := 0, uint64(0)
	for p, err := range e.tc.Index() {
		if err != nil {
			return Rewritten{}, err
		}
		row, ok, err := e.tc.Row(p.Row)
		if err != nil {
			return Rewritten{}, err
		}
		if !ok || row.ID() != p.ID || read > 0 && uint64(p.ID) <= last {
			return Rewritten{}, ErrRewrite
		}
		read, last = read+1, uint64(p.ID)
		cells, err := e.cells(row, used)
		if err != nil {
			return Rewritten{}, err
		}
		for _, c := range cells {
			if v, ok := c.Value.(Value); ok {
				size, err := v.Size()
				if err != nil {
					return Rewritten{}, err
				}
				if copied += size; copied > e.tc.h.f.Size() {
					return Rewritten{}, fmt.Errorf("%w: its rows share their values", ErrRewrite)
				}
			}
		}
		if err := addChanged(uint64(p.ID)); err != nil {
			return Rewritten{}, err
		}
		if _, ok := e.changes[p.ID]; !ok {
			if err := add(p.ID, cells); err != nil {
				return Rewritten{}, err
			}
		}
	}
	// Every row of the matrix must have been in the index.
	if read != e.tc.Len() || len(e.tc.h.Defects()) > 0 {
		return Rewritten{}, ErrRewrite
	}
	if err := addChanged(1 << 32); err != nil {
		return Rewritten{}, err
	}
	n, err := t.Finish()
	if err != nil {
		return Rewritten{}, err
	}
	out := Rewritten{Node: n}
	for _, s := range subs {
		if !used[s.NID] {
			out.Kept = append(out.Kept, s)
		}
	}
	return out, nil
}
