package eml

import (
	"bytes"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
)

// Whole lines and runs are encoded in one step; the output has to be that of
// writing a byte at a time, through either way of reading encoded content.
func TestEncodeAnyWriteSize(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	atoms := []string{"a", "word", "a_longer_run_of_letters_without_a_break", " ", " ", "\t", "=", "\r\n", "\n", "\r", "\x00", "é"}
	for round := range 400 {
		var b bytes.Buffer
		for range r.IntN(300) {
			b.WriteString(atoms[r.IntN(len(atoms))])
		}
		if round%50 == 0 {
			for b.Len() < 100<<10 {
				b.Write([]byte{byte(r.IntN(256)), 'a', ' '})
			}
		}
		data := b.Bytes()
		for _, enc := range []TransferEncoding{EncodingBase64, EncodingQuotedPrintable} {
			for _, eol := range []string{"\r\n", "\n"} {
				var want bytes.Buffer
				w := encoderFor(&want, enc, eol)
				for i := range data {
					if _, err := w.Write(data[i : i+1]); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				c := &encodedContent{src: item.Bytes(data), encoding: enc, eol: eol, size: -1}
				for _, whole := range []bool{true, false} {
					rc, err := c.Open()
					if err != nil {
						t.Fatal(err)
					}
					var got bytes.Buffer
					var from io.Reader = rc
					if !whole {
						from = struct{ io.Reader }{rc}
					}
					n, err := io.Copy(&got, from)
					if err != nil || n != int64(got.Len()) || !bytes.Equal(got.Bytes(), want.Bytes()) {
						t.Fatalf("round %d, %s %q, whole %v: %d bytes, %v; want %d", round, enc, eol, whole, n, err, want.Len())
					}
				}
			}
		}
	}
}

// RFC 5322 section 2.1.1: a value that does not fit beside its name starts on
// a line of its own, and a quoted name too long for any line is encoded.
func TestLongFirstWordAndName(t *testing.T) {
	var h Header
	id := "<" + strings.Repeat("i", 990) + ">"
	if err := h.Set("Message-ID", id); err != nil {
		t.Fatal(err)
	}
	quotes := strings.Repeat(`"`, 499)
	if err := h.SetAddresses("To", Address{Name: quotes, Addr: "a@b.example"}); err != nil {
		t.Fatal(err)
	}
	for i := range h.Len() {
		for line := range strings.SplitSeq("Message-ID:"+string(h.At(i).Raw()), "\r\n") {
			if len(line) > 998 {
				t.Errorf("line of %d", len(line))
			}
		}
	}
	if got := h.At(0).Text(); got != id {
		t.Errorf("id of %d characters", len(got))
	}
	if got := h.At(1).Addresses(); len(got) != 1 || got[0].Name != quotes {
		t.Errorf("address: %v", got)
	}
}
