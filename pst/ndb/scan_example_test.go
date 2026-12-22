package ndb_test

import (
	"bytes"
	"fmt"
	"log"
	"os"

	"recursiveai.org/go/onemail/pst/ndb"
)

// Find the pages and blocks of a store without its header or B-trees.
func ExampleScan() {
	data, err := os.ReadFile("../testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	clear(data[:512])
	found := map[ndb.FoundKind]bool{}
	for x, err := range ndb.Scan(bytes.NewReader(data), int64(len(data)), ndb.ANSI) {
		if err != nil {
			log.Fatal(err)
		}
		found[x.Kind] = true
	}
	fmt.Println(found[ndb.FoundPage], found[ndb.FoundBlock])
	// Output:
	// true true
}
