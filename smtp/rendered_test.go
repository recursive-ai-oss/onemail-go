package smtp

import (
	"bytes"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// A small tree is written into memory once; a large one is left to be streamed.
func TestRendered(t *testing.T) {
	for size, held := range map[int]bool{100: true, renderedMax: false} {
		d := eml.Draft{From: []eml.Address{{Addr: "a@example.org"}}, To: []eml.Address{{Addr: "b@example.org"}},
			Date: time.Unix(0, 0), MessageID: "id@example.org", Text: "hello",
			Attachments: []eml.Attachment{{FileName: "a.bin", Content: item.Bytes(make([]byte, size))}}}
		m, err := d.Message()
		if err != nil {
			t.Fatal(err)
		}
		var want bytes.Buffer
		if _, err := m.WriteTo(&want); err != nil {
			t.Fatal(err)
		}
		msg := FromMessage(m)
		got := msg.rendered()
		switch {
		case held && !bytes.Equal(got.data, want.Bytes()):
			t.Errorf("%d bytes: held %q, want %q", size, got.data, want.Bytes())
		case !held && got != msg:
			t.Errorf("%d bytes: a large message was held", size)
		}
	}
}
