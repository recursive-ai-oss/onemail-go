package display

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onehtml"
)

func TestText(t *testing.T) {
	for _, c := range []struct {
		name, html, want string
		opts             []TextOption
	}{
		{"blocks", "<div>a  \n b</div><div>c<br><br><br><br><br>d</div><p>&nbsp;</p><p>e&shy;f</p>", "a b\nc\n\n\nd\n\nef", nil},
		{"lists", `<ol start=9><li>a<li>b<ul><li>c</ul></ol><dl><dt>t<dd>d</dl>`, "9. a\n10. b\n    * c\n\nt\n    d", nil},
		{"table", `<table><tr><td>a</td><td>b</td></tr><tr><td><p>c</p></td><td>d</td></tr></table>`, "a | b\n\nc\n\nd", nil},
		{"quote", `<p>x</p><blockquote>a<p>b</p><blockquote>c</blockquote></blockquote>y`,
			"x\n\n> a\n>\n> b\n>\n> > c\n\ny", nil},
		{"hidden", `<style>.h{display:none}</style><p class=h>no</p><p hidden>no</p><p style="visibility:hidden">no</p>` +
			`<script>no</script>yes`, "yes", nil},
		{"pre", "<pre>  a\n\n  b</pre>", "  a\n\n  b", nil},
		{"links", `<a href="http://www.example.com/">example.com</a> <a href="#x">in</a> <a href="javascript:x()">js</a> ` +
			`<a href="https://e.example/"><img src=x></a>`, "example.com in js <https://e.example/>", nil},
		{"footnotes", `<a href="https://e.example/a">a</a>`, "a [1]\n\n[1] https://e.example/a", []TextOption{WithLinkStyle(LinkFootnotes)}},
		{"images", `<img alt="Logo"><img alt="dot" width=1 height=1>`, "[Logo]", nil},
		{"width", "<blockquote>aaa bbb ccc</blockquote>", "> aaa\n> bbb\n> ccc", []TextOption{WithLineWidth(6)}},
	} {
		if got := Text(c.html, c.opts...).Text; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	deep := Text(strings.Repeat("<ul><li><blockquote>", 100_000) + "x")
	if len(deep.Text) > 1000 || !deep.Truncated {
		t.Errorf("deep: %d bytes, truncated %v", len(deep.Text), deep.Truncated)
	}
}

func TestFromText(t *testing.T) {
	got := FromText("  a  b\r\n> > q\n\n<x> \x1b http://e.example/(1).", Fragment()).HTML
	want := `<p>&nbsp; a &nbsp;b</p><blockquote type="cite"><blockquote type="cite"><p>q</p></blockquote></blockquote>` +
		`<p>&lt;x&gt; &nbsp;<a href="http://e.example/(1)">http://e.example/(1)</a>.</p>`
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestFlowedRoundTrip(t *testing.T) {
	want := []Paragraph{{0, "From here the text is long enough that it has to wrap more than once."},
		{2, "> not a mark"}, {0, ""}, {0, "-- "}, {0, " stuffed"}, {1, strings.Repeat("x", 90)}}
	for _, delSp := range []bool{false, true} {
		got := ParseFlowed(EncodeFlowed(want, 20, delSp), delSp)
		if !slices.Equal(got, want) {
			t.Errorf("delSp %v: %q", delSp, got)
		}
	}
}

func FuzzText(f *testing.F) {
	for _, html := range attacks {
		f.Add(html, "> a \nb http://x/)", uint8(10))
	}
	f.Fuzz(func(t *testing.T, html, text string, width uint8) {
		if len(html) > 10_000 || len(text) > 10_000 {
			return
		}
		Text(html, WithLineWidth(int(width)), WithLinkStyle(LinkFootnotes))
		out := FromText(text, Fragment()).HTML
		doc, err := onehtml.ParseBytes([]byte(out))
		if err != nil {
			t.Fatal(err)
		}
		for n := range doc.Body().Descendants() {
			if n.Kind() == onehtml.ElementNode && n.Name() != "body" && !set("p br blockquote a")[n.Name()] {
				t.Fatalf("<%s> from %q", n.Name(), text)
			}
		}
		for _, delSp := range []bool{false, true} {
			EncodeFlowed(ParseFlowed(text, delSp), int(width), delSp)
		}
	})
}
