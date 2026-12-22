package maildir_test

import (
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
)

func ExampleFolder_Deliver() {
	// A mailbox on disk is opened with maildir.OpenStore.
	store, err := maildir.NewStore(&maildir.MemFS{},
		maildir.WithSeparator(':'), maildir.WithUniqueNames(func() string { return "1.example" }))
	if err != nil {
		log.Fatal(err)
	}
	inbox, err := store.CreateFolder("")
	if err != nil {
		log.Fatal(err)
	}
	m, err := inbox.Deliver(strings.NewReader("Subject: Hi\n\n"), 0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(m.Path, m.Flags)
	if m, err = store.SetFlags(m, item.FlagSeen, "Work"); err != nil {
		log.Fatal(err)
	}
	fmt.Println(m.Path, m.Flags, m.Keywords)
	// Output:
	// new/1.example recent
	// cur/1.example:2,Sa seen [Work]
}

func ExampleParseName() {
	n := maildir.ParseName("1700000000.M1.host,S=42:2,RS")
	fmt.Println(n.Unique, n.Flags, n.Size)
	// Output: 1700000000.M1.host,S=42 seen|answered 42
}
