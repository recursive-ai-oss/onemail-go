package contact_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/contact"
)

func TestSetText(t *testing.T) {
	const text = "a;b, c\\d\nsecond é"
	for _, c := range []struct {
		version contact.Version
		line    string
		read    string
	}{
		{contact.Version21, "NOTE;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:a\\;b, c\\\\d=0D=0Asecond =C3=A9", "a;b, c\\d\r\nsecond é"},
		{contact.Version30, `NOTE:a\;b\, c\\d\nsecond é`, text},
		{contact.Version40, `NOTE:a;b\, c\\d\nsecond é`, text},
	} {
		f := contact.New()
		card, err := f.Add(c.version)
		if err != nil {
			t.Fatal(err)
		}
		if err := card.SetText("NOTE", text); err != nil {
			t.Fatal(err)
		}
		if err := card.SetText("ORG", "x;y"); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if _, err := f.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), c.line+"\r\n") {
			t.Errorf("%s wrote %q, want %q", c.version, b.String(), c.line)
		}
		back, err := contact.Parse(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		got := back.Cards()[0]
		if n := got.Notes(); len(n) != 1 || n[0] != c.read {
			t.Errorf("%s note %q, want %q", c.version, n, c.read)
		}
		if o := got.Organizations(); len(o) != 1 || len(o[0]) != 1 || o[0][0] != "x;y" {
			t.Errorf("%s organisation %q", c.version, o)
		}
	}
}
