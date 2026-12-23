package display

import (
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// The output stays in its box wherever a page puts it among elements that
// hold other content, list items and ruby annotations included.
func TestPlacementInHostElements(t *testing.T) {
	hosts := [][2]string{
		{"<div>", "</div>"}, {"<ul><li>", "</li></ul>"}, {"<dl><dd>", "</dd></dl>"}, {"<dl><dt>", "</dt></dl>"},
		{"<ruby>", "</ruby>"}, {"<ul><li><ruby>", "</ruby></li></ul>"}, {"<dl><dd><ruby>", "</ruby></dd></dl>"},
		{"<a href=h>", "</a>"}, {"<p>", "</p>"}, {"<table><tr><td>", "</td></tr></table>"},
	}
	bodies := []string{
		`<li>A</li>B`, `<li>A<li>B`, `<dd>A</dd>B`, `<dt>A<dd>B`, `<div><p><li>A</li></p></div>B`,
		`<ul><li><rt>A</rt></li></ul>B`, `<li><rp>A</rp></li>B`, `<p>A<rt>B</p>C`, `<dl><dd><rt>A</dd></dl>B`,
		`<ruby>A<rp>(</rp><rt>B</rt></ruby>C`, `<ruby><table><tr><td><li><rt>A</li></td></tr></table></ruby>B`,
		`<a href=#x><li>A</a>B`, `<rb><rtc><li>A</rtc>B`,
	}
	for _, body := range bodies {
		out := Sanitize(body).HTML
		checkOutput(t, out, false)
		if again := Sanitize(out).HTML; strings.Contains(again, "<rt") != strings.Contains(out, "<rt") {
			t.Errorf("%s: %q sanitises to %q", body, out, again)
		}
		for _, h := range hosts {
			doc, err := onehtml.ParseBytes([]byte("<!DOCTYPE html><body>"+h[0]+out+h[1]), onehtml.WithEncoding("utf-8"))
			if err != nil {
				t.Fatal(err)
			}
			for n := range doc.Root().Descendants() {
				if n.Kind() == onehtml.TextNode && strings.TrimSpace(n.Data()) != "" && !n.Parent().Is("style") && !inTheBox(n) {
					t.Errorf("%s in %s: %q is outside the box", body, h[0], n.Data())
				}
			}
		}
	}
}

func inTheBox(n onehtml.Node) bool {
	for p := n.Parent(); p.Valid(); p = p.Parent() {
		if class, _ := p.Get("class"); class == boxClass {
			return true
		}
	}
	return false
}

// A font face would be seen by the whole page: it is removed, whatever it is
// called, and what it would load is reported.
func TestFontFacesRemoved(t *testing.T) {
	r := Sanitize(`<style>@font-face{font-family:Brand;src:url(https://example.org/f)}`+
		`@media screen{@font-face{font-family:B;src:url(https://example.org/g)}}p{font-family:Brand,serif}</style><p>x</p>`,
		AllowRemoteContent())
	if strings.Contains(r.HTML, "font-face") || !strings.Contains(r.HTML, ".omx p{font-family:Brand, serif}") {
		t.Errorf("output %q", r.HTML)
	}
	if len(r.References) != 1 || r.References[0].Kind != KindFont || r.References[0].Outcome != Removed {
		t.Errorf("remote %+v", r.References)
	}
}

// The caller's function is asked for an attachment's address once, however
// often the body refers to it.
func TestAttachmentURLAskedOnce(t *testing.T) {
	m, err := eml.Parse([]byte("Content-Type: multipart/related; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n" +
		strings.Repeat(`<img src="cid:a">`, 100) + "\r\n--b\r\nContent-Type: image/png\r\nContent-ID: <a>\r\n\r\nx\r\n--b--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"https://example.org/a", ""} {
		asked := 0
		if _, err := Render(m, AllowRemoteContent(), WithAttachmentURL(func(item.Attachment) string { asked++; return answer })); err != nil {
			t.Fatal(err)
		}
		if asked != 1 {
			t.Errorf("answer %q: asked %d times", answer, asked)
		}
	}
}
