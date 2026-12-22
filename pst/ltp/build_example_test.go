package ltp_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// discard takes blocks that a real caller would write to a file.
func discard() *ndb.BlockBuilder {
	return ndb.NewBlockBuilder(ndb.EncryptionPermute, nil, func(*ndb.NewBlock) error { return nil })
}

func ExampleNewPropertyBuilder() {
	p := ltp.NewPropertyBuilder(discard(), nil)
	if err := p.Set(0x3001, mapi.TypeUnicode, item.Bytes([]byte{'h', 0, 'i', 0})); err != nil {
		log.Fatal(err)
	}
	// A long value goes to a subnode.
	if err := p.Set(0x1013, mapi.TypeBinary, item.Bytes(make([]byte, 10000))); err != nil {
		log.Fatal(err)
	}
	node, err := p.Finish()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(node.HeapBlocks, len(node.Subnodes))
	// Output:
	// 1 1
}

func ExampleNewTableBuilder() {
	t, err := ltp.NewTableBuilder(discard(), []mapi.Tag{mapi.MakeTag(0x3001, mapi.TypeUnicode)}, ltp.TableOptions{Ascending: true})
	if err != nil {
		log.Fatal(err)
	}
	for id := range uint32(1000) {
		// Columns are in the order of their tags, so the name comes first.
		if err := t.AddRow(id+1, []ltp.Cell{{Column: 0, Value: item.Bytes([]byte{'a', 0})}}); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println(t.Len(), t.RowSize(), t.RowsPerBlock())
	if _, err := t.Finish(); err != nil {
		log.Fatal(err)
	}
	// Output:
	// 1000 13 628
}

func ExampleHeapBuilder_BTH() {
	h := ltp.NewHeapBuilder(discard(), ltp.ClientBTH)
	id, err := h.BTH(2, 4, []ltp.Record{{Key: []byte{2, 0}, Value: []byte("two!")}, {Key: []byte{1, 0}, Value: []byte("one!")}})
	if err != nil {
		log.Fatal(err)
	}
	h.SetRoot(id)
	info, err := h.Finish()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info.Blocks)
	// Output:
	// 1
}
