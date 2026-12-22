package rtf

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
)

// shapes writes the drawing control words, which the input marks with ^. Virus
// scanners take RTF shape properties in a source file for an exploit sample
// (CVE-2010-3333) and remove the file, so no file may hold them as written.
func shapes(s string) string { return strings.ReplaceAll(s, "^", `\`) }

func codes(ds []item.Defect) string {
	var s []string
	for _, d := range ds {
		s = append(s, string(d.Code))
	}
	return strings.Join(s, " ")
}

// The two worked examples of MS-OXRTFCP section 3.1.
func TestSpecificationExamples(t *testing.T) {
	for _, c := range []struct{ packed, plain string }{
		{"2d0000002b0000004c5a4675f1c5c7a703000a007263706731323542320af32068656c090020627705b06c647d0a800fa0",
			"{\\rtf1\\ansi\\ansicpg1252\\pard hello world}\r\n"},
		{"1a0000001c0000004c5a4675e2d44b51410004205758595a0d6e7d010eb0", "{\\rtf1 WXYZWXYZWXYZWXYZWXYZ}"},
	} {
		packed, _ := hex.DecodeString(c.packed)
		got, err := Decompress(packed)
		if err != nil || string(got.Data) != c.plain || !got.CRCVerified || got.Defects != nil {
			t.Errorf("Decompress = %q, %v, %v, %v", got.Data, got.CRCVerified, got.Defects, err)
		}
		if out := Compress([]byte(c.plain)); !bytes.Equal(out, packed) {
			t.Errorf("Compress = %x, want %x", out, packed)
		}
	}
}

func TestCompressRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{0, 1, 2, 17, 4095, 4096, 4097, 20000} {
		for _, alphabet := range []int{1, 3, 256} {
			in := make([]byte, n)
			for i := range in {
				in[i] = byte(r.IntN(alphabet))
			}
			got, err := Decompress(Compress(in))
			if err != nil || !bytes.Equal(got.Data, in) || got.Defects != nil {
				t.Fatalf("n=%d alphabet=%d: %d bytes back, %v, %v", n, alphabet, len(got.Data), got.Defects, err)
			}
		}
	}
}

func TestDecompressionLimits(t *testing.T) {
	bomb := Compress([]byte("abc"))
	bomb[4], bomb[5], bomb[6], bomb[7] = 0xff, 0xff, 0xff, 0x0f
	for _, l := range []Limits{{}, {MaxExpansionRatio: -1}} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		r, err := Decompress(bomb, WithLimits(l))
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
			t.Errorf("%+v: allocated %d bytes", l, used)
		}
		// Without the ratio limit the size is believed up to the output
		// limit, and the data then shows it was wrong.
		if l.MaxExpansionRatio == 0 && (!errors.Is(err, item.ErrLimit) || r.Data != nil) {
			t.Errorf("default limits: %q, %v", r.Data, err)
		}
		if l.MaxExpansionRatio < 0 && (err != nil || string(r.Data) != "abc") {
			t.Errorf("no ratio limit: %q, %v", r.Data, err)
		}
	}
	// A stream that states less than it holds still stops at the limit.
	long := Compress(bytes.Repeat([]byte("a"), 10000))
	long[4], long[5] = 1, 0
	if r, err := Decompress(long, WithLimits(Limits{MaxDecompressedBytes: 100})); !errors.Is(err, item.ErrLimit) || r.Data != nil {
		t.Errorf("output limit: %d bytes, %v", len(r.Data), err)
	}
}

func TestLinksAndMarkupCannotEscape(t *testing.T) {
	for _, url := range []string{
		"javascript:alert(1)", "  JavaScript:x", `java\\'09script:x`, `java\\u10 ?script:x`, "data:text/html,x",
		"vbscript:x", "file:///etc/passwd", "//host/share", `\\\\\\\\host\\\\share`, "page.html",
	} {
		document := `{\rtf1{\field{\*\fldinst HYPERLINK "` + url + `"}{\fldrslt go}}}`
		r, err := ToHTML([]byte(document))
		if err != nil || strings.Contains(r.HTML, "<a ") || r.Text != "go" || codes(r.Defects) != "unsafe-link" {
			t.Errorf("%q: %q, %q, %s", url, r.HTML, r.Text, codes(r.Defects))
		}
	}
	// Font names, descriptions and link targets reach attributes.
	document := `{\rtf1\deff0{\fonttbl{\f0 a;}{\f1 x"'><script>;}}a\f1 b` +
		`{\field{\*\fldinst HYPERLINK "http://a/\\"><script>"}{\fldrslt c}}` +
		shapes(`{\pict{\*\picprop{^sp{^sn wzDescription}{^sv "><script>}}}\pngblip 89504e470d0a1a0a}}`)
	r, err := ToHTML([]byte(document))
	if err != nil || strings.Contains(r.HTML, "<script") || !strings.Contains(r.HTML, `alt="&#34;&gt;&lt;script&gt;"`) {
		t.Errorf("%v: %s", err, r.HTML)
	}
}

// What a long link address or picture description repeats is bounded.
func TestRepeatedAttributesAreBounded(t *testing.T) {
	long := strings.Repeat("a", 8000)
	for name, document := range map[string]string{
		"link per paragraph": `{\rtf1{\field{\*\fldinst HYPERLINK "http://` + long + `"}{\fldrslt ` + strings.Repeat(`x\par `, 2000) + `}}}`,
		"result repeated":    `{\rtf1{\field{\*\fldinst HYPERLINK "http://` + long + `"}` + strings.Repeat(`\fldrslt `, 2000) + `}}`,
		"description":        shapes(`{\rtf1{^shp{^sp{^sn wzDescription}{^sv `) + long + `}}` + strings.Repeat(`{\pict 89504e470d0a1a0a}`, 2000) + `}}`,
	} {
		r, err := ToHTML([]byte(document), WithLimits(Limits{MaxTextBytes: 1 << 20}))
		if err != nil || len(r.HTML) > 3<<20 || len(r.Text) > 1<<20 {
			t.Errorf("%s: %d bytes of HTML and %d of text, %v", name, len(r.HTML), len(r.Text), err)
		}
	}
}

// Inputs that would be quadratic or deeply recursive if handled naively.
func TestHostileShapesFinish(t *testing.T) {
	const n = 1 << 18
	repeat := func(s string) string { return strings.Repeat(s, n) }
	for _, document := range []string{
		repeat("a\n"), `{\rtf1 ` + repeat("{"), `{\rtf1\fromhtml1 ` + repeat(`\'e9`), `{\rtf1 ` + repeat(`\par `),
		`{\rtf1 ` + repeat(`\intbl\cell `), shapes(`{\rtf1{^shp{^sp{^sn wzDescription}{^sv `) + repeat(`\u65?`) + `}}}}`,
	} {
		Deencapsulate([]byte(document), WithLimits(Limits{MaxGroupDepth: -1}))
		ToHTML([]byte(document), WithLimits(Limits{MaxGroupDepth: -1}))
	}
	for _, s := range []string{repeat("<a x='"), repeat("<!--"), repeat("<script>"), repeat("&"), repeat("<")} {
		if got, _ := Deencapsulate(EncapsulateHTML(s)); got.Text != s {
			t.Errorf("%.12q: %d bytes back of %d", s, len(got.Text), len(s))
		}
	}
}

func TestSkippedUnicodeFallback(t *testing.T) {
	// RTF 1.9.1: a control word or symbol in the fallback counts as one
	// character.
	for in, want := range map[string]string{
		`\u8217\rquote x`:         "\u2019x",
		`\uc2 \u8364\bullet\'80x`: "\u20acx",
		`\u233\~x`:                "\u00e9x",
		`\uc3 \u233 ab{c}`:        "\u00e9c",
	} {
		got, _ := Deencapsulate([]byte(`{\rtf1\ansi\fromtext ` + in + `}`))
		if got.Text != want {
			t.Errorf("%s = %q, want %q", in, got.Text, want)
		}
	}
}

func TestListsAndTables(t *testing.T) {
	r, _ := ToHTML([]byte(`{\rtf1{\*\listtable{\list{\listlevel\levelnfc0\levelstartat3}{\listlevel\levelnfc4}\listid7}}` +
		`{\*\listoverridetable{\listoverride\listid7\ls1}}` +
		`\pard\ls1 a\par\pard\ls1\ilvl1 b\par\pard\ls1 c\par\pard between\par\pard\ls1 d\par\pard` +
		`\trowd\intbl one\par two\cell three\cell\row\pard{\*\pn\pnlvlblt}e\par}`))
	html := `<ol start="3"><li>a<ol type="a" start="1"><li>b</li></ol></li><li>c</li></ol><p>between</p><ol start="5"><li>d</li></ol>` +
		`<table><tr><td><p>one</p><p>two</p></td><td>three</td></tr></table><ul><li>e</li></ul></div>`
	text := "3. a\r\n  a. b\r\n4. c\r\nbetween\r\n5. d\r\none two\tthree\r\n\u2022 e"
	if !strings.HasSuffix(r.HTML, html) || r.Text != text || r.Defects != nil {
		t.Errorf("%s\n%q\n%s", r.HTML, r.Text, codes(r.Defects))
	}
}

func TestCappedDefectListSaysSo(t *testing.T) {
	bad := []byte(`{\rtf1\ansi\fromtext ` + strings.Repeat(`\'zz`, 1000) + `}`)
	text, _ := Deencapsulate(bad)
	page, _ := ToHTML(bad)
	for _, list := range [][]item.Defect{text.Defects, page.Defects} {
		if len(list) != 257 || list[256].Code != item.DefectLimitExceeded {
			t.Errorf("%d defects, last %v", len(list), list[len(list)-1])
		}
	}
}
