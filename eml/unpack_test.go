package eml

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/item"
)

func TestUnpacker(t *testing.T) {
	source := []byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: application/x-packed\r\n\r\np\r\n--b--\r\n")
	asked := 0
	m, err := Parse(source, WithUnpacker(func(_ *Header, e *Entity) *Unpacked {
		if mediaType, _ := e.ContentType(); mediaType != "application/x-packed" {
			return nil
		}
		asked++
		body := &item.Body{ContentType: "text/plain", Content: item.Bytes([]byte("inside"))}
		return &Unpacked{Text: body, RTF: body, Attachments: []item.Attachment{{FileName: "a"}, {FileName: "b"}},
			Defects: []item.Defect{{Code: "odd"}}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := m.TextBody()
	rtf, _ := m.RTFBody()
	attached, _ := m.Attachments()
	if text == nil || rtf == nil || len(attached) != 2 || len(m.Defects()) == 0 || asked != 1 {
		t.Errorf("%v %v %d %v %d", text, rtf, len(attached), m.Defects(), asked)
	}
	var out bytes.Buffer
	if _, err := m.WriteTo(&out); err != nil || !bytes.Equal(out.Bytes(), source) {
		t.Errorf("%v %q", err, out.Bytes())
	}
}
