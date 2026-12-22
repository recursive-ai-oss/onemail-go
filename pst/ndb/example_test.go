package ndb_test

import (
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onemail/pst/ndb"
)

func ExampleOpen() {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	node, ok, err := f.Node(ndb.NIDMessageStore)
	if err != nil || !ok {
		log.Fatal("no store node", err)
	}
	data, err := f.Data(node.Data)
	if err != nil {
		log.Fatal(err)
	}
	first, err := data.Block(0)
	if err != nil {
		log.Fatal(err)
	}
	// The store object is a heap: its third byte is the heap's signature.
	fmt.Printf("%v, %v, heap %#x\n", f.Layout(), f.Header().Encryption, first[2])
	// Output: ansi, permute, heap 0xec
}

func ExampleParsePage() {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	offset := f.Header().Root.NodeBTree.Offset
	f.Close()
	page, ok := readPage("../testdata/outlook-ansi.pst", offset)
	if !ok {
		log.Fatal("no page")
	}
	p, ok, _ := ndb.ParsePage(page, ndb.ANSI, offset)
	fmt.Println(ok, p.Type == ndb.PageNodeBTree, p.Checks.CRC, p.Checks.Signature)
	// Output: true true true true
}

func readPage(name string, offset int64) ([]byte, bool) {
	f, err := os.Open(name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b := make([]byte, ndb.ANSI.PageSize())
	_, err = f.ReadAt(b, offset)
	return b, err == nil
}
