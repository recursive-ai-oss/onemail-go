package eml_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

const sample = "From: Ann <ann@example.com>\r\nTo: bob@example.org\r\nSubject: Lunch\r\n\r\nSee you at noon.\r\n"

// Open a message and print its subject and text.
func ExampleParse() {
	msg, err := eml.Parse([]byte(sample))
	if err != nil {
		log.Fatal(err)
	}
	subject, _ := msg.Subject()
	fmt.Println(subject)

	body, err := msg.TextBody()
	if err != nil || body == nil {
		return
	}
	text, err := body.Text()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(text)
}

// Save every attachment of a message file without loading the file into memory.
func ExampleParseReaderAt() {
	f, err := os.Open("mail.eml")
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		log.Fatal(err)
	}
	msg, err := eml.ParseReaderAt(f, info.Size())
	if err != nil {
		log.Fatal(err)
	}

	n := 0
	for part := range msg.Root.All() {
		disposition, _ := part.Disposition()
		if part.Kind() != eml.KindLeaf || disposition != "attachment" {
			continue
		}
		// The sender chose part.FileName(), so it is not used as a path.
		n++
		out, err := os.Create(filepath.Join("out", fmt.Sprintf("attachment-%d", n)))
		if err != nil {
			log.Fatal(err)
		}
		_, err = part.Decode(out)
		if err := errors.Join(err, out.Close()); err != nil {
			log.Fatal(err)
		}
	}
}

// Change one header field; every other byte is written back as it was.
func ExampleHeader_Set() {
	msg, err := eml.Parse([]byte(sample))
	if err != nil {
		log.Fatal(err)
	}
	if err := msg.Root.Header.Set("Subject", "Lunch moved"); err != nil {
		log.Fatal(err)
	}
	if _, err := msg.WriteTo(os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// Build a message with text, HTML and an attachment.
func ExampleDraft() {
	draft := eml.Draft{
		From:    []eml.Address{{Name: "Ann", Addr: "ann@example.com"}},
		To:      []eml.Address{{Addr: "bob@example.org"}},
		Subject: "Menu",
		Text:    "The menu is attached.",
		HTML:    "<p>The menu is attached.</p>",
		Attachments: []eml.Attachment{
			{Name: "menu.pdf", ContentType: "application/pdf", Content: item.File("menu.pdf")},
		},
	}
	msg, err := draft.Message()
	if err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := msg.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
}

// Stream a message of any size, decoding each part as it goes by.
func ExampleReader() {
	f, err := os.Open("huge.eml")
	if err != nil {
		return
	}
	defer f.Close()

	r := eml.NewReader(f)
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		if ev.Kind == eml.EventEntityStart && ev.Entity == eml.KindLeaf {
			n, err := io.Copy(io.Discard, r.Content())
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println(r.Header().Get("Content-Type"), n)
		}
	}
}

// Read a message from a connection and store it unchanged while looking at its
// subject.
func ExampleWriter_WriteEvent() {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		io.WriteString(server, sample)
	}()
	defer client.Close()

	var stored bytes.Buffer
	r, w := eml.NewReader(client), eml.NewWriter(&stored)
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatal(err)
		}
		if ev.Kind == eml.EventEntityStart && ev.Depth == 0 {
			fmt.Println(r.Header().Get("Subject"))
		}
		if err := w.WriteEvent(ev); err != nil {
			log.Fatal(err)
		}
	}
}
