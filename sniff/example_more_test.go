package sniff_test

import (
	"fmt"

	"recursiveai.org/go/onemail/sniff"
)

func ExampleByName() {
	fmt.Println(sniff.ByName("invite.ics"), sniff.ByName("archive.olm"))
	// Output: ics olm
}
