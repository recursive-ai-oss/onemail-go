package sender

import (
	"testing"

	"recursiveai.org/go/onemail/eml"
)

func TestFieldLine(t *testing.T) {
	for in, want := range map[string]string{
		"X: a\r\n b\r\n":    "X: a\r\n b\r\n",
		"X: a\n\tb\n":       "X: a\r\n\tb\r\n",
		"X: a\rFrom: c\r\n": "X: a From: c\r\n",
		"X: a\r\rbody\r\n":  "X: a  body\r\n",
		"X: a\r\r\n b\r\n":  "X: a \r\n b\r\n",
		"X: a\x00b\r\n":     "X: a b\r\n",
		"X: a\r\n b\rc\r\n": "X: a\r\n b c\r\n",
	} {
		m, err := eml.Parse([]byte(in + "\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(FieldLine(m.Root.Header.At(0))); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
