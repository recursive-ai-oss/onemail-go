package emlx_test

import (
	"bytes"
	"fmt"
	"log"
	"testing/fstest"

	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
)

func ExampleWrite() {
	var file bytes.Buffer
	if err := emlx.Write(&file, []byte("Subject: Hi\n\n"), emlx.Info{Flags: item.FlagSeen}); err != nil {
		log.Fatal(err)
	}
	// A file on disk is read with emlx.Open.
	m, err := emlx.NewMessage(bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		log.Fatal(err)
	}
	raw, err := m.Raw()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q %s\n", raw, m.Flags)
	// Output: "Subject: Hi\n\n" seen
}

func ExampleNewBundle() {
	// A bundle on disk is opened with emlx.OpenBundle.
	bundle, err := emlx.NewBundle(fstest.MapFS{
		"Messages/2.emlx":         {Data: []byte("2\nb\n")},
		"Messages/1.partial.emlx": {Data: []byte("2\na\n")},
	})
	if err != nil {
		log.Fatal(err)
	}
	for m, err := range bundle.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.Number, m.Partial, m.AttachmentsDir)
	}
	// Output:
	// 1 true Attachments/1
	// 2 false
}

func ExampleParsePlist() {
	v, err := emlx.ParsePlist([]byte(`<plist version="1.0"><dict><key>flags</key><integer>1</integer></dict></plist>`))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(v)
	// Output: map[flags:1]
}
