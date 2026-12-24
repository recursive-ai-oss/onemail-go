package show

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/eml"
)

// copying is Message the simple way, with a copy of the content at each step.
func copying(t *testing.T, outer *eml.Entity, content *eml.Message) []byte {
	root := content.Root
	if Marked(content) {
		root = HeaderEntity(content)
	}
	var body bytes.Buffer
	if _, err := root.WriteTo(&body); err != nil {
		t.Fatal(err)
	}
	m, err := eml.Parse(body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	h := &m.Root.Header
	for i := h.Len() - 1; i >= 0; i-- {
		if !strings.HasPrefix(strings.ToLower(h.At(i).Name()), "content-") {
			h.Remove(i)
		}
	}
	var out bytes.Buffer
	out.WriteString("From: a@example.org\r\nMIME-Version: 1.0\r\n")
	if _, err := m.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// What is shown reads content where it is held, and is byte for byte what
// copying it gives.
func TestMessageWithoutCopies(t *testing.T) {
	long := strings.Repeat("some words on a line\r\n", 600000)
	for name, content := range map[string]string{
		"text":        "Content-Type: text/plain\r\n\r\nHi.\r\n",
		"no headers":  "\r\nHi.\r\n",
		"no body":     "Content-Type: text/plain\r\nSubject: x\r\n",
		"bare LF":     "Subject: x\nContent-Type: text/plain\n\nHi.\n",
		"mixed":       "Subject: x\r\nContent-Type: text/plain\r\nX-A: b\r\nContent-ID: <1@x>\r\n\r\nHi.\r\n",
		"multipart":   "Content-Type: multipart/mixed; boundary=b\r\nSubject: x\r\n\r\npre\r\n--b\r\n\r\none\r\n--b--\r\n",
		"wrapped":     "Content-Type: message/rfc822\r\n\r\nSubject: in\r\nContent-Type: text/plain\r\n\r\nHi.\r\n",
		"wrapped b64": "Content-Type: message/rfc822\r\nContent-Transfer-Encoding: base64\r\n\r\nU3ViamVjdDogaW4NCg0KSGkuDQo=\r\n",
		"long":        "Subject: x\r\nContent-Type: text/plain\r\n\r\n" + long,
	} {
		outer, err := eml.Parse([]byte("From: a@example.org\r\n\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		// Held in pieces, as long decrypted content is.
		data := []byte(content)
		for _, pieces := range [][][]byte{{data}, {data[:5], data[5:]}} {
			m, source, err := bound.Parse(pieces...)
			if err != nil {
				t.Fatal(err)
			}
			shown := Message(outer.Root, m, source, nil, nil, nil)
			if shown == nil {
				t.Fatal(name, "nothing shown")
			}
			var got bytes.Buffer
			if _, err := shown.WriteTo(&got); err != nil {
				t.Fatal(err)
			}
			if want := copying(t, outer.Root, m); !bytes.Equal(got.Bytes(), want) {
				t.Errorf("%s: %.200q, want %.200q", name, got.Bytes(), want)
			}
		}
	}
}
