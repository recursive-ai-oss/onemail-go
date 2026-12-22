package maildir_test

import (
	"fmt"

	"recursiveai.org/go/onemail/maildir"
)

func ExampleStore_CreateFolder() {
	s, err := maildir.NewStore(&maildir.MemFS{})
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := s.CreateFolder("Archive"); err != nil {
		fmt.Println(err)
		return
	}
	_, found := s.Folder("Archive")
	fmt.Println(found)
	// Output: true
}
