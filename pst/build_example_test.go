package pst_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
)

func ExampleCreate() {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "export.pst")

	b, err := pst.Create(name, pst.WithDisplayName("Export"))
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()
	inbox, err := b.IPMSubtree().CreateFolder("Inbox", "")
	if err != nil {
		log.Fatal(err)
	}
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.ID(0x0037), "Minutes"), mapi.String(mapi.ID(0x1000), "Attached."))
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3003), "ada@example.com")))
	m.AddAttachment(mapi.NewAttachment(mapi.String(mapi.ID(0x3704), "minutes.txt"),
		mapi.Binary(mapi.ID(0x3701), []byte("agenda"))))
	if _, err := inbox.AddMessage(m); err != nil {
		log.Fatal(err)
	}
	// The store is a store only once Complete has written its header.
	if _, err := b.Complete(); err != nil {
		log.Fatal(err)
	}
	if err := b.Close(); err != nil {
		log.Fatal(err)
	}

	store, err := pst.Open(name)
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	for m, err := range store.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Println(store.DisplayName(), m.Folder.Path(), subject)
	}
	// Output:
	// Export [Top of Personal Folders Inbox] Minutes
}
