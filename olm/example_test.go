package olm_test

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"strings"

	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/olm"
)

// sample builds a small archive with one message and an attachment.
func sample() *bytes.Reader {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	add := func(name, data string) {
		f, err := w.Create(&zip.Header{Name: name})
		if err != nil {
			log.Fatal(err)
		}
		io.WriteString(f, data)
	}
	add("Local/com.microsoft.__Messages/Inbox/message_00000.xml", `<emails elementCount="1"><email>
<OPFMessageCopySubject>Figures</OPFMessageCopySubject>
<OPFMessageCopyFromAddresses><emailAddress OPFContactEmailAddressAddress="ada@example.org"/></OPFMessageCopyFromAddresses>
<OPFMessageCopyAttachmentList><messageAttachment OPFAttachmentName="a.txt"
 OPFAttachmentURL="Local/com.microsoft.__Messages/Inbox/com.microsoft.__Attachments/a_0000"/></OPFMessageCopyAttachmentList>
</email></emails>`)
	add("Local/com.microsoft.__Messages/Inbox/com.microsoft.__Attachments/a_0000", "hello")
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func ExampleNewFile() {
	file := sample()
	a, err := olm.NewFile(file, file.Size())
	if err != nil {
		log.Fatal(err)
	}
	for it, err := range a.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := it.Subject()
		fmt.Println(it.Kind(), subject, it.From()[0].Addr)
		attachments, err := it.Attachments()
		if err != nil {
			log.Fatal(err)
		}
		for _, at := range attachments {
			r, err := at.Content.Open()
			if err != nil {
				log.Fatal(err)
			}
			data, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println(at.FileName, at.ContentType, string(data))
		}
	}
	// Output:
	// message Figures ada@example.org
	// a.txt text/plain hello
}

func ExampleArchive_Folders() {
	file := sample()
	a, err := olm.NewFile(file, file.Size())
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range a.Folders() {
		n := 0
		for _, err := range f.Messages() {
			if err != nil {
				log.Fatal(err)
			}
			n++
		}
		fmt.Println(strings.Join(f.Path, "/"), n)
	}
	// Output: Inbox 1
}
