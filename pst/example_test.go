package pst_test

import (
	"fmt"
	"log"

	"recursiveai.org/go/onemail/pst"
)

// Print the subject of every message of a store.
func Example() {
	store, err := pst.Open("testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	n := 0
	for m, err := range store.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		if n++; n <= 2 {
			fmt.Println(subject)
		}
	}
	fmt.Println(n, "messages")
	// Output:
	// doomed 1
	// doomed 2
	// 36 messages
}

func ExampleStore_Folders() {
	store, err := pst.Open("testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	for _, f := range store.Folders() {
		if f.ContentCount() > 0 {
			fmt.Println(f.Path(), f.ContentCount())
		}
	}
	// Output:
	// [Top of Outlook data file Deleted Items To delete] 20
	// [Top of Outlook data file Big] 8
	// [Top of Outlook data file Recipients] 8
}

// Read the attachments of every message.
func ExampleFolder_Messages() {
	store, err := pst.Open("testdata/outlook-ansi.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	var files int
	var size int64
	for _, f := range store.Folders() {
		for m, err := range f.Messages() {
			if err != nil {
				log.Fatal(err)
			}
			attachments, err := m.Attachments()
			if err != nil {
				log.Fatal(err)
			}
			for _, a := range attachments {
				if a.Content == nil {
					continue
				}
				// Content.Open streams a large attachment.
				n, err := a.Content.Size()
				if err != nil {
					log.Fatal(err)
				}
				files, size = files+1, size+n
			}
		}
	}
	fmt.Println(files, "attachments,", size, "bytes")
	// Output:
	// 8 attachments, 24000 bytes
}
