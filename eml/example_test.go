package eml_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"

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
	// Output:
	// Lunch
	// See you at noon.
}

// Read a message where it lies, such as in an open file: bodies stay there
// until they are asked for.
func ExampleParseReaderAt() {
	const mail = "Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\n\r\nSee the file.\r\n" +
		"--b\r\nContent-Disposition: attachment; filename=menu.txt\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nU291cA0K\r\n--b--\r\n"
	file := strings.NewReader(mail) // an *os.File reads the same way
	msg, err := eml.ParseReaderAt(file, file.Size())
	if err != nil {
		log.Fatal(err)
	}

	for part := range msg.Root.All() {
		disposition, _ := part.Disposition()
		if part.Kind() != eml.KindLeaf || disposition != "attachment" {
			continue
		}
		// The sender chose part.FileName(), so do not use it as a path.
		var content strings.Builder
		if _, err := part.Decode(&content); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s: %q\n", part.FileName(), content.String())
	}
	// Output:
	// menu.txt: "Soup\r\n"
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
	var out strings.Builder
	if _, err := msg.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", out.String())
	// Output:
	// "From: Ann <ann@example.com>\r\nTo: bob@example.org\r\nSubject: Lunch moved\r\n\r\nSee you at noon.\r\n"
}

// Build a message with text and an attachment. The date, identifier and
// boundary are given here so that the output is the same every time.
func ExampleDraft() {
	draft := eml.Draft{
		From:      []eml.Address{{Name: "Ann", Addr: "ann@example.com"}},
		To:        []eml.Address{{Addr: "bob@example.org"}},
		Subject:   "Menu",
		Text:      "The menu is attached.",
		Date:      time.Date(2024, 3, 4, 9, 0, 0, 0, time.UTC),
		MessageID: "menu@example.com",
		Boundary:  func() string { return "part" },
		Attachments: []eml.Attachment{
			{FileName: "menu.txt", ContentType: "text/plain", Content: item.Bytes([]byte("Soup\r\n"))},
		},
	}
	msg, err := draft.Message()
	if err != nil {
		log.Fatal(err)
	}
	var out strings.Builder
	if _, err := msg.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
	fmt.Print(strings.ReplaceAll(out.String(), "\r\n", "\n"))
	// Output:
	// Date: Mon, 4 Mar 2024 09:00:00 +0000
	// From: Ann <ann@example.com>
	// To: bob@example.org
	// Message-ID: <menu@example.com>
	// Subject: Menu
	// MIME-Version: 1.0
	// Content-Type: multipart/mixed; boundary=part
	//
	// --part
	// Content-Type: text/plain; charset=us-ascii
	//
	// The menu is attached.
	// --part
	// Content-Type: text/plain
	// Content-Disposition: attachment; filename=menu.txt
	//
	// Soup
	//
	// --part--
}

// Write a message of any size as it is produced.
func ExampleWriter_BeginEntity() {
	var out strings.Builder
	w := eml.NewWriter(&out, eml.WithBoundaries(func() string { return "b" }))
	var mixed, text eml.Header
	if err := errors.Join(mixed.Set("Content-Type", "multipart/mixed"),
		text.Set("Content-Transfer-Encoding", "quoted-printable")); err != nil {
		log.Fatal(err)
	}
	if err := errors.Join(w.BeginEntity(&mixed), w.BeginEntity(&text)); err != nil {
		log.Fatal(err)
	}
	if _, err := io.WriteString(w, "Café"); err != nil {
		log.Fatal(err)
	}
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", out.String())
	// Output:
	// "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nCaf=C3=A9\r\n--b--\r\n"
}

// Stream a message of any size, decoding each part as it goes by.
func ExampleReader() {
	r := eml.NewReader(strings.NewReader(sample))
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
			fmt.Println(r.Header().Get("Subject"), n)
		}
	}
	// Output:
	// Lunch 18
}

// Tell a message from other data.
func ExampleScanHeaderBlock() {
	block, ok := eml.ScanHeaderBlock([]byte(sample), 0)
	fmt.Println(ok, block.Fields, block.Terminated)
	// Output:
	// true 3 true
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
	fmt.Println(stored.String() == sample)
	// Output:
	// Lunch
	// true
}
