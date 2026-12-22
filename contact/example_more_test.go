package contact_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/contact"
)

func ExampleFile_Cards() {
	f, _ := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann Example\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Bo Example\r\nEND:VCARD\r\n"))
	var names []string
	for _, c := range f.Cards() {
		name, _ := c.Subject()
		names = append(names, name)
	}
	fmt.Println(strings.Join(names, ", "))
	// Output: Ann Example, Bo Example
}
