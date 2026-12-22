package ndb_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/pst/ndb"
)

func ExampleCreateFile() {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	w, err := ndb.CreateFile(filepath.Join(dir, "nodes.pst"), ndb.WithEncryption(ndb.EncryptionCyclic))
	if err != nil {
		log.Fatal(err)
	}
	defer w.Close()
	// A node's data is a block, or a tree of blocks; subnodes hang beside it.
	data, err := w.Blocks().Data(make([]byte, 20000))
	if err != nil {
		log.Fatal(err)
	}
	if err := w.AddNode(ndb.Node{NID: 0x3f, Data: data.Root}); err != nil {
		log.Fatal(err)
	}
	s, err := w.Complete()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(data.Blocks, "data blocks,", s.Blocks, "blocks,", s.FileSize, "bytes")
	// Output:
	// 3 data blocks, 4 blocks, 271360 bytes
}

func ExampleNewBlockBuilder() {
	// A caller that places blocks itself gets each as it is made.
	offset := int64(0x4400)
	b := ndb.NewBlockBuilder(ndb.EncryptionPermute, nil, func(n *ndb.NewBlock) error {
		image := n.AppendImage(nil, offset)
		fmt.Println(n.BID, len(n.Data), len(image))
		offset += int64(len(image))
		return nil
	})
	if _, err := b.Subnodes([]ndb.Subnode{{NID: 0x5f}, {NID: 0x3f}}); err != nil {
		log.Fatal(err)
	}
	// Output:
	// 6 56 128
}
