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

// strictParts counts the delimiter lines a reader finds that compares a
// boundary only with the start of each line (RFC 2046 section 5.1.1).
func strictParts(data []byte, boundary string) (n int) {
	before := false
	for line := range bytes.Lines(data) {
		rest, ok := bytes.CutPrefix(line, []byte("--"+boundary))
		if ok && bytes.HasPrefix(rest, []byte("--")) {
			if before {
				n--
			}
			break
		}
		// Two delimiter lines in a row hold no part between them.
		if ok && !before {
			n++
		}
		before = ok
	}
	return n
}

// New content with a line that only starts as a delimiter collides too.
func TestBoundaryPrefix(t *testing.T) {
	for _, content := range []string{"--bx", "text\r\n--b", "--b--x\r\n", "--b \t.\r\n"} {
		// Fixed by the caller.
		fixed, _ := NewMultipart("mixed", leaf(t, "text/plain", content))
		if err := fixed.SetBoundary("b"); err != nil {
			t.Fatal(err)
		}
		if _, err := fixed.WriteTo(io.Discard); !errors.Is(err, ErrBoundaryInContent) {
			t.Errorf("%q, fixed: %v", content, err)
		}
		// Chosen by a function: the next one is taken.
		names := []string{"b", "c"}
		draft := Draft{From: []Address{{Addr: "a@example.org"}}, To: []Address{{Addr: "b@example.org"}}, Text: content, HTML: "<p>", Boundary: func() string { n := names[0]; names = names[1:]; return n }}
		m, err := draft.Message()
		if err != nil {
			t.Fatal(err)
		}
		if out := written(t, m); m.Root.Boundary() != "c" || strictParts([]byte(out), "c") != 2 {
			t.Errorf("%q, chosen: %q", content, out)
		}
		// The streaming writer cannot go back.
		w := NewWriter(io.Discard)
		var h Header
		h.Set("Content-Type", "multipart/mixed; boundary=b")
		if err := errors.Join(w.BeginEntity(&h), w.BeginEntity(nil)); err != nil {
			t.Fatal(err)
		}
		_, err = io.WriteString(w, content)
		if err := errors.Join(err, w.Close()); !errors.Is(err, ErrBoundaryInContent) {
			t.Errorf("%q, writer: %v", content, err)
		}
	}
}

// The delimiters of a multipart inside are not content, though its boundary
// starts with the outer one.
func TestNestedBoundaryPrefix(t *testing.T) {
	inner, _ := NewMultipart("alternative", leaf(t, "text/plain", "x"))
	outer, _ := NewMultipart("mixed", inner)
	if err := errors.Join(inner.SetBoundary("b10"), outer.SetBoundary("b1")); err != nil {
		t.Fatal(err)
	}
	if _, err := outer.WriteTo(io.Discard); err != nil {
		t.Fatal(err)
	}
}

// A multipart that was read is renamed when new content holds its boundary,
// and nothing else in the message changes.
func TestReadBoundaryReplaced(t *testing.T) {
	const signed = "Content-Type: multipart/signed; boundary=s\r\n\r\n--s\r\n\r\nsigned\r\n--s\r\n\r\nsignature\r\n--s--\r\n"
	for _, content := range []string{"--bx", "one\r\n--b\r\ntwo", "--b--"} {
		for _, test := range []struct{ field, delimiter string }{
			{"Content-Type: multipart/mixed; x=b;\r\n boundary=b; y=1", "b"},
			{`Content-Type: Multipart/Mixed (c); boundary = "b"`, "b"},
			{`Content-Type: multipart/mixed; boundary="b "`, "b "},
			{"Content-Type: multipart/mixed; boundary*=us-ascii''b", "b"},
		} {
			data := test.field + "\r\nSubject: s\r\n\r\npre\r\n--" + test.delimiter + " \t\r\n\r\nold\r\n--" +
				test.delimiter + "\r\n" + signed + "\r\n--" + test.delimiter + "--  \r\nepilogue\r\n"
			for _, fromReader := range []bool{false, true} {
				m, err := Parse([]byte(data))
				if fromReader {
					m, err = ParseReaderAt(strings.NewReader(data), int64(len(data)))
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := written(t, m); got != data {
					t.Fatalf("untouched: %q", got)
				}
				old := m.Root.Boundary()
				if err := m.Root.Parts()[0].SetContent(item.Bytes([]byte(content)), Encoding7Bit); err != nil {
					t.Fatal(err)
				}
				out := written(t, m)
				boundary := m.Root.Boundary()
				if boundary == old || !strings.HasPrefix(boundary, "=_") {
					t.Fatalf("%q: boundary %q", content, boundary)
				}
				want := data
				want = strings.ReplaceAll(want, "\n--"+test.delimiter+" ", "\n--"+boundary+" ")
				want = strings.ReplaceAll(want, "\n--"+test.delimiter+"\r", "\n--"+boundary+"\r")
				want = strings.ReplaceAll(want, "\n--"+test.delimiter+"--", "\n--"+boundary+"--")
				want = strings.Replace(want, "\r\nold\r\n", "\r\n"+content+"\r\n", 1)
				// The part that was given a transfer encoding says so.
				field, rest, _ := strings.Cut(out, "\r\nSubject")
				_, wantRest, _ := strings.Cut(want, "\r\nSubject")
				rest = strings.Replace(rest, "Content-Transfer-Encoding: 7bit\r\n", "", 1)
				if rest != wantRest {
					t.Errorf("%q: wrote %q, want %q", content, rest, wantRest)
				}
				if !strings.Contains(test.field, "*") {
					wantField := strings.Replace(test.field, `boundary=b;`, `boundary="`+boundary+`";`, 1)
					wantField = strings.Replace(wantField, `boundary = "b"`, `boundary = "`+boundary+`"`, 1)
					wantField = strings.Replace(wantField, `boundary="b "`, `boundary="`+boundary+`"`, 1)
					if field != wantField {
						t.Errorf("field %q, want %q", field, wantField)
					}
				}
				if got := strictParts([]byte(out), boundary); got != 2 {
					t.Errorf("%q: %d parts", content, got)
				}
				if again := written(t, m); again != out {
					t.Errorf("written twice: %q", again)
				}
			}
		}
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
			opts := []WriterOption{}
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
		// New content that starts as a delimiter does: what is written has the
		// same parts, also for a reader that compares only the start of lines.
		if m, err = Parse(data); err != nil {
			t.Fatal(err)
		}
		root = m.Root
		if root.kind == KindMultipart && root.Closed() && len(root.parts) > 0 && validBoundary(root.Boundary()) {
			if err := root.AddPart(leaf(t, "text/plain", "--"+root.Boundary()+"x\r\n--"+root.Boundary())); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := m.WriteTo(&out); err != nil {
				if errors.Is(err, ErrBoundaryInContent) {
					return
				}
				t.Fatal(err)
			}
			again, err := Parse(out.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if got, want := len(again.Root.Parts()), len(root.parts); got != want {
				t.Fatalf("%d parts, want %d: %q", got, want, out.String())
			}
			body := out.Bytes()[bytes.Index(out.Bytes(), []byte("--"+root.Boundary())):]
			if got, want := strictParts(body, root.Boundary()), len(root.parts); got != want {
				t.Fatalf("%d parts to a strict reader, want %d: %q", got, want, out.String())
			}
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

// A nested multipart cannot have the boundary of one that holds it: its
// delimiter lines would end the outer part (RFC 2046 section 5.1.1).
func TestWriterNestedBoundary(t *testing.T) {
	multipart := func(boundary string) *Header {
		h := &Header{}
		if err := h.Set("Content-Type", "multipart/mixed; boundary="+boundary); err != nil {
			t.Fatal(err)
		}
		return h
	}
	var out strings.Builder
	w := NewWriter(&out)
	if err := errors.Join(w.BeginEntity(multipart("b")), w.BeginEntity(multipart("c"))); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{"b", "c", "b--", "c--"} {
		before := out.String()
		if err := w.BeginEntity(multipart(taken)); !errors.Is(err, ErrBoundaryInContent) || out.String() != before {
			t.Errorf("%q: %v, wrote %q", taken, err, out.String()[len(before):])
		}
	}
	// The writer goes on, and a longer boundary is another one.
	if err := errors.Join(w.BeginEntity(multipart("bx")), w.BeginEntity(nil), w.Close()); err != nil {
		t.Fatal(err)
	}
	m, err := Parse([]byte(out.String()))
	if err != nil || len(m.Root.Parts()) != 1 || len(m.Root.Parts()[0].Parts()) != 1 {
		t.Fatalf("%v: %q", err, out.String())
	}

	// What a next function supplies is checked too.
	w = NewWriter(io.Discard, WithBoundaries(func() string { return "b" }))
	h := &Header{}
	if err := errors.Join(h.Set("Content-Type", "multipart/mixed"), w.BeginEntity(h)); err != nil {
		t.Fatal(err)
	}
	if err := w.BeginEntity(h); !errors.Is(err, ErrBoundaryInContent) {
		t.Error(err)
	}
}
