package ltp_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// A property context is written again with one value changed, then the node
// is given what was written.
func ExampleEditProperties() {
	dir, _ := os.MkdirTemp("", "ltp")
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "a.pst")
	const nid = ndb.NID(0x21)
	check := func(err error) {
		if err != nil {
			fmt.Println(err)
		}
	}

	w, err := ndb.CreateFile(name)
	check(err)
	pc := ltp.NewPropertyBuilder(w.Blocks(), nil)
	check(pc.Set(0x6600, mapi.TypeBinary, item.Bytes([]byte("old"))))
	n, err := pc.Finish()
	check(err)
	check(w.AddNode(ndb.Node{NID: nid, Data: n.Data}))
	_, err = w.Complete()
	check(err)
	check(w.Close())

	e, err := ndb.OpenEditor(name)
	check(err)
	defer e.Close()
	node, _, err := e.Node(nid)
	check(err)
	heap, err := ltp.OpenHeap(e.File(), node.Data, node.Sub)
	check(err)
	pe, err := ltp.EditProperties(heap, e.Blocks())
	check(err)
	check(pe.Set(0x6600, mapi.TypeBinary, item.Bytes([]byte("new"))))
	out, err := pe.Finish(nil)
	check(err)
	// The subnodes kept are named by one more tree now.
	for _, s := range out.Kept {
		check(e.AddRef(s.Data))
		check(e.AddRef(s.Sub))
	}
	node.Data = out.Data
	node.Sub, err = e.Blocks().Subnodes(append(out.Kept, out.Subnodes...))
	check(err)
	check(e.SetNode(node))
	check(e.Commit())

	heap, err = ltp.OpenNode(e.File(), nid)
	check(err)
	read, err := heap.PropertyContext()
	check(err)
	p, _, err := read.Property(0x6600)
	check(err)
	value, err := p.Value.Bytes()
	check(err)
	fmt.Printf("%s\n", value)
	// Output: new
}
