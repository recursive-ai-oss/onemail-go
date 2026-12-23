package ltp

import (
	"cmp"
	"fmt"
	"io"
	"slices"

	"recursiveai.org/go/onemail/internal/inmem"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Node is what a property context or table was written as: the data of its
// node and the subnodes made for it. The caller adds its own subnodes and
// writes the subnode tree.
type Node struct {
	Data     ndb.BID
	Subnodes []ndb.Subnode
	// HeapBlocks is the number of blocks of the heap and Length the bytes of
	// data in the heap and in the subnodes made for it.
	HeapBlocks int
	Length     int64
}

// values places the values of one property context or table: in the heap, or
// in a subnode when too long for it.
type values struct {
	blocks *ndb.BlockBuilder
	next   func() ndb.NID
	subs   []ndb.Subnode
	length int64
}

func newValues(b *ndb.BlockBuilder, next func() ndb.NID) values {
	if next == nil {
		n := ndb.NID(0)
		next = func() ndb.NID {
			n++
			return n<<5 | ndb.NID(ndb.NIDTypeLTP)
		}
	}
	return values{blocks: b, next: next}
}

// spill writes a long value to a subnode of its own.
func (v *values) spill(r io.Reader, size int64) (ndb.NID, error) {
	info, err := v.blocks.WriteData(io.LimitReader(r, size))
	if err != nil {
		return 0, err
	}
	if info.Length != size {
		return 0, io.ErrUnexpectedEOF
	}
	return v.subnode(info.Root, size), nil
}

// subnode names the data tree of a value of size bytes.
func (v *values) subnode(root ndb.BID, size int64) ndb.NID {
	id := v.next()
	v.subs = append(v.subs, ndb.Subnode{NID: id, Data: root})
	v.length += size
	return id
}

// read returns a value short enough for the heap, or writes a longer one to a
// subnode. borrowed reports that b is the caller's own memory, which has to be
// copied to be kept.
func (v *values) read(c item.Content) (b []byte, borrowed bool, sub ndb.NID, err error) {
	if c == nil {
		return nil, false, 0, nil
	}
	// Bytes already in memory need no reader and no copy of their own.
	borrowed = true
	if k, ok := c.(inmem.Kept); ok {
		c, borrowed = k.Content, false
	}
	if m, ok := c.(inmem.Content); ok {
		switch {
		case len(m) == 0:
			return nil, false, 0, nil
		case len(m) <= MaxAllocation:
			return m, borrowed, 0, nil
		}
		info, err := v.blocks.Data(m)
		if err != nil {
			return nil, false, 0, err
		}
		return nil, false, v.subnode(info.Root, info.Length), nil
	}
	size, err := c.Size()
	if err != nil || size == 0 {
		return nil, false, 0, err
	}
	r, err := c.Open()
	if err != nil {
		return nil, false, 0, err
	}
	defer r.Close()
	if size > MaxAllocation {
		sub, err = v.spill(r, size)
		return nil, false, sub, err
	}
	b = make([]byte, size)
	_, err = io.ReadFull(r, b)
	return b, false, 0, err
}

// inlineFixed reports whether a property context holds a value of the type in
// its record.
func inlineFixed(t mapi.PropType) bool { n := typeSize(t); return n > 0 && n <= 4 }

// Storable reports whether a property context or table can hold a value of the
// type and, for a type of fixed size, of that many bytes.
func Storable(t mapi.PropType, size int64) bool {
	if t.Multi() {
		switch e := t.Element(); {
		case e == mapi.TypeString8 || e == mapi.TypeUnicode || e == mapi.TypeBinary:
			return true
		case typeSize(e) > 1 && e != mapi.TypeError:
			return size%int64(typeSize(e)) == 0
		}
		return false
	}
	if n := typeSize(t); n > 0 {
		return size == int64(n)
	}
	return t == mapi.TypeString8 || t == mapi.TypeUnicode || t == mapi.TypeBinary || t == mapi.TypeObject
}

// PropertyBuilder writes a property context (MS-PST section 2.3.3). Short
// values are held until Finish; long ones are written to subnodes at once.
type PropertyBuilder struct {
	values
	props []builtProperty
	seen  map[uint16]bool // nil while the properties are few enough to search
	first [24]builtProperty
	// held is where the values copied for the heap are kept.
	held []byte
	// sizeAt is the property Finish sets to sizeBelow plus the heap's length.
	sizeAt    int
	sizeBelow int64
}

type builtProperty struct {
	id    uint16
	t     mapi.PropType
	hnid  uint32 // or the value itself, for a short fixed one
	bytes []byte // of a value going to the heap
}

// NewPropertyBuilder returns a builder of a property context whose blocks b
// makes. next gives the identifiers of the subnodes it needs; nil counts from
// 1 with the list and table node type.
func NewPropertyBuilder(b *ndb.BlockBuilder, next func() ndb.NID) *PropertyBuilder {
	p := &PropertyBuilder{values: newValues(b, next), sizeAt: -1}
	p.props = p.first[:0]
	return p
}

// Len returns the number of properties.
func (p *PropertyBuilder) Len() int { return len(p.props) }

// has reports that a property has been set.
func (p *PropertyBuilder) has(id uint16) bool {
	if p.seen != nil {
		return p.seen[id]
	}
	return slices.ContainsFunc(p.props, func(q builtProperty) bool { return q.id == id })
}

// hold copies a value into memory of the builder's own.
func (p *PropertyBuilder) hold(b []byte) []byte {
	if len(b) > cap(p.held)-len(p.held) {
		// What was held before stays where it is.
		p.held = make([]byte, 0, max(len(b), 512, min(2*cap(p.held), 32<<10)))
	}
	n := len(p.held)
	p.held = append(p.held, b...)
	return p.held[n:len(p.held):len(p.held)]
}

func (p *PropertyBuilder) add(prop builtProperty) error {
	if p.has(prop.id) {
		return fmt.Errorf("%w: property %#04x twice", ndb.ErrInvalid, prop.id)
	}
	p.props = append(p.props, prop)
	switch {
	case p.seen != nil:
		p.seen[prop.id] = true
	case len(p.props) > 48:
		p.seen = make(map[uint16]bool, len(p.props))
		for _, q := range p.props {
			p.seen[q.id] = true
		}
	}
	return nil
}

// Set adds a property with its value as stored: see [Storable] for the types
// and sizes taken. A nil value is an empty one.
func (p *PropertyBuilder) Set(id uint16, t mapi.PropType, value item.Content) error {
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
	if p.has(id) {
		return fmt.Errorf("%w: property %#04x twice", ndb.ErrInvalid, id)
	}
	b, borrowed, sub, err := p.read(value)
	if err != nil {
		return err
	}
	prop := builtProperty{id: id, t: t, hnid: uint32(sub), bytes: b}
	if inlineFixed(t) {
		var field [4]byte
		copy(field[:], b)
		prop.hnid, prop.bytes = le.Uint32(field[:]), nil
	} else if borrowed {
		prop.bytes = p.hold(b)
	}
	return p.add(prop)
}

// SetSubnode adds a property whose value is the data of a subnode the caller
// writes.
func (p *PropertyBuilder) SetSubnode(id uint16, t mapi.PropType, nid ndb.NID) error {
	if nid.Type() == 0 || inlineFixed(t) {
		return fmt.Errorf("%w: property %#04x in subnode %#x", ndb.ErrInvalid, id, uint32(nid))
	}
	return p.add(builtProperty{id: id, t: t, hnid: uint32(nid)})
}

// SetObject adds a property of type object that refers to a subnode the caller
// writes, with the object's size (MS-PST section 2.3.3.5).
func (p *PropertyBuilder) SetObject(id uint16, nid ndb.NID, size uint32) error {
	b := le.AppendUint32(le.AppendUint32(nil, uint32(nid)), size)
	return p.add(builtProperty{id: id, t: mapi.TypeObject, bytes: b})
}

// SetTotalSize adds a 32-bit integer that Finish sets to below plus the length
// of this context's heap, as the size of a message is counted.
func (p *PropertyBuilder) SetTotalSize(id uint16, below int64) error {
	if err := p.add(builtProperty{id: id, t: mapi.TypeInt32}); err != nil {
		return err
	}
	p.sizeAt, p.sizeBelow = len(p.props)-1, below
	return nil
}

// Finish writes the heap.
func (p *PropertyBuilder) Finish() (Node, error) {
	var sizeID uint16
	if p.sizeAt >= 0 {
		sizeID = p.props[p.sizeAt].id
	}
	slices.SortFunc(p.props, func(a, b builtProperty) int { return cmp.Compare(a.id, b.id) })
	// The size is that of the heap, which is known once it is laid out and does
	// not depend on the value: build it, then build it again with the value.
	var size int64
	if p.sizeAt >= 0 {
		p.sizeAt = slices.IndexFunc(p.props, func(q builtProperty) bool { return q.id == sizeID })
		// The size counts the heap it is in, so that is laid out once
		// without writing it.
		info, err := p.heap(&HeapBuilder{client: ClientPropertyContext})
		if err != nil {
			return Node{}, err
		}
		size = info.Length + p.length
		total := min(p.sizeBelow+size, 1<<31-1)
		p.props[p.sizeAt].hnid = uint32(total)
	}
	info, err := p.heap(NewHeapBuilder(p.blocks, ClientPropertyContext))
	if err != nil {
		return Node{}, err
	}
	return Node{Data: info.Root, Subnodes: p.subs, HeapBlocks: info.Blocks, Length: p.length + info.Length}, nil
}

func (p *PropertyBuilder) heap(h *HeapBuilder) (ndb.DataInfo, error) {
	t, err := NewBTHBuilder(h, 2, 6)
	if err != nil {
		return ndb.DataInfo{}, err
	}
	h.SetRoot(t.HID())
	var few [48]uint32
	hnids := few[:]
	if len(p.props) > len(few) {
		hnids = make([]uint32, len(p.props))
	}
	for i, q := range p.props {
		hnids[i] = q.hnid
		if len(q.bytes) > 0 {
			id, err := h.Alloc(q.bytes)
			if err != nil {
				return ndb.DataInfo{}, err
			}
			hnids[i] = uint32(id)
		}
	}
	for i, q := range p.props {
		var key [2]byte
		var value [6]byte
		le.PutUint16(key[:], q.id)
		le.PutUint16(value[:], uint16(q.t))
		le.PutUint32(value[2:], hnids[i])
		if err := t.Add(key[:], value[:]); err != nil {
			return ndb.DataInfo{}, err
		}
	}
	if err := t.Finish(); err != nil {
		return ndb.DataInfo{}, err
	}
	return h.Finish()
}

// Cell is the value of one column in a row being added.
type Cell struct {
	// Column is the position in [TableBuilder.Columns].
	Column int
	// Value is the value as stored; nil is an empty one.
	Value item.Content
	// Subnode, when not 0, is a subnode the caller writes that holds the value.
	Subnode ndb.NID
}

// TableOptions sets how a table is written. The zero value is usable.
type TableOptions struct {
	// Ascending says that rows are added in rising order of their identifiers.
	// The row index is then written as it goes and takes no memory per row.
	Ascending bool
	// NextSubnode gives the identifiers of the subnodes the table needs; nil
	// counts from 1 with the list and table node type.
	NextSubnode func() ndb.NID
}

// TableBuilder writes a table context (MS-PST section 2.3.4) row by row.
type TableBuilder struct {
	values
	tags    []mapi.Tag
	columns []Column
	rowSize int
	groups  [4]int // ends of the 8- and 4-byte, 2-byte, 1-byte cells and of the row
	heap    *HeapBuilder
	info    []byte
	index   *BTHBuilder
	sorted  bool
	ids     map[uint32]uint32 // row identifier to position, when unsorted
	rows    int
	last    uint32
	pending []byte
	row     []byte // the row being made
	matrix  *ndb.TreeWriter
	err     error
}

// repeats reports that a tag is there twice in a sorted list.
func repeats(tags []mapi.Tag) bool {
	for i := 1; i < len(tags); i++ {
		if tags[i] == tags[i-1] {
			return true
		}
	}
	return false
}

// maxColumns is what the count in the table's description holds.
const maxColumns = 255

// NewTableBuilder returns a builder of a table with the columns, to which the
// row identifier and version columns are added when missing. A tag may appear
// once.
func NewTableBuilder(b *ndb.BlockBuilder, columns []mapi.Tag, opt TableOptions) (*TableBuilder, error) {
	rowID := mapi.MakeTag(mapi.ID(ColumnRowID), mapi.TypeInt32)
	version := mapi.MakeTag(mapi.ID(ColumnRowVersion), mapi.TypeInt32)
	tags := slices.Clone(columns)
	for _, t := range []mapi.Tag{rowID, version} {
		if !slices.ContainsFunc(tags, func(c mapi.Tag) bool { return c.ID() == t.ID() }) {
			tags = append(tags, t)
		}
	}
	slices.SortFunc(tags, func(a, b mapi.Tag) int {
		return cmp.Compare(uint32(a.ID())<<16|uint32(a.Type()), uint32(b.ID())<<16|uint32(b.Type()))
	})
	if len(tags) > maxColumns || repeats(tags) ||
		!slices.Contains(tags, rowID) || !slices.Contains(tags, version) {
		return nil, fmt.Errorf("%w: %d columns, repeated or with another row identifier", ndb.ErrInvalid, len(tags))
	}
	t := &TableBuilder{values: newValues(b, opt.NextSubnode), tags: tags, columns: make([]Column, len(tags)), sorted: opt.Ascending}
	for i, tag := range tags {
		size := 4
		if n := typeSize(tag.Type()); n > 0 && n <= 8 {
			size = n
		}
		t.columns[i] = Column{ID: uint16(tag.ID()), Type: tag.Type(), Size: size}
	}
	// The identifier and version lead; then 8-byte, 4-byte, 2-byte and 1-byte
	// cells, and a bit for each cell in the same order.
	offset, bit := 0, 0
	place := func(c *Column) {
		c.Offset, c.Bit = offset, bit
		offset += c.Size
		bit++
	}
	for _, tag := range []mapi.Tag{rowID, version} {
		place(&t.columns[slices.Index(tags, tag)])
	}
	for group, size := range []int{8, 4, 2, 1} {
		for i := range t.columns {
			c := &t.columns[i]
			if c.Size == size && c.ID != ColumnRowID && c.ID != ColumnRowVersion {
				place(c)
			}
		}
		if group > 0 {
			t.groups[group-1] = offset
		}
	}
	t.rowSize = offset + (bit+7)/8
	t.groups[3] = t.rowSize
	t.heap = NewHeapBuilder(b, ClientTableContext)
	var err error
	if t.index, err = NewBTHBuilder(t.heap, 4, 4); err != nil {
		return nil, err
	}
	var root HID
	if root, t.info, err = t.heap.Pin(tcInfoSize + tcColumnSize*len(tags)); err != nil {
		return nil, err
	}
	t.heap.SetRoot(root)
	if !t.sorted {
		t.ids = map[uint32]uint32{}
	}
	return t, nil
}

// Columns returns the columns in the order of the table's description.
func (t *TableBuilder) Columns() []Column { return t.columns }

// RowSize returns the bytes of a row and RowsPerBlock the rows in each block of
// a row matrix too long for the heap.
func (t *TableBuilder) RowSize() int { return t.rowSize }

// RowsPerBlock returns the number of rows a block of the row matrix holds.
func (t *TableBuilder) RowsPerBlock() int { return heapBlockData / t.rowSize }

// Len returns the number of rows added.
func (t *TableBuilder) Len() int { return t.rows }

// AddRow adds a row. A column with no cell is absent from the row. An error
// leaves the table unusable.
func (t *TableBuilder) AddRow(id uint32, cells []Cell) error {
	if t.err != nil {
		return t.err
	}
	t.err = t.addRow(id, cells)
	return t.err
}

func (t *TableBuilder) addRow(id uint32, cells []Cell) error {
	if t.sorted {
		if t.rows > 0 && id <= t.last {
			return fmt.Errorf("%w: row %#x out of order", ndb.ErrState, id)
		}
	} else if _, ok := t.ids[id]; ok {
		return fmt.Errorf("%w: row %#x twice", ndb.ErrState, id)
	}
	if t.row == nil {
		t.row = make([]byte, t.rowSize)
		t.pending = make([]byte, 0, 4*t.rowSize)
	}
	row := t.row
	clear(row)
	bitmap := t.groups[2]
	exists := func(c Column) { row[bitmap+c.Bit/8] |= 0x80 >> (c.Bit % 8) }
	for _, cell := range cells {
		if cell.Column < 0 || cell.Column >= len(t.columns) {
			return fmt.Errorf("%w: column %d", ndb.ErrInvalid, cell.Column)
		}
		c := t.columns[cell.Column]
		if c.ID == ColumnRowID {
			continue
		}
		at := row[c.Offset : c.Offset+c.Size]
		if cell.Subnode != 0 {
			if c.Size != 4 || typeSize(c.Type) == 4 {
				return fmt.Errorf("%w: column %#04x in a subnode", ndb.ErrInvalid, c.ID)
			}
			le.PutUint32(at, uint32(cell.Subnode))
			exists(c)
			continue
		}
		var size int64
		if cell.Value != nil {
			var err error
			if size, err = cell.Value.Size(); err != nil {
				return err
			}
		}
		if !Storable(c.Type, size) {
			return fmt.Errorf("%w: column %#04x of %d bytes", ndb.ErrInvalid, c.ID, size)
		}
		b, _, sub, err := t.read(cell.Value)
		if err != nil {
			return err
		}
		switch n := typeSize(c.Type); {
		case n > 0 && n <= 8:
			copy(at, b)
		case sub != 0:
			le.PutUint32(at, uint32(sub))
		case len(b) > 0:
			hid, err := t.heap.Alloc(b)
			if err != nil {
				return err
			}
			le.PutUint32(at, uint32(hid))
		default:
			clear(at)
		}
		exists(c)
	}
	// The identifier and version are in every row.
	le.PutUint32(row, id)
	for _, c := range t.columns[:] {
		if c.ID == ColumnRowID || c.ID == ColumnRowVersion {
			exists(c)
		}
	}
	// A block is written when a row follows it, so that the last block ends at
	// its last row.
	if len(t.pending) == t.RowsPerBlock()*t.rowSize {
		if t.matrix == nil {
			t.matrix = t.blocks.Tree()
		}
		if err := t.matrix.Add(append(t.pending, make([]byte, heapBlockData-len(t.pending))...)); err != nil {
			return err
		}
		t.length += heapBlockData
		t.pending = t.pending[:0]
	}
	t.pending = append(t.pending, row...)
	if t.sorted {
		var key, value [4]byte
		le.PutUint32(key[:], id)
		le.PutUint32(value[:], uint32(t.rows))
		if err := t.index.Add(key[:], value[:]); err != nil {
			return err
		}
		t.last = id
	} else {
		t.ids[id] = uint32(t.rows)
	}
	t.rows++
	return nil
}

// Finish writes what is left of the matrix, the row index and the heap.
func (t *TableBuilder) Finish() (Node, error) {
	if t.err != nil {
		return Node{}, t.err
	}
	t.err = ndb.ErrState
	if !t.sorted {
		ids := make([]uint32, 0, len(t.ids))
		for id := range t.ids {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			if err := t.index.Add(le.AppendUint32(nil, id), le.AppendUint32(nil, t.ids[id])); err != nil {
				return Node{}, err
			}
		}
	}
	if err := t.index.Finish(); err != nil {
		return Node{}, err
	}
	var hnid uint32
	switch {
	case t.matrix == nil && len(t.pending) == 0:
	case t.matrix == nil && len(t.pending) <= MaxAllocation:
		id, err := t.heap.Alloc(t.pending)
		if err != nil {
			return Node{}, err
		}
		hnid = uint32(id)
	default:
		if t.matrix == nil {
			t.matrix = t.blocks.Tree()
		}
		if err := t.matrix.Add(t.pending); err != nil {
			return Node{}, err
		}
		t.length += int64(len(t.pending))
		info, err := t.matrix.Finish()
		if err != nil {
			return Node{}, err
		}
		nid := t.next()
		t.subs = append(t.subs, ndb.Subnode{NID: nid, Data: info.Root})
		hnid = uint32(nid)
	}
	t.info[0], t.info[1] = ClientTableContext, byte(len(t.columns))
	for i, end := range t.groups {
		le.PutUint16(t.info[2+2*i:], uint16(end))
	}
	le.PutUint32(t.info[10:], uint32(t.index.HID()))
	le.PutUint32(t.info[14:], hnid)
	for i, c := range t.columns {
		d := t.info[tcInfoSize+tcColumnSize*i:]
		le.PutUint32(d, uint32(c.ID)<<16|uint32(c.Type))
		le.PutUint16(d[4:], uint16(c.Offset))
		d[6], d[7] = byte(c.Size), byte(c.Bit)
	}
	info, err := t.heap.Finish()
	if err != nil {
		return Node{}, err
	}
	return Node{Data: info.Root, Subnodes: t.subs, HeapBlocks: info.Blocks, Length: t.length + info.Length}, nil
}
