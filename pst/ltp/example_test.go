package ltp_test

import (
	"fmt"
	"log"
	"unicode/utf16"

	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

func ExampleHeap_PropertyContext() {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	h, err := ltp.OpenNode(f, ndb.NIDRootFolder)
	if err != nil {
		log.Fatal(err)
	}
	pc, err := h.PropertyContext()
	if err != nil || pc == nil {
		log.Fatal(err, h.Defects())
	}
	// 0x3602 is the number of items in a folder.
	p, ok, err := pc.Property(0x3602)
	if err != nil || !ok {
		log.Fatal("no count", err)
	}
	b, err := p.Value.Bytes()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("0x%04X type 0x%04X: % x\n", p.ID, uint16(p.Type), b)
	// Output: 0x3602 type 0x0003: 00 00 00 00
}

func ExampleHeap_TableContext() {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	// The hierarchy table of the root folder lists the folders in it.
	h, err := ltp.OpenNode(f, ndb.NIDRootFolder&^0x1f|ndb.NID(ndb.NIDTypeHierarchyTable))
	if err != nil {
		log.Fatal(err)
	}
	tc, err := h.TableContext()
	if err != nil || tc == nil {
		log.Fatal(err, h.Defects())
	}
	name, ok := tc.Column(0x3001)
	if !ok {
		log.Fatal("no name column")
	}
	for i := range tc.Len() {
		row, ok, err := tc.Row(i)
		if err != nil {
			log.Fatal(err)
		}
		if !ok {
			continue
		}
		if v, ok := row.Cell(name); ok {
			b, err := v.Bytes()
			if err != nil {
				log.Fatal(err)
			}
			// An ANSI file holds its names in the store's code page.
			if name.Type == 0x001f {
				u := make([]uint16, len(b)/2)
				for i := range u {
					u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
				}
				fmt.Println(string(utf16.Decode(u)))
			} else {
				fmt.Println(string(b))
			}
		}
	}
	// Output:
	// Top of Outlook data file
	// Search Root
	// SPAM Search Folder 2
}
