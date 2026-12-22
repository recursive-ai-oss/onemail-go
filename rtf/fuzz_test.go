package rtf

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzDecompress(f *testing.F) {
	f.Add(Compress([]byte(`{\rtf1\ansi hello hello hello}`)))
	f.Add(Store([]byte(`{\rtf1}`)))
	f.Add([]byte("LZFu"))
	f.Fuzz(func(t *testing.T, data []byte) {
		limits := WithLimits(Limits{MaxDecompressedBytes: 1 << 20})
		if r, _ := Decompress(data, limits); len(r.Data) > 1<<20 {
			t.Fatal("over the limit")
		}
		if len(data) <= 1<<16 {
			r, err := Decompress(Compress(data), limits)
			if err != nil || !bytes.Equal(r.Data, data) || r.Defects != nil {
				t.Fatalf("round trip: %v %v", r.Defects, err)
			}
		}
	})
}

var seeds = []string{
	`{\rtf1\ansi\fromhtml1 {\fonttbl{\f0\fcharset128 J;}}{\*\htmltag64 <p>}\htmlrtf x\htmlrtf0 \f0\'93\'fa\u-10179?}`,
	`{\rtf1{\colortbl;\red1;}{\stylesheet{\s1 heading 1;}}\s1\cf1 t\par\trowd\intbl a\cell\row}`,
	`{\rtf1{\field{\*\fldinst HYPERLINK "http://a"}{\fldrslt b}}{\pict\pngblip\bin8 01234567}\objattph }`,
	`{\rtf1{\*\listtable{\list{\listlevel}\listid1}}{\*\listoverridetable{\listoverride\listid1\ls1}}\ls1 a\par}`,
	shapes(`{\rtf1{^shp{\*^shpinst{^sp{^sn wzDescription}{^sv d}}{^shptxt t}}{^shprslt r}}{\upr{a}{\*\ud{b}}}{\object{\result c}}}`),
}

func FuzzTokenizer(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tz := NewTokenizer(data)
		at := 0
		for tok, ok := tz.Next(); ok; tok, ok = tz.Next() {
			if tok.Start < at || tok.End <= tok.Start || tok.End > len(data) {
				t.Fatalf("token %v from %d to %d after %d", tok.Kind, tok.Start, tok.End, at)
			}
			at = tok.End
		}
		Deencapsulate(data)
	})
}

var (
	tags    = regexp.MustCompile(`<(/?)([a-z0-9]+)((?: [a-z-]+="[^"<>]*")*)>`)
	allowed = regexp.MustCompile(`^(div|p|h[1-6]|br|b|i|u|s|sup|sub|span|a|img|ul|ol|li|table|tr|td)$`)
)

// checkHTML fails unless every element is one the converter writes, closed in
// order, with no handler, and no address that runs or loads anything.
func checkHTML(t *testing.T, page string) {
	if strings.ContainsAny(tags.ReplaceAllString(page, ""), "<>") {
		t.Fatalf("stray markup: %q", page)
	}
	var open []string
	for _, m := range tags.FindAllStringSubmatch(page, -1) {
		name, attributes := m[2], strings.ToLower(m[3])
		if !allowed.MatchString(name) {
			t.Fatalf("element %s", name)
		}
		for _, bad := range []string{" on", `href="javascript:`, `href="data:`, `href="vbscript:`, "url("} {
			if strings.Contains(attributes, bad) && !strings.HasPrefix(attributes, ` href="http`) {
				t.Fatalf("attributes %q", attributes)
			}
		}
		if i := strings.Index(attributes, `src="`); i >= 0 {
			if src := attributes[i+5:]; !strings.HasPrefix(src, "data:image/") && !strings.HasPrefix(src, "cid:") {
				t.Fatalf("source %q", src)
			}
		}
		switch {
		case name == "br" || name == "img":
		case m[1] == "":
			open = append(open, name)
		case len(open) == 0 || open[len(open)-1] != name:
			t.Fatalf("unbalanced </%s> in %q", name, page)
		default:
			open = open[:len(open)-1]
		}
	}
	if len(open) != 0 {
		t.Fatalf("unclosed %v in %q", open, page)
	}
}

func FuzzToHTML(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		limits := WithLimits(Limits{MaxTextBytes: 1 << 16, MaxNodes: 1 << 12})
		r, err := ToHTML(data, limits)
		if err != nil {
			return
		}
		checkHTML(t, r.HTML)
		if !utf8.ValidString(r.Text) || len(r.Text) > 1<<16 {
			t.Fatalf("text %q", r.Text)
		}
		again, _ := ToHTML(data, limits)
		if again.HTML != r.HTML || again.Text != r.Text {
			t.Fatal("not deterministic")
		}
	})
}

func FuzzEncapsulate(f *testing.F) {
	f.Add("<html><head><style>a{}</style></head><body><p a='>'>x &amp; \u00e9\r\n</p><!-- c --></body></html>")
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			return
		}
		want := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
		for _, rtf := range [][]byte{EncapsulateHTML(s), EncapsulateText(s)} {
			got, err := Deencapsulate(rtf)
			if err != nil || got.Text != want {
				t.Fatalf("%q: %q back, %v", rtf, got.Text, err)
			}
		}
	})
}
