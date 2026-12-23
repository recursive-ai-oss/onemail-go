package ltp_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

type memory struct{ b []byte }

func (m *memory) WriteAt(p []byte, off int64) (int, error) {
	if n := off + int64(len(p)) - int64(len(m.b)); n > 0 {
		m.b = append(m.b, make([]byte, n)...)
	}
	return copy(m.b[off:], p), nil
}
func (m *memory) Truncate(n int64) error {
	m.b = append(m.b, make([]byte, max(0, n-int64(len(m.b))))...)[:n]
	return nil
}
func (m *memory) Sync() error { return nil }

// written builds one node with f and opens the file.
func written(t *testing.T, f func(b *ndb.BlockBuilder) (ndb.BID, []ndb.Subnode)) (*ndb.File, ndb.Node) {
	t.Helper()
	var out memory
	w, err := ndb.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	data, subs := f(w.Blocks())
	sub, err := w.Blocks().Subnodes(subs)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AddNode(ndb.Node{NID: 0x21, Data: data, Sub: sub}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Complete(); err != nil {
		t.Fatal(err)
	}
	file, err := ndb.NewFile(bytes.NewReader(out.b), int64(len(out.b)))
	if err != nil {
		t.Fatal(err)
	}
	n, ok, err := file.Node(0x21)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	return file, n
}

// A heap long enough to need the second block of fill levels states the right
// level for every block (MS-PST section 2.3.1.2).
func TestHeapFillLevels(t *testing.T) {
	var ids []ltp.HID
	file, n := written(t, func(b *ndb.BlockBuilder) (ndb.BID, []ndb.Subnode) {
		h := ltp.NewHeapBuilder(b, 0xbc)
		for i := range 300 {
			id, err := h.Alloc(bytes.Repeat([]byte{byte(i)}, 3000+i%7*80))
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		h.SetRoot(ids[0])
		info, err := h.Finish()
		if err != nil {
			t.Fatal(err)
		}
		return info.Root, nil
	})
	heap, err := ltp.OpenHeap(file, n.Data, n.Sub)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		b, ok, err := heap.Alloc(id)
		if !ok || err != nil || len(b) != 3000+i%7*80 || b[0] != byte(i) {
			t.Fatalf("allocation %d: %v %v %d", i, ok, err, len(b))
		}
	}
	data, err := file.Data(n.Data)
	if err != nil || data.Blocks() < 137 {
		t.Fatal(data.Blocks(), err)
	}
	level := func(free int) byte {
		for l, least := range []int{3584, 2560, 2048, 1792, 1536, 1280, 1024, 768, 512, 256, 128, 64, 32, 16, 8} {
			if free >= least {
				return byte(l)
			}
		}
		return 15
	}
	var header []byte
	first := 0
	for i := range data.Blocks() {
		b, _ := data.Block(i)
		switch {
		case i == 0:
			header, first = b[8:12], 0
		case (i-8)%128 == 0:
			header, first = b[2:66], i
		}
		at := int(binary.LittleEndian.Uint16(b))
		end := at + 4 + 2*(int(binary.LittleEndian.Uint16(b[at:]))+1)
		if got, want := header[(i-first)/2]>>(4*((i-first)%2))&15, level(8176-end); got != want {
			t.Fatalf("block %d: level %d, want %d", i, got, want)
		}
		if i < data.Blocks()-1 && len(b) != 8176 {
			t.Fatalf("block %d is %d bytes", i, len(b))
		}
	}
}

// Rows added in any order are found by their identifiers, through a row index
// of several levels.
func TestTableUnordered(t *testing.T) {
	const rows = 3000
	file, n := written(t, func(b *ndb.BlockBuilder) (ndb.BID, []ndb.Subnode) {
		table, err := ltp.NewTableBuilder(b, []mapi.Tag{mapi.MakeTag(0x3001, mapi.TypeUnicode), mapi.MakeTag(0x3007, mapi.TypeTime)}, ltp.TableOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i := range rows {
			id := uint32(i*7919%rows + 1)
			name := binary.LittleEndian.AppendUint32(nil, id)
			at := binary.LittleEndian.AppendUint64(nil, uint64(id))
			if err := table.AddRow(id, []ltp.Cell{{Column: 0, Value: item.Bytes(name)}, {Column: 1, Value: item.Bytes(at)}}); err != nil {
				t.Fatal(err)
			}
		}
		node, err := table.Finish()
		if err != nil {
			t.Fatal(err)
		}
		return node.Data, node.Subnodes
	})
	heap, err := ltp.OpenHeap(file, n.Data, n.Sub)
	if err != nil {
		t.Fatal(err)
	}
	table, err := heap.TableContext()
	if err != nil || table.Len() != rows {
		t.Fatal(err, table.Len())
	}
	for id := uint32(1); id <= rows; id++ {
		i, ok, err := table.Find(id)
		if !ok || err != nil {
			t.Fatal(id, ok, err)
		}
		row, _, _ := table.Row(i)
		c, _ := table.Column(0x3001)
		v, ok := row.Cell(c)
		name, _ := v.Bytes()
		if !ok || row.ID() != id || binary.LittleEndian.Uint32(name) != id {
			t.Fatalf("row %d: %d %x", id, row.ID(), name)
		}
	}
	if d := append(heap.Defects(), file.Defects()...); len(d) > 0 {
		t.Fatal(d)
	}
}

// Set takes its own copy of a value, so the caller may use the buffer again
// before Finish.
func TestPropertyValueCopied(t *testing.T) {
	buf := make([]byte, 1000)
	file, n := written(t, func(b *ndb.BlockBuilder) (ndb.BID, []ndb.Subnode) {
		p := ltp.NewPropertyBuilder(b, nil)
		// Past the number searched one by one, and more than one holding buffer.
		for i := range 100 {
			for j := range buf {
				buf[j] = byte(i)
			}
			if err := p.Set(uint16(0x6000+i), mapi.TypeBinary, item.Bytes(buf)); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.Set(0x6000, mapi.TypeBinary, nil); err == nil {
			t.Fatal("a property was set twice")
		}
		node, err := p.Finish()
		if err != nil {
			t.Fatal(err)
		}
		return node.Data, node.Subnodes
	})
	heap, err := ltp.OpenHeap(file, n.Data, n.Sub)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := heap.PropertyContext()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		prop, ok, err := pc.Property(uint16(0x6000 + i))
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		r, err := prop.Value.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{byte(i)}, len(buf))) {
			t.Fatalf("property %d: %v, %d bytes", i, err, len(got))
		}
	}
}
