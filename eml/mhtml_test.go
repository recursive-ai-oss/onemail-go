package eml_test

import (
	"bytes"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// A page that was built reads back, and its references resolve.
func TestMHTMLRoundTrip(t *testing.T) {
	draft := eml.MHTMLDraft{
		Subject: "Page é", HTML: `<img src="a b.png"><img src="cid:x@y">`, Location: "http://h.example/d/p.html",
		Resources: []eml.MHTMLResource{
			{ContentType: "image/png", Location: "http://h.example/d/a b.png", Content: item.Bytes([]byte("A"))},
			{ContentType: "image/png", ContentID: "x@y", Content: item.Bytes([]byte("B"))},
		},
	}
	built, err := draft.Message()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := built.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	m, err := eml.Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	page, ok := eml.FindMHTML(m.Root)
	if !ok || page.Root != page.Resources[0] || len(page.Defects) != 0 || page.BaseURI != "http://h.example/d/p.html" {
		t.Fatalf("%v %+v", ok, page)
	}
	for reference, want := range map[string]int{"a b.png": 1, "./a%20b.png": 1, "HTTP://H.EXAMPLE:80/d/a%20b.png#top": 1,
		"cid:X@Y": 2, "p.html": 0} {
		r, ok := page.Resolve(reference, "")
		if !ok || r != page.Resources[want] {
			t.Errorf("%q resolved to %+v", reference, r)
		}
	}
	for _, reference := range []string{"cid:", "mid:a/b", "other.png", ""} {
		if r, ok := page.Resolve(reference, "http://elsewhere.example/"); ok {
			t.Errorf("%q resolved to %+v", reference, r)
		}
	}
}

// What an enclosing multipart/related holds can be referred to from inside.
func TestMHTMLEnclosing(t *testing.T) {
	m, err := eml.Parse([]byte("Content-Type: multipart/related; boundary=o\r\n\r\n" +
		"--o\r\nContent-Type: multipart/alternative; boundary=a\r\n\r\n" +
		"--a\r\nContent-Type: multipart/related; boundary=i\r\n\r\n" +
		"--i\r\nContent-Type: text/html\r\n\r\nx\r\n--i--\r\n--a--\r\n" +
		"--o\r\nContent-Type: image/png\r\nContent-ID: <up@x>\r\n\r\nA\r\n--o--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	inner, ok := eml.MHTMLOf(m.Root.Parts()[0].Parts()[0])
	if !ok {
		t.Fatal("no view")
	}
	if _, ok := inner.Resolve("cid:up@x", ""); ok {
		t.Error("a view of one entity knows nothing around it")
	}
	outer, ok := eml.FindMHTML(m.Root)
	if !ok {
		t.Fatal("no view")
	}
	if r, ok := outer.Resolve("cid:up@x", ""); !ok || r.ContentID != "up@x" {
		t.Errorf("%v %+v", ok, r)
	}
}

func TestMHTMLDraftRejectsLineBreaks(t *testing.T) {
	for _, d := range []eml.MHTMLDraft{
		{Subject: "a\r\nBcc: x"}, {Location: "a\r\nb"}, {ContentID: "a>\r\n"},
	} {
		if _, err := d.Message(); err == nil {
			t.Errorf("%+v was accepted", d)
		}
	}
}

func FuzzMHTML(f *testing.F) {
	f.Add([]byte("Content-Type: multipart/related; boundary=m; start=\"<r>\"\r\n\r\n--m\r\nContent-Type: text/html\r\n"+
		"Content-Location: a/../b\r\n\r\nx\r\n--m\r\nContent-ID: <r>\r\nContent-Base: http://h/\r\n\r\ny\r\n--m--\r\n"), "../c?d#e", "f/")
	f.Add([]byte("Content-Type: text/html\r\nContent-Location: //[::1]:80/%zz\r\n\r\n"), "cid:%41", "http://a:b@C:443/")
	f.Add([]byte(strings.Repeat("Content-Type: message/rfc822\r\n\r\n", 80)), "mid:a/b", "")
	f.Fuzz(func(t *testing.T, data []byte, reference, base string) {
		m, err := eml.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		if page, ok := eml.FindMHTML(m.Root); ok {
			page.Resolve(reference, base)
			page.ResolveURI(reference, base)
		}
		eml.NormalizeURI(reference)
		eml.UnescapeURI(reference)
		eml.ResolveURI(base, reference)
	})
}

// A long base is not copied into every part.
func TestMHTMLLongBase(t *testing.T) {
	data := "Content-Type: multipart/related; boundary=m\r\nContent-Location: http://h.example/" +
		strings.Repeat("a/", 100_000) + "\r\n\r\n" +
		strings.Repeat("--m\r\nContent-Location: x\r\n\r\n\r\n", 9000) + "--m--\r\n"
	m, err := eml.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	page, ok := eml.FindMHTML(m.Root)
	if !ok || len(page.Resources) != 9000 || page.BaseURI != "thismessage:/" {
		t.Fatalf("%v %d %d", ok, len(page.Resources), len(page.BaseURI))
	}
}
