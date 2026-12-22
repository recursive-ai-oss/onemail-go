package mbox_test

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"time"

	"recursiveai.org/go/onemail/mbox"
)

const sample = "From alice@example.com Mon Jan  1 00:00:00 2024\n" +
	"Subject: Lunch\nStatus: RO\n\n>From noon?\n\n"

func ExampleNewFile() {
	// A file on disk is opened with mbox.Open.
	f := mbox.NewFile(strings.NewReader(sample), int64(len(sample)))
	for m, err := range f.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		raw, err := m.Raw()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.Envelope.Sender, m.Flags)
		fmt.Printf("%q\n", raw)
	}
	// Output:
	// alice@example.com seen
	// "Subject: Lunch\nStatus: RO\n\nFrom noon?\n"
}

func ExampleWriter_WriteMessage() {
	var out bytes.Buffer
	w := mbox.NewWriter(&out)
	date := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := w.WriteMessage(strings.NewReader("Subject: Hi\n\nFrom me\n"), "bob@example.org", date); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", out.String())
	// Output: "From bob@example.org Mon Jan  1 12:00:00 2024\nSubject: Hi\n\n>From me\n\n"
}

func ExampleDetectVariant() {
	d, err := mbox.DetectVariant(strings.NewReader(sample), int64(len(sample)))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(d.IsMbox, d.Variant, d.Evidence)
	// Output: true mboxrd single-quoted-from
}
