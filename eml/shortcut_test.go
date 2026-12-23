package eml

import (
	"bytes"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

// The eight-byte steps must take exactly what a byte at a time would.
func TestPlainRunMatchesByteByByte(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const set = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa   =\r\n\t\x00\x7f\x80\xff!~"
	for range 200000 {
		p := make([]byte, r.IntN(100))
		for i := range p {
			p[i] = set[r.IntN(len(set))]
		}
		line := r.IntN(encodedLine)
		want := 0
		for fit := min(len(p), encodedLine-1-line); want < fit && (printable(p[want]) || p[want] == ' ' && want+1 < len(p) && printable(p[want+1])); {
			want++
		}
		e := &encoder{line: line}
		if got := e.plain(p); got != want || string(e.out) != string(p[:want]) {
			t.Fatalf("plain(%q) at %d = %d, want %d", p, line, got, want)
		}
	}
}

// The first bytes taken without decoding a body are those of the whole body.
func TestPrefixMatchesWholeDecode(t *testing.T) {
	bodies := []string{"", "eJ8+Ig==", "eJ8+IgECAwQFBgcI\r\nCQoL\r\n", "e J 8 + I g", "=78=9F>\"=\r\nrest",
		strings.Repeat("\r\n", 100) + "eJ8+Ig==", strings.Repeat("a = b ", 100), "!!!!" + strings.Repeat("QUJD", 100),
		"begin 644 a\r\n#86)C\r\n`\r\nend\r\n"}
	for _, encoding := range []string{"base64", "quoted-printable", "x-uuencode"} {
		for _, body := range bodies {
			m, err := Parse([]byte("Content-Transfer-Encoding: " + encoding + "\r\n\r\n" + body))
			if err != nil {
				t.Fatal(err)
			}
			content := m.Root.Content()
			r, err := content.Open()
			if err != nil {
				t.Fatal(err)
			}
			whole, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			for _, size := range []int{1, 4, 64} {
				p := make([]byte, size)
				n, ok := content.(*decodedContent).Prefix(p)
				if ok && !bytes.Equal(p[:n], whole[:min(size, len(whole))]) {
					t.Errorf("%s %q: prefix of %d = %q, whole %q", encoding, body, size, p[:n], whole)
				}
			}
		}
	}
}
