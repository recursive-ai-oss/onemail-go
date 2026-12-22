package ndb_test

import (
	"fmt"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/pst/ndb"
)

func ExampleOpenEditor() {
	dir, _ := os.MkdirTemp("", "ndb")
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "a.pst")
	w, err := ndb.CreateFile(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	w.Complete()
	w.Close()

	e, err := ndb.OpenEditor(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer e.Close()
	block, err := e.Blocks().Block([]byte("hello"))
	if err != nil {
		fmt.Println(err)
		return
	}
	nid, _ := e.AllocateNID(ndb.NIDTypeLTP)
	if err := e.SetNode(ndb.Node{NID: nid, Data: block}); err != nil {
		fmt.Println(err)
		return
	}
	_, before, _ := e.CommittedNode(nid)
	if err := e.Commit(); err != nil {
		fmt.Println(err)
		return
	}
	_, after, _ := e.CommittedNode(nid)
	fmt.Println(before, after)
	// Output: false true
}
