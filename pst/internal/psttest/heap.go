package psttest

import (
	"cmp"
	"slices"
)

// Heap is a heap of one block being built (MS-PST section 2.3.1).
type Heap struct{ allocations [][]byte }

// Add appends an allocation and returns its address.
func (h *Heap) Add(b []byte) uint32 {
	h.allocations = append(h.allocations, b)
	return uint32(len(h.allocations)) << 5
}

// Bytes returns the heap block for a client with its root allocation.
func (h *Heap) Bytes(client byte, root uint32) []byte {
	out := []byte{0, 0, 0xec, client}
	out = le.AppendUint32(out, root)
	out = append(out, 0, 0, 0, 0)
	offsets := []int{len(out)}
	for _, a := range h.allocations {
		out = append(out, a...)
		offsets = append(offsets, len(out))
	}
	le.PutUint16(out, uint16(len(out)))
	out = le.AppendUint16(out, uint16(len(h.allocations)))
	out = le.AppendUint16(out, 0)
	for _, o := range offsets {
		out = le.AppendUint16(out, uint16(o))
	}
	return out
}

// BTH adds a B-tree of one level and returns the address of its header.
func (h *Heap) BTH(keySize, valueSize int, records []byte) uint32 {
	var root uint32
	if len(records) > 0 {
		root = h.Add(records)
	}
	return h.Add(le.AppendUint32([]byte{0xb5, byte(keySize), byte(valueSize), 0}, root))
}

// Property is a property to be written. Value is the stored bytes; a non-zero
// HNID is written in its place, to name a subnode or nothing at all.
type Property struct {
	ID, Type uint16
	Value    []byte
	HNID     uint32
}

// inline reports a type whose values are kept in the record.
func inline(typ uint16) bool {
	switch typ {
	case 0x0002, 0x0003, 0x0004, 0x000a, 0x000b:
		return true
	}
	return false
}

func (h *Heap) cell(p Property) []byte {
	switch {
	case p.HNID != 0:
		return le.AppendUint32(nil, p.HNID)
	case inline(p.Type):
		b := make([]byte, 4)
		copy(b, p.Value)
		return b
	case len(p.Value) == 0:
		return make([]byte, 4)
	}
	return le.AppendUint32(nil, h.Add(p.Value))
}

// PropertyContext returns the heap of a property context (MS-PST section
// 2.3.3).
func PropertyContext(props ...Property) []byte {
	props = slices.Clone(props)
	slices.SortFunc(props, func(a, b Property) int { return cmp.Compare(a.ID, b.ID) })
	h := &Heap{}
	var records []byte
	for _, p := range props {
		cell := h.cell(p)
		records = append(le.AppendUint16(le.AppendUint16(records, p.ID), p.Type), cell...)
	}
	root := h.BTH(2, 6, records)
	return h.Bytes(0xbc, root)
}

// Row is a row of a table: its identifier and the cells it has.
type Row struct {
	ID    uint32
	Cells []Property
}

// Table returns the heap of a table context (MS-PST section 2.3.4) with a
// 4-byte cell for every identifier any row has.
func Table(rows ...Row) []byte {
	columns := []Property{{ID: 0x67f2, Type: 0x0003}}
	for _, r := range rows {
		for _, c := range r.Cells {
			if !slices.ContainsFunc(columns, func(p Property) bool { return p.ID == c.ID }) {
				columns = append(columns, Property{ID: c.ID, Type: c.Type})
			}
		}
	}
	h := &Heap{}
	cells := 4 * len(columns)
	size := cells + (len(columns)+7)/8
	var matrix []byte
	type position struct{ id, row uint32 }
	var index []position
	for i, r := range rows {
		row := make([]byte, size)
		le.PutUint32(row, r.ID)
		row[cells] |= 0x80
		for _, c := range r.Cells {
			at := slices.IndexFunc(columns, func(p Property) bool { return p.ID == c.ID })
			copy(row[4*at:], h.cell(c))
			row[cells+at/8] |= 0x80 >> (at % 8)
		}
		matrix = append(matrix, row...)
		index = append(index, position{r.ID, uint32(i)})
	}
	slices.SortFunc(index, func(a, b position) int { return cmp.Compare(a.id, b.id) })
	var records []byte
	for _, p := range index {
		records = le.AppendUint32(le.AppendUint32(records, p.id), p.row)
	}
	info := []byte{0x7c, byte(len(columns))}
	for _, end := range []int{cells, cells, cells, size} {
		info = le.AppendUint16(info, uint16(end))
	}
	info = le.AppendUint32(info, h.BTH(4, 4, records))
	var rowsAt uint32
	if len(matrix) > 0 {
		rowsAt = h.Add(matrix)
	}
	info = le.AppendUint32(le.AppendUint32(info, rowsAt), 0)
	for i, c := range columns {
		info = le.AppendUint32(info, uint32(c.ID)<<16|uint32(c.Type))
		info = le.AppendUint16(info, uint16(4*i))
		info = append(info, 4, byte(i))
	}
	return h.Bytes(0x7c, h.Add(info))
}
