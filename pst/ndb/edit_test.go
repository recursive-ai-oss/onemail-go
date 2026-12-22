package ndb_test

import (
	"bytes"
	"errors"
	"maps"
	"math/rand/v2"
	"testing"

	"recursiveai.org/go/onemail/pst/ndb"
)

type memory struct{ data []byte }

func (m *memory) ReadAt(p []byte, off int64) (int, error) {
	return bytes.NewReader(m.data).ReadAt(p, off)
}

func (m *memory) WriteAt(p []byte, off int64) (int, error) {
	if n := off + int64(len(p)) - int64(len(m.data)); n > 0 {
		m.data = append(m.data, make([]byte, n)...)
	}
	return copy(m.data[off:], p), nil
}

func (m *memory) Truncate(n int64) error {
	if n < int64(len(m.data)) {
		m.data = m.data[:n]
	} else {
		m.data = append(m.data, make([]byte, n-int64(len(m.data)))...)
	}
	return nil
}

func (m *memory) Sync() error { return nil }

// TestEditorTrees grows and shrinks both B-trees over several levels, with
// commits, rollbacks and undone steps, and checks the result against a map.
func TestEditorTrees(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var m memory
	w, err := ndb.NewWriter(&m)
	must(err)
	_, err = w.Complete()
	must(err)
	must(w.Close())

	open := func() *ndb.Editor {
		e, err := ndb.NewEditor(&m, int64(len(m.data)))
		must(err)
		return e
	}
	e := open()
	r := rand.New(rand.NewPCG(3, 4))
	model, committed := map[ndb.NID]string{}, map[ndb.NID]string{}
	for round := range 30 {
		// Mostly growing at first, then mostly shrinking.
		grow := 8
		if round > 15 {
			grow = 2
		}
		for range 300 {
			id := ndb.NID(r.IntN(3000)+1)<<5 | 31
			if r.IntN(10) < grow {
				value := string(bytes.Repeat([]byte{byte(r.Uint32())}, 1+r.IntN(200)))
				bid, err := e.Blocks().Block([]byte(value))
				must(err)
				must(e.SetNode(ndb.Node{NID: id, Data: bid}))
				model[id] = value
			} else {
				_, err := e.RemoveNode(id)
				must(err)
				delete(model, id)
			}
		}
		mark := e.Mark()
		for i := range 100 {
			_, err := e.RemoveNode(ndb.NID(i*7+1)<<5 | 31)
			must(err)
		}
		must(e.RevertTo(mark))
		if r.IntN(5) == 0 {
			must(e.Rollback())
			model = maps.Clone(committed)
		} else {
			must(e.Commit())
			committed = maps.Clone(model)
		}
		if round%7 == 3 {
			must(e.Close())
			// Opening checks the trees, the maps and the reference counts.
			e = open()
		}
		n := 0
		for node, err := range e.File().Nodes(0) {
			must(err)
			data, err := e.File().Data(node.Data)
			must(err)
			b, err := data.Block(0)
			must(err)
			if string(b) != model[node.NID] {
				t.Fatalf("round %d: node %#x", round, node.NID)
			}
			n++
		}
		if n != len(model) {
			t.Fatalf("round %d: %d nodes, want %d", round, n, len(model))
		}
		if d := e.File().Defects(); len(d) > 0 {
			t.Fatalf("round %d: %v", round, d)
		}
	}
	for id := range model {
		_, err := e.RemoveNode(id)
		must(err)
	}
	must(e.Commit())
	must(e.Close())
	e = open()
	for range e.File().Blocks(0) {
		t.Fatal("a block is left")
	}
	if _, err := ndb.NewEditor(&memory{[]byte("not a store")}, 11); !errors.Is(err, ndb.ErrRefused) {
		t.Fatal(err)
	}
}
