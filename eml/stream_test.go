package eml_test

import (
	"io"
	"runtime"
	"testing"

	"recursiveai.org/go/onemail/eml"
)

// bigMessage is a message whose attachment of size bytes is made as it is
// read, so that the test holds none of it.
type bigMessage struct {
	head, tail string
	size       int64
}

func (b bigMessage) length() int64 { return int64(len(b.head)) + b.size + int64(len(b.tail)) }

func (b bigMessage) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for ; n < len(p) && off < b.length(); n, off = n+1, off+1 {
		switch body := off - int64(len(b.head)); {
		case body < 0:
			p[n] = b.head[off]
		case body < b.size:
			p[n] = "abcdefgh\r\n"[body%10]
		default:
			p[n] = b.tail[body-b.size]
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// An edited message read from a ReaderAt is written without its bodies being
// held in memory.
func TestEditedLargeMessageStreams(t *testing.T) {
	src := bigMessage{
		head: "Subject: big\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\nhi\r\n--b\r\nContent-Type: application/x\r\n\r\n",
		size: 64 << 20,
		tail: "\r\n--b--\r\n",
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	m, err := eml.ParseReaderAt(src, src.length())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Root.Header.Set("Subject", "edited"); err != nil {
		t.Fatal(err)
	}
	note, err := eml.NewPart("text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Root.InsertPart(1, note); err != nil {
		t.Fatal(err)
	}
	n, err := m.WriteTo(io.Discard)
	if err != nil || n < src.length() {
		t.Fatal(n, err)
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
		t.Errorf("%d bytes allocated for a body of %d", used, src.size)
	}
}
