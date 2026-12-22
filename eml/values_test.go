package eml

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestParseAddresses(t *testing.T) {
	for in, want := range map[string]string{
		`Doe, John <j@x.example>`:            `"Doe, John"<j@x.example> ambiguous-unquoted-comma-in-phrase`,
		`john, mary@`:                        `""<john> ""<mary@> missing-domain`,
		`<a@x.example><b@y.example>`:         `""<a@x.example> ""<b@y.example> ambiguous-adjacent-angle-addrs`,
		`a@x.example; b@y.example`:           `""<a@x.example> unparsed-address-text`,
		`John john@x.example`:                `"John"<john@x.example> missing-angle-brackets`,
		`g: a@x.example, "B" <b@x>;, c@x`:    `group "g"[""<a@x.example> "B"<b@x>] ""<c@x>`,
		`j @ x . example (Joe (the) Bloggs)`: `"Joe (the) Bloggs"<j@x.example>`,
		`<@a.example,@b.example:j@x>`:        `""<j@x> obsolete-route`,
		`"John <j@x.example>`:                `"John"<j@x.example> unterminated-quote`,
		`Ann <>`:                             `"Ann"<> empty-address`,
	} {
		list, defects := ParseAddresses([]byte(in))
		var got []string
		for _, a := range list {
			if !a.Group {
				got = append(got, fmt.Sprintf("%q<%s>", a.Name, a.Addr))
				continue
			}
			var members []string
			for _, m := range a.Members {
				members = append(members, fmt.Sprintf("%q<%s>", m.Name, m.Addr))
			}
			got = append(got, fmt.Sprintf("group %q[%s]", a.Name, strings.Join(members, " ")))
		}
		for _, d := range defects {
			got = append(got, string(d.Code))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s:\n got %s\nwant %s", in, s, want)
		}
	}
}

func TestParseParameters(t *testing.T) {
	value, params, defects := ParseParameters([]byte("Text/Plain (c); a*1=two; a*0*=utf-8''one%20; b=x y.pdf (c); c=\"q\\\"; d\""))
	if got := fmt.Sprint(value, params, len(defects)); got != `text/plain[{a one two utf-8  true} {b x y.pdf   false} {c q"; d   false}] 0` {
		t.Error(got)
	}
}

func TestEncodeWordsRoundTrip(t *testing.T) {
	for _, s := range []string{"plain", "café au lait", "=?not a word?=", strings.Repeat("日本 ", 40), "a é  é b"} {
		encoded := EncodeWords(s)
		for _, w := range strings.Fields(encoded) {
			if len(w) > 75 {
				t.Errorf("word of %d", len(w))
			}
		}
		if got, _ := DecodeWords([]byte(encoded)); got != s {
			t.Errorf("%q: %q decodes to %q", s, encoded, got)
		}
	}
}

func decodeAll(e TransferEncoding, r io.Reader) (string, []string) {
	d := NewDecoder(r, e)
	b, _ := io.ReadAll(d)
	var codes []string
	for _, x := range d.Defects() {
		codes = append(codes, string(x.Code))
	}
	return string(b), codes
}

func TestDecoder(t *testing.T) {
	for _, c := range []struct {
		encoding TransferEncoding
		in, out  string
		defect   string
	}{
		{EncodingBase64, "aGVs\r\nbG8=", "hello", ""},
		{EncodingBase64, "aGk=aGk=", "hihi", "misplaced-base64-padding"},
		{EncodingBase64, "aGk", "hi", "truncated-base64-group"},
		{EncodingQuotedPrintable, "a=3D=3d= \r\nb \r\n", "a==b \r\n", ""},
		{EncodingQuotedPrintable, "a=ZZ", "a=ZZ", "invalid-quoted-printable-escape"},
		{EncodingQuotedPrintable, "a=", "a=", "truncated-quoted-printable-escape"},
		{EncodingUUEncode, "x\nbegin 644 f\n#86)C\n`\nend\ny\n", "abc", ""},
	} {
		for _, r := range []io.Reader{strings.NewReader(c.in), iotest.OneByteReader(strings.NewReader(c.in))} {
			got, codes := decodeAll(c.encoding, r)
			if got != c.out || strings.Join(codes, " ") != c.defect {
				t.Errorf("%s %q: %q %v", c.encoding, c.in, got, codes)
			}
		}
	}
}

func FuzzValues(f *testing.F) {
	for _, s := range []string{"Doe, J <j@x>, g:a@b;", "Mon, 14 May 2001 23 : 39 :00 +0000", "a/b; n*0*=x''%41; n*1=\"q",
		"=?utf-8?b?w6k=?= =?q?", "<a@b> (c", "\"<\\", "["} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		ParseAddresses(b)
		ParseDate(b)
		ParseMessageIDs(b)
		ParseParameters(b)
		text, _ := DecodeWords(b)
		EncodeWords(text)
	})
}

func FuzzDecoder(f *testing.F) {
	for _, s := range []string{"aGk=aGk", "a= \r\n=4", "begin 1 f\nM\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, e := range []TransferEncoding{EncodingBase64, EncodingQuotedPrintable, EncodingUUEncode} {
			whole, codes := decodeAll(e, bytes.NewReader(b))
			pieces, again := decodeAll(e, iotest.OneByteReader(bytes.NewReader(b)))
			if whole != pieces || !slices.Equal(codes, again) {
				t.Fatalf("%s: %q %v, byte by byte %q %v", e, whole, codes, pieces, again)
			}
		}
	})
}
