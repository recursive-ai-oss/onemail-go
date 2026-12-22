package contact_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/contact"
)

func ExampleParse() {
	file, _ := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann Lee\r\nN:Lee;Ann;;;\r\nEMAIL;TYPE=work;PREF=1:ann@example.com\r\nBDAY:--0412\r\nEND:VCARD\r\n"))
	card := file.Cards()[0]
	email := card.Emails()[0]
	fmt.Println(card.FormattedName(), card.Names()[0].Family, email.Value, email.Types, email.Pref)
	fmt.Println(card.Birthdays()[0].Month, card.Birthdays()[0].Day)
	// Output:
	// Ann Lee [Lee] ann@example.com [work] 1
	// 4 12
}

func ExampleFile_Add() {
	file := contact.New()
	card, _ := file.Add(contact.Version40)
	_, _ = card.Set("FN", "Ann")
	fmt.Print(strings.ReplaceAll(string(file.Document().Encode()), "\r", ""))
	// Output:
	// BEGIN:VCARD
	// VERSION:4.0
	// FN:Ann
	// END:VCARD
}
