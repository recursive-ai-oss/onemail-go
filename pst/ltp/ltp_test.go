package ltp_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/internal/psttest"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

var le = binary.LittleEndian

// heap makes one heap block holding the allocations, the first of which has
// HID 0x20.
func heap(client byte, root ltp.HID, allocations ...[]byte) []byte {
	out := []byte{0, 0, 0xec, client}
	out = le.AppendUint32(out, uint32(root))
	out = append(out, 0, 0, 0, 0)
	offsets := []int{len(out)}
	for _, a := range allocations {
		out = append(out, a...)
		offsets = append(offsets, len(out))
	}
	le.PutUint16(out, uint16(len(out)))
	out = le.AppendUint16(out, uint16(len(allocations)))
	out = le.AppendUint16(out, 0)
	for _, o := range offsets {
		out = le.AppendUint16(out, uint16(o))
	}
	return out
}

// context is a property context of a 32-bit integer, a binary in the heap and
// a binary that names a missing allocation.
func context() []byte {
	record := func(id, typ uint16, v uint32) []byte {
		return le.AppendUint32(le.AppendUint16(le.AppendUint16(nil, id), typ), v)
	}
	records := slices.Concat(record(0x3001, 0x0102, 0x60), record(0x3602, 0x0003, 7), record(0x3701, 0x0102, 0xfe0))
	return heap(ltp.ClientPropertyContext, 0x20, []byte{0xb5, 2, 6, 0, 0x40, 0, 0, 0}, records, []byte("value"))
}

func open(t testing.TB, data []byte, opts ...ltp.Option) *ltp.Heap {
	t.Helper()
	b := &psttest.Builder{Layout: ndb.Unicode}
	var id ndb.BID
	if len(data) > 0 {
		id = b.Block(data)
	}
	sub := b.Subnodes(ndb.Subnode{NID: 0x3f, Data: b.Block(data)})
	b.Node(ndb.Node{NID: 0x21, Data: id, Sub: sub})
	image := b.Build()
	f, err := ndb.NewFile(bytes.NewReader(image), int64(len(image)))
	if err != nil {
		t.Fatal(err)
	}
	h, err := ltp.OpenNode(f, 0x21, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func codes(h *ltp.Heap) []item.Code {
	var out []item.Code
	for _, d := range h.Defects() {
		out = append(out, d.Code)
	}
	return out
}

func TestPropertyContext(t *testing.T) {
	h := open(t, context())
	pc, err := h.PropertyContext()
	if pc == nil || err != nil {
		t.Fatal(err, h.Defects())
	}
	var got []string
	for p, err := range pc.Properties() {
		if err != nil {
			t.Fatal(err)
		}
		b, err := p.Value.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p.Value.Storage().String()+":"+string(b))
	}
	want := []string{"heap:value", "inline:\x07\x00\x00\x00", "heap:"}
	if !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if _, ok, _ := pc.Property(0x3002); ok {
		t.Error("found a property that is not there")
	}
	if got := codes(h); !slices.Equal(got, []item.Code{ltp.DefectHIDInvalid}) {
		t.Error(got)
	}
}

func TestLimits(t *testing.T) {
	h := open(t, context(), ltp.WithLimits(ltp.Limits{MaxValueBytes: 4}))
	pc, _ := h.PropertyContext()
	p, ok, err := pc.Property(0x3001)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := p.Value.Bytes(); !errors.Is(err, item.ErrLimit) {
		t.Error("a value over the limit was read whole:", err)
	}
	// A tree that claims 200 index levels.
	deep := context()
	deep[12+3] = 200
	h = open(t, deep)
	if pc, _ := h.PropertyContext(); pc != nil || !slices.Equal(codes(h), []item.Code{ltp.DefectBTHTooDeep}) {
		t.Error(codes(h))
	}
}

func TestOutlookTables(t *testing.T) {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var contexts, tables, rows int
	for n, err := range f.Nodes(0) {
		if err != nil {
			t.Fatal(err)
		}
		h, err := ltp.OpenHeap(f, n.Data, n.Sub)
		if err != nil {
			t.Fatal(err)
		}
		if !h.OK() {
			continue
		}
		switch h.Client() {
		case ltp.ClientPropertyContext:
			contexts++
			pc, err := h.PropertyContext()
			if pc == nil || err != nil {
				t.Fatal(n.NID, err, h.Defects())
			}
			for p, err := range pc.Properties() {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.Value.Bytes(); err != nil {
					t.Fatal(err)
				}
			}
		case ltp.ClientTableContext:
			tables++
			tc, err := h.TableContext()
			if tc == nil || err != nil {
				t.Fatal(n.NID, err, h.Defects())
			}
			for p, err := range tc.Index() {
				if err != nil {
					t.Fatal(err)
				}
				row, ok, err := tc.Row(p.Row)
				if !ok || err != nil || row.ID() != p.ID {
					t.Errorf("node %#x: the index and row %d disagree", n.NID, p.Row)
				}
				if at, ok, _ := tc.Find(p.ID); !ok || at != p.Row {
					t.Errorf("node %#x: row %#x is not found", n.NID, p.ID)
				}
				for _, c := range tc.Columns() {
					if v, ok := row.Cell(c); ok {
						if _, err := v.Bytes(); err != nil {
							t.Fatal(err)
						}
					}
				}
				rows++
			}
		}
		if d := h.Defects(); d != nil {
			t.Errorf("node %#x: %v", n.NID, d)
		}
	}
	if contexts < 36 || tables < 10 || rows < 36 {
		t.Errorf("%d property contexts, %d tables, %d rows", contexts, tables, rows)
	}
}

func FuzzHeap(f *testing.F) {
	f.Add(context())
	index := []byte{0xb5, 4, 4, 0, 0x60, 0, 0, 0}
	info := []byte{0x7c, 1, 8, 0, 8, 0, 8, 0, 9, 0, 0x20, 0, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 3, 0, 1, 0x30, 4, 0, 4, 0}
	f.Add(heap(ltp.ClientTableContext, 0x40, index, info, []byte{1, 0, 0, 0, 0, 0, 0, 0}, []byte{1, 0, 0, 0, 7, 0, 0, 0, 0x80}))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		h := open(t, data)
		if pc, _ := h.PropertyContext(); pc != nil {
			n := 0
			for p := range pc.Properties() {
				p.Value.Bytes()
				pc.Property(p.ID)
				if n++; n > 100 {
					break
				}
			}
		}
		if tc, _ := h.TableContext(); tc != nil {
			for i := range min(tc.Len(), 100) {
				row, ok, _ := tc.Row(i)
				if !ok {
					continue
				}
				tc.Find(row.ID())
				for _, c := range tc.Columns() {
					if v, ok := row.Cell(c); ok {
						v.Bytes()
					}
				}
			}
			n := 0
			for range tc.Index() {
				if n++; n > 100 {
					break
				}
			}
		}
		if b, _ := h.BTH(h.Root()); b != nil {
			n := 0
			for r := range b.Records() {
				b.Find(r.Key)
				if n++; n > 100 {
					break
				}
			}
		}
	})
}
