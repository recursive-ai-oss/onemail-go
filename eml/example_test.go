package eml_test

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"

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
