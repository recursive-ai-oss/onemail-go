package ltp

import (
	"iter"
	"slices"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// TableContext is a table: typed columns, rows of fixed size and an index from
// row identifier to position (MS-PST section 2.3.4). Rows are read as they are
// asked for.
type TableContext struct {
	h       *Heap
	columns []Column
	rowSize int
	// bitmap is where the cell existence bits start in a row.
	bitmap int

	// The row matrix is one heap allocation or the data of a subnode, in
	// which no row straddles a block.
	matrixID       HNID
	matrix         []byte
	data           *ndb.Data
	perBlock, rows int

	index *BTH
}

// Column is a column of a table.
type Column struct {
	ID   uint16
	Type mapi.PropType
	// Offset and Size place the cell in a row.
	Offset, Size int
	// Bit is the column's bit in the cell existence map.
	Bit int
}

// The columns every table has: the row's identifier and version.
const (
	ColumnRowID      uint16 = 0x67f2
	ColumnRowVersion uint16 = 0x67f3
)

const (
	tcInfoSize   = 22
	tcColumnSize = 8
)

// TableContext opens the heap as a table. It returns nil, with a defect, when
// the heap holds something else or the table's description is unusable.
func (h *Heap) TableContext() (*TableContext, error) {
	if !h.ok {
		return nil, nil
	}
	if h.client != ClientTableContext {
		h.report(DefectHeapClientSignature, h.offset(0), 0)
		return nil, nil
	}
	info, ok, err := h.Alloc(h.root)
	if !ok || err != nil {
		return nil, err
	}
	badInfo := func() (*TableContext, error) {
		h.report(DefectTCBadInfo, h.offset(h.root.Block()), 0)
		return nil, nil
	}
	if len(info) < tcInfoSize || info[0] != ClientTableContext || len(info) < tcInfoSize+int(info[1])*tcColumnSize {
		return badInfo()
	}
	// The ends of the groups of 8- and 4-byte, 2-byte and 1-byte cells and of
	// the existence bits, which is the row size.
	cells, rowSize := int(le.Uint16(info[6:])), int(le.Uint16(info[8:]))
	if le.Uint16(info[2:]) > le.Uint16(info[4:]) || int(le.Uint16(info[4:])) > cells || cells > rowSize || rowSize < 4 {
		return badInfo()
	}
	t := &TableContext{h: h, rowSize: rowSize, bitmap: cells}
	for i := range int(info[1]) {
		c := info[tcInfoSize+i*tcColumnSize:]
		tag := le.Uint32(c)
		col := Column{ID: uint16(tag >> 16), Type: mapi.PropType(tag), Offset: int(le.Uint16(c[4:])), Size: int(c[6]), Bit: int(c[7])}
		if col.Size == 0 || col.Offset+col.Size > cells || col.Bit/8 >= rowSize-cells {
			h.report(DefectTCBadLayout, h.offset(h.root.Block()), uint32(i))
			continue
		}
		if !cellShape(col.Type, col.Size) {
			h.report(DefectTCCellShape, h.offset(h.root.Block()), uint32(i))
		}
		t.columns = append(t.columns, col)
	}
	if t.index, err = h.BTH(HID(le.Uint32(info[10:]))); err != nil {
		return nil, err
	}
	// The index maps a 4-byte row identifier to a position of 4 bytes, or of 2
	// in an ANSI file. Outlook writes both shapes in ANSI files.
	if x := t.index; x != nil && (x.KeySize != 4 || x.ValueSize != 2 && x.ValueSize != 4) {
		h.report(DefectTCRowIndexShape, h.offset(h.root.Block()), 0)
		t.index = nil
	}
	t.matrixID = HNID(le.Uint32(info[14:]))
	return t, t.openMatrix(t.matrixID)
}

// typeSize returns the size of a fixed-size property type, 0 for another.
func typeSize(typ mapi.PropType) int {
	switch typ {
	case mapi.TypeFloat64, mapi.TypeCurrency, mapi.TypeAppTime, mapi.TypeInt64, mapi.TypeTime:
		return 8
	case mapi.TypeGUID:
		return 16
	}
	return max(inlineSize(typ), 0)
}

// knownVariable reports a type whose values have no fixed size.
func knownVariable(typ mapi.PropType) bool {
	switch typ {
	case mapi.TypeObject, mapi.TypeString8, mapi.TypeUnicode, mapi.TypeServerID, mapi.TypeRestriction,
		mapi.TypeRuleAction, mapi.TypeBinary:
		return true
	}
	return typ.Multi()
}

// cellShape reports whether a cell of size bytes can hold a value of the type:
// the value itself or, in four bytes, its address.
func cellShape(typ mapi.PropType, size int) bool {
	if n := typeSize(typ); n > 0 {
		return size == n && n <= 8 || size == 4 && n > 4
	}
	if knownVariable(typ) {
		return size == 4
	}
	return size == 1 || size == 2 || size == 4 || size == 8
}

func (t *TableContext) openMatrix(id HNID) error {
	outOfRange := func() { t.h.report(DefectTCRowOutOfRange, -1, 0) }
	switch {
	case id == 0:
		return nil
	case id.IsHID():
		b, ok, err := t.h.Alloc(HID(id))
		if !ok || err != nil {
			return err
		}
		if len(b)%t.rowSize != 0 {
			outOfRange()
		}
		t.matrix, t.rows = b, len(b)/t.rowSize
		return nil
	}
	e, ok, err := t.h.Subnode(ndb.NID(id))
	if !ok || err != nil {
		return err
	}
	d, err := t.h.f.Data(e.Data)
	if err != nil || d.Blocks() == 0 {
		return err
	}
	// The first block says how many rows a block holds; a missing one leaves
	// the next to say so.
	for i := range d.Blocks() {
		if n := d.BlockSize(i) / t.rowSize; n > 0 {
			t.data, t.perBlock = d, n
			break
		}
	}
	if t.data == nil {
		outOfRange()
		return nil
	}
	last := d.Blocks() - 1
	t.rows = last*t.perBlock + min(d.BlockSize(last)/t.rowSize, t.perBlock)
	return nil
}

// Columns returns the table's columns in the order of its description, those
// that cannot be read left out. The caller must not modify the result.
func (t *TableContext) Columns() []Column { return t.columns }

// Column returns the first column with the property identifier.
func (t *TableContext) Column(id uint16) (Column, bool) {
	i := slices.IndexFunc(t.columns, func(c Column) bool { return c.ID == id })
	if i < 0 {
		return Column{}, false
	}
	return t.columns[i], true
}

// RowSize returns the number of bytes of a row.
func (t *TableContext) RowSize() int { return t.rowSize }

// Len returns the number of rows of the row matrix.
func (t *TableContext) Len() int { return t.rows }

// Row is one row of a table. It stays valid while the file is open.
type Row struct {
	t    *TableContext
	data []byte
}

// Row returns row i, in the order of the row matrix. ok is false when i is out
// of range or the row's block cannot be read.
func (t *TableContext) Row(i int) (row Row, ok bool, err error) {
	if i < 0 || i >= t.rows {
		return Row{}, false, nil
	}
	b, at := t.matrix, i
	if t.data != nil {
		if b, err = t.data.Block(i / t.perBlock); err != nil {
			return Row{}, false, err
		}
		at = i % t.perBlock
	}
	if (at+1)*t.rowSize > len(b) {
		t.h.report(DefectTCRowOutOfRange, -1, uint32(i))
		return Row{}, false, nil
	}
	return Row{t, b[at*t.rowSize : (at+1)*t.rowSize : (at+1)*t.rowSize]}, true, nil
}

// ID returns the row's identifier, the first four bytes of the row.
func (r Row) ID() uint32 { return le.Uint32(r.data) }

// Bytes returns the row as stored. The caller must not modify it.
func (r Row) Bytes() []byte { return r.data }

// Cell returns the value of a column of the table in this row. ok is false when
// the row has no such cell.
func (r Row) Cell(c Column) (v Value, ok bool) {
	if r.data == nil || c.Offset < 0 || c.Size < 1 || c.Offset+c.Size > r.t.bitmap || c.Bit < 0 || c.Bit/8 >= len(r.data)-r.t.bitmap {
		return Value{}, false
	}
	if r.data[r.t.bitmap+c.Bit/8]&(0x80>>(c.Bit%8)) == 0 {
		return Value{}, false
	}
	cell := r.data[c.Offset : c.Offset+c.Size]
	n := typeSize(c.Type)
	switch {
	case c.Size == 4 && n != 4 && (n > 4 || n == 0):
		v = reference(r.t.h, HNID(le.Uint32(cell)))
		v.from = uint64(r.ID())<<8 | uint64(c.Bit) + 1
		return v, true
	case c.Size <= 8:
		return inline(r.t.h, cell), true
	}
	return Value{}, false
}

// RowPosition is an entry of a table's row index.
type RowPosition struct {
	ID  uint32
	Row int
}

func (t *TableContext) position(value []byte) int {
	if len(value) == 2 {
		return int(le.Uint16(value))
	}
	return int(le.Uint32(value))
}

// Index lists the row index, in row identifier order. An entry that points
// beyond the rows is left out, with a defect.
func (t *TableContext) Index() iter.Seq2[RowPosition, error] {
	return func(yield func(RowPosition, error) bool) {
		if t.index == nil {
			return
		}
		for r, err := range t.index.Records() {
			if err != nil {
				yield(RowPosition{}, err)
				return
			}
			p := RowPosition{le.Uint32(r.Key), t.position(r.Value)}
			if p.Row < 0 || p.Row >= t.rows {
				t.h.report(DefectTCRowOutOfRange, -1, p.ID)
				continue
			}
			if !yield(p, nil) {
				return
			}
		}
	}
}

// Find returns the position of the row with the identifier.
func (t *TableContext) Find(id uint32) (row int, ok bool, err error) {
	if t.index == nil {
		return 0, false, nil
	}
	value, ok, err := t.index.Find(le.AppendUint32(nil, id))
	if !ok || err != nil {
		return 0, false, err
	}
	if row = t.position(value); row < 0 || row >= t.rows {
		t.h.report(DefectTCRowOutOfRange, -1, id)
		return 0, false, nil
	}
	return row, true, nil
}
