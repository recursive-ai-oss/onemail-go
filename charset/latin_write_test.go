package charset_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/charset"
)

// Every character of Latin-6, -8 and -10 is written back as the byte it was.
func TestWriteLatin6810(t *testing.T) {
	for label, sample := range map[string]struct {
		b byte
		r rune
	}{"iso-8859-10": {0xa1, '\u0104'}, "iso-8859-14": {0xa1, '\u1e02'}, "iso-8859-16": {0xa4, '\u20ac'}} {
		e, ok := charset.Lookup(label)
		if !ok {
			t.Fatal(label)
		}
		if out, issues := e.Encode(string(sample.r)); !bytes.Equal(out, []byte{sample.b}) || len(issues) != 0 {
			t.Errorf("%s: %x %v", label, out, issues)
		}
		var all []byte
		for i := 0xa0; i <= 0xff; i++ {
			all = append(all, byte(i))
		}
		text, _ := e.Decode(all)
		if out, issues := e.Encode(text); !bytes.Equal(out, all) || len(issues) != 0 {
			t.Errorf("%s: %x %v", label, out, issues)
		}
	}
}
