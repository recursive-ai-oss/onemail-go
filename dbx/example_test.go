package dbx_test

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"strings"

	"recursiveai.org/go/onemail/dbx"
)

// The examples read a small store held in memory. A store on disk is opened
// with dbx.OpenStore and a single file with dbx.Open.

func ExampleNewStore() {
	store, err := dbx.NewStore(sampleStore())
	if err != nil {
		log.Fatal(err)
	}
	for _, folder := range store.Folders() {
		n := 0
		for _, err := range folder.Messages() {
			if err != nil {
				log.Fatal(err)
			}
			n++
		}
		if folder.Path != nil {
			fmt.Printf("%s: %d\n", strings.Join(folder.Path, "/"), n)
		}
	}
	for _, d := range store.Defects() {
		fmt.Println(d.Code)
	}
	// Output:
	// Inbox: 1
	// Inbox/Café: 2
	// Old: 1
	// dbx-unlisted-file
}

func ExampleNewFile() {
	data := messagesFile("Subject: Lunch\r\n\r\nNoon?\r\n")
	file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		log.Fatal(err)
	}
	for m, err := range file.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		raw, err := m.Raw()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.Subject, m.Flags, m.Status)
		fmt.Printf("%q\n", raw)
	}
	// Output:
	// Note seen read
	// "Subject: Lunch\r\n\r\nNoon?\r\n"
}

func ExampleMessage_Open() {
	data := messagesFile("Subject: Lunch\r\n\r\nNoon?\r\n")
	file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		log.Fatal(err)
	}
	for m, err := range file.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		r, err := m.Open()
		if err != nil {
			log.Fatal(err)
		}
		n, err := io.Copy(io.Discard, r)
		r.Close()
		if err != nil {
			log.Fatal(err)
		}
		chain := r.(*dbx.TextReader).Chain()
		fmt.Println(n, "bytes in", chain.Segments, "segment")
	}
	// Output:
	// 25 bytes in 1 segment
}

func ExampleDetect() {
	fmt.Println(dbx.Detect([]byte("\xcf\xad\x12\xfe\xc6\xfd\x74\x6f")))
	// Output: folders
}

func ExampleParseSegment() {
	d := newBuilder("messages")
	at := d.segment("Noon?\r\n", 0)
	segment, ok := dbx.ParseSegment(d.b[at:], int64(at))
	fmt.Printf("%v %q\n", ok, d.b[at:][segment.TextStart:][:segment.TextLength])
	// Output: true "Noon?\r\n"
}

func ExampleParseRecord() {
	d := newBuilder("messages")
	at := d.record(0, 42, 8, "Lunch")
	record, ok := dbx.ParseRecord(d.b[at:], int64(at))
	if !ok {
		log.Fatal("no record")
	}
	number, _ := record.Int(0)
	subject, _ := record.Text(8)
	fmt.Println(number, subject)
	// Output: 42 Lunch
}
