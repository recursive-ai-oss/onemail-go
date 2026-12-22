package msg_test

import (
	"bytes"
	"fmt"
	"log"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

func Example() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Minutes"))
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.PidTagDisplayName, "Alice")))

	var file bytes.Buffer
	if _, err := msg.Write(&file, m); err != nil {
		log.Fatal(err)
	}

	f, err := msg.Parse(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	subject, _ := f.Message().Subject()
	fmt.Println(f.Message().Class(), subject)
	for _, to := range f.Message().To() {
		fmt.Println(to.Name)
	}
	// Output:
	// IPM.Note Minutes
	// Alice
}

func ExampleCheck() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Ж"))

	findings, err := msg.Check(m, msg.WithStrings(msg.StringsANSI), msg.WithCodePage(1252))
	for _, f := range findings {
		if f.Code == msg.CodeStringNotRepresentable {
			fmt.Println(f.Reason)
		}
	}
	fmt.Println(err)
	// Output:
	// string-not-representable (0x0037)
	// <nil>
}

func ExampleStreams() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Hi"))

	streams, err := msg.Streams(m)
	if err != nil {
		log.Fatal(err)
	}
	for _, s := range streams {
		size, _ := s.Content.Size()
		fmt.Println(s.Name, size)
	}
	// Output:
	// __substg1.0_0037001F 4
	// __properties_version1.0 48
}

// A damaged file is refused unless recovery is asked for.
func ExampleWithRecovery() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Minutes"))
	var file bytes.Buffer
	if _, err := msg.Write(&file, m); err != nil {
		log.Fatal(err)
	}
	// The end of the file is lost.
	cut := file.Bytes()[:file.Len()-100]

	_, err := msg.Parse(cut)
	fmt.Println(err != nil)
	f, err := msg.Parse(cut, msg.WithRecovery())
	if err != nil {
		log.Fatal(err)
	}
	subject, _ := f.Message().Subject()
	fmt.Println(subject, f.Message().Provenance().Recovery.Status)
	// Output:
	// true
	// Minutes partial
}
