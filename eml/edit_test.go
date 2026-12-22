package eml

import (
	"bytes"
	"errors"
	"io"
	"mime/quotedprintable"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
)

func contentBytes(c item.Content) ([]byte, error) {
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func written(t testing.TB, m io.WriterTo) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := m.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func leaf(t testing.TB, contentType, content string) *Entity {
	t.Helper()
	p, err := NewPart(contentType, item.Bytes([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Editing leaves the bytes it does not touch, damaged ones included.
func TestEditKeepsOtherBytes(t *testing.T) {
	const in = "Subject : old\nX:a\r b\nContent-Type: multipart/mixed;\n boundary=b\n\npre\n--b \n\none\n--b\n\ntwo\n--b--\nepilogue"
	m, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Root.RemovePart(1); err != nil {
		t.Fatal(err)
	}
	if err := m.Root.Header.Set("Subject", "new"); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(in, "Subject : old", "Subject: new", 1), "\n--b\n\ntwo", "", 1)
	if got := written(t, m); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestBoundaryNeverInContent(t *testing.T) {
	for _, content := range []string{"--b\r\nx", "x\r\n--b--\r\n", "x\r\n--b", "--b  \r\n"} {
		part := leaf(t, "text/plain", content)
		mixed, err := NewMultipart("mixed", part)
		if err != nil {
			t.Fatal(err)
		}
		if err := mixed.SetBoundary("b"); err != nil {
			t.Fatal(err)
		}
		if _, err := mixed.WriteTo(io.Discard); !errors.Is(err, ErrBoundaryInContent) {
			t.Errorf("%q: %v", content, err)
		}
	}
	// Two multiparts given one boundary.
	inner, _ := NewMultipart("alternative", leaf(t, "text/plain", "x"))
	outer, _ := NewMultipart("mixed", inner)
	if err := errors.Join(inner.SetBoundary("b"), outer.SetBoundary("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := outer.WriteTo(io.Discard); !errors.Is(err, ErrBoundaryInContent) {
		t.Errorf("shared boundary: %v", err)
	}
	// A random boundary that collides is replaced.
	mixed, _ := NewMultipart("mixed")
	taken := mixed.Boundary()
	if err := mixed.InsertPart(0, leaf(t, "text/plain", "--"+taken)); err != nil {
		t.Fatal(err)
	}
	m, err := Parse([]byte(written(t, mixed)))
	if err != nil || m.Root.Boundary() == taken || len(m.Root.Parts()) != 1 {
		t.Errorf("boundary %q, %d parts, %v", m.Root.Boundary(), len(m.Root.Parts()), err)
	}
	// The streaming writer refuses too.
	w := NewWriter(io.Discard)
	var h Header
	h.Set("Content-Type", "multipart/mixed; boundary=b")
	if err := errors.Join(w.BeginEntity(&h), w.BeginEntity(nil)); err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "text\r\n--b")
	if err := w.Close(); !errors.Is(err, ErrBoundaryInContent) {
		t.Errorf("writer: %v", err)
	}
}

// Content of every shape comes back unchanged from a built message, whatever
// encoding was chosen for it.
func TestNewPartKeepsContent(t *testing.T) {
	for _, content := range []string{"", "plain", "a\r\nb\r\n", "a\nb", "a\rb", "tab\t \r\n.", "café\r\n",
		"nul\x00", strings.Repeat("long ", 400), "From \r\n=_\r\n", "trailing \r\n"} {
		for _, contentType := range []string{"text/plain", "application/octet-stream"} {
			m, err := Parse([]byte(written(t, leaf(t, contentType, content))))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := contentBytes(m.Root.Content()); err != nil || string(got) != content {
				t.Errorf("%s %q: read back %q as %s", contentType, content, got, m.Root.TransferEncoding())
			}
		}
	}
}

func TestHeaderValues(t *testing.T) {
	var h Header
	for _, value := range []string{"plain", "café au lait", "=?utf-8?q?x?=", strings.Repeat("word ", 60) + "end",
		strings.Repeat("x", 2000), strings.Repeat("é", 500)} {
		if err := h.Set("Subject", value); err != nil {
			t.Fatal(err)
		}
		f, _ := h.Lookup("subject")
		if got := f.Text(); got != value {
			t.Errorf("%.40q read back %.40q", value, got)
		}
		for _, line := range strings.Split(string(f.line), "\r\n") {
			if len(line) > 78 {
				t.Errorf("line of %d for %.20q", len(line), value)
			}
		}
	}
	for _, bad := range [][2]string{{"", "v"}, {"A:b", "v"}, {"A b", "v"}, {"A", "v\r\nB: 1"}, {"A", "v\n"}, {"A", "\x00"}} {
		if err := h.Set(bad[0], bad[1]); !errors.Is(err, ErrInvalidHeader) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := h.SetAddresses("To", Address{Addr: "a@x>, <b@y"}); !errors.Is(err, ErrInvalidHeader) {
		t.Errorf("address: %v", err)
	}
}

func FuzzParameter(f *testing.F) {
	for _, s := range []string{"a.txt", "résumé \"x\"\\.pdf", "=?utf-8?q?x?=", strings.Repeat("é ", 80), "a*'%;"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 4096 || strings.ToValidUTF8(value, "") != value {
			return
		}
		field, err := FormatParameters("attachment", Params{{Name: "filename", Value: value}})
		if strings.ContainsAny(value, "\r\n") {
			if err == nil {
				t.Fatal("line break accepted")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var h Header
		if err := h.Set("Content-Disposition", field); err != nil {
			// Too long for one line: only folding can refuse it.
			return
		}
		g, _ := h.Lookup("Content-Disposition")
		if _, params, _ := ParseParameters(g.Raw()); params.Get("filename") != value {
			t.Fatalf("%q read back %q from %q", value, params.Get("filename"), field)
		}
	})
}

func FuzzEncoder(f *testing.F) {
	for _, s := range []string{"", "a b \r\n=\n\r", strings.Repeat("é", 100), "x \t"} {
		f.Add([]byte(s), uint8(3))
	}
	f.Fuzz(func(t *testing.T, data []byte, step uint8) {
		for _, enc := range []TransferEncoding{EncodingBase64, EncodingQuotedPrintable, EncodingUUEncode} {
			var out bytes.Buffer
			opts := []EncoderOption{}
			if enc == EncodingQuotedPrintable {
				opts = append(opts, WithBinary())
			}
			w := NewEncoder(&out, enc, opts...)
			if _, err := io.CopyBuffer(struct{ io.Writer }{w}, &stepReader{data, int(step) + 1}, make([]byte, 512)); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(out.String(), "\r\n") {
				if len(line) > 76 {
					t.Fatalf("%s: line of %d", enc, len(line))
				}
			}
			got, err := io.ReadAll(NewDecoder(bytes.NewReader(out.Bytes()), enc))
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s: %q read back %q", enc, data, got)
			}
			// An independent reader agrees.
			if enc == EncodingQuotedPrintable {
				got, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(out.Bytes())))
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("standard reader: %q read back %q, %v", data, got, err)
				}
			}
		}
	})
}

// Any message can be edited, and undoing an edit restores its bytes.
func FuzzEdit(f *testing.F) {
	for _, s := range shapes {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<13 {
			return
		}
		m, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		root := m.Root
		if root.separator.n > 0 {
			n := root.Header.Len()
			if err := root.Header.Add("X-Fuzz", "1"); err != nil {
				t.Fatal(err)
			}
			if n == 0 || bytes.HasSuffix(root.Header.At(n-1).line, []byte("\n")) {
				root.Header.Remove(n)
				if got := written(t, m); got != string(data) {
					t.Fatalf("add and remove a field: %q, want %q", got, data)
				}
			}
		}
		for e := range root.All() {
			if e.kind != KindMultipart || !e.Closed() || len(e.parts) == 0 {
				continue
			}
			n := len(e.parts)
			if err := e.InsertPart(n, leaf(t, "text/x-fuzz", "new")); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := m.WriteTo(&out); err != nil {
				if errors.Is(err, ErrBoundaryInContent) {
					return
				}
				t.Fatal(err)
			}
			if !bytes.Contains(out.Bytes(), []byte("text/x-fuzz")) {
				t.Fatalf("part missing from %q", out.String())
			}
			if err := e.RemovePart(n); err != nil {
				t.Fatal(err)
			}
			if got := written(t, m); got != string(data) {
				t.Fatalf("insert and remove a part: %q, want %q", got, data)
			}
			break
		}
		// Removing every part of every multipart must still write.
		for e := range root.All() {
			for len(e.parts) > 0 {
				if err := e.RemovePart(0); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := m.WriteTo(io.Discard); err != nil && !errors.Is(err, ErrBoundaryInContent) {
			t.Fatal(err)
		}
	})
}
