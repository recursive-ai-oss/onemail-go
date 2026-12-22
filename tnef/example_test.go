package tnef_test

import (
	"bytes"
	"fmt"
	"io"
	"log"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/tnef"
)

// sample is a winmail.dat with a subject and one attachment.
func sample() []byte {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Quarterly figures"))
	m.AddAttachment(mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
		mapi.String(mapi.PidTagAttachLongFilename, "figures.csv"),
		mapi.Binary(mapi.PidTagAttachDataBinary, []byte("1,2,3\n")),
	))
	var b bytes.Buffer
	if _, err := tnef.Write(&b, m); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

func ExampleParse() {
	f, err := tnef.Parse(sample())
	if err != nil {
		log.Fatal(err)
	}
	m := f.Message()
	subject, _ := m.Subject()
	fmt.Println(subject)
	attachments, err := m.Attachments()
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range attachments {
		size, err := a.Content.Size()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(a.FileName, size)
	}
	fmt.Println(len(f.Defects()))
	// Output:
	// Quarterly figures
	// figures.csv 6
	// 0
}

func ExampleWrite() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Hello"),
		mapi.NewProperty(mapi.PidTagSubject+0x6000, mapi.TypeServerID, []byte{1}))
	var b bytes.Buffer
	losses, err := tnef.Write(&b, m)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(tnef.Detect(b.Bytes()))
	for _, l := range losses {
		fmt.Printf("%s: %s\n", l.Name, l.Reason)
	}
	// Output:
	// true
	// 0x6037: TNEF cannot carry the type server-id
}

func ExampleParseDocument() {
	d, err := tnef.ParseDocument(sample())
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range d.Attributes()[:3] {
		fmt.Println(a.Level, a.ID, a.Length, a.ChecksumValid)
	}
	// Output:
	// 1 0x00089006 4 true
	// 1 0x00069007 8 true
	// 1 0x00018004 18 true
}

func ExampleWriter() {
	var b bytes.Buffer
	w, err := tnef.NewWriter(&b, 1)
	if err != nil {
		log.Fatal(err)
	}
	if err := w.Write(tnef.NewAttribute(tnef.LevelMessage, tnef.AttSubject, []byte("Hi\x00"))); err != nil {
		log.Fatal(err)
	}
	// A large attribute can be streamed.
	data := item.Bytes([]byte("attached bytes"))
	size, _ := data.Size()
	a, err := w.Create(tnef.LevelAttachment, tnef.AttAttachData, size)
	if err != nil {
		log.Fatal(err)
	}
	r, _ := data.Open()
	if _, err := io.Copy(a, r); err != nil {
		log.Fatal(err)
	}
	if err := a.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(b.Len())
	// Output: 45
}
