package display

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
)

// slowest is the longest a hostile input may take. The bound is there to catch
// quadratic work, so WebAssembly, several times slower than native code, gets
// more of it.
func slowest() time.Duration {
	if runtime.GOARCH == "wasm" {
		return 30 * time.Second
	}
	return 5 * time.Second
}

// Each input would cost quadratic time or unbounded output without a limit.
func TestHostileSize(t *testing.T) {
	rep := strings.Repeat
	cases := map[string]string{
		"deep":                "<p>KEEP</p>" + rep("<div>", 100_000) + "x",
		"formatting":          "<p>KEEP</p>" + rep("<b><i>", 100_000),
		"copied attribute":    "<p>KEEP</p><font title='" + rep("t", 2_000_000) + "'>" + rep("<p>x", 100_000),
		"copied style":        "<p>KEEP</p><font style='" + rep("color:red;", 100_000) + "'>" + rep("<p>x", 100_000),
		"copied attributes":   "<p>KEEP</p><b " + attributeRun(3000) + ">" + rep("<p>x</p>", 50_000),
		"selectors":           "<style>" + rep("a,", 500_000) + "b{color:red}</style><p>KEEP</p>",
		"rules":               "<style>" + rep("a{color:red}", 80_000) + "</style><p>KEEP</p>",
		"braces":              "<style>" + rep("a{", 400_000) + "</style><p>KEEP</p>",
		"functions":           "<p>KEEP</p><div style='width:" + rep("calc(", 100_000) + "'>t</div>",
		"srcset":              "<p>KEEP</p><img srcset='" + rep("x ", 1_000_000) + "'>",
		"srcset descriptors":  "<p>KEEP</p><img srcset='x " + rep("(", 1_000_000) + "'>",
		"comments":            "<p>KEEP</p>" + rep("<!--x-->", 500_000),
		"less than":           "<p>KEEP</p>" + rep("<", 1_000_000),
		"attributes":          "<p>KEEP</p><p " + attributeRun(100_000) + ">x",
		"unclosed foster":     "<p>KEEP</p>" + rep("<table><tr><td>", 50_000),
		"misnested anchors":   "<p>KEEP</p>" + rep("<a><div>", 50_000),
		"many dropped":        "<p>KEEP</p>" + rep("<svg><g>", 200_000),
		"adoption with lists": "<p>KEEP</p>" + rep("<li><button><div><li></div></button></li>", 20_000),
	}
	for name, html := range cases {
		start := time.Now()
		r := Sanitize(html, AllowRemoteContent())
		if d := time.Since(start); d > slowest() {
			t.Errorf("%s: %v", name, d)
		}
		if len(r.HTML) > 70<<20 {
			t.Errorf("%s: %d bytes of output", name, len(r.HTML))
		}
		if name != "deep" && name != "formatting" && !strings.Contains(r.HTML, "KEEP") {
			t.Errorf("%s: the text before the hostile part is gone", name)
		}
		if testing.Verbose() {
			t.Logf("%s: %v, %d in, %d out, truncated %v", name, time.Since(start), len(html), len(r.HTML), r.Truncated)
		}
	}
}

func attributeRun(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("a")
		b.WriteString(strings.Repeat("b", i%7))
		for j := i; j > 0; j /= 10 {
			b.WriteByte(byte('0' + j%10))
		}
		b.WriteString(" ")
	}
	return b.String()
}

func TestHostileText(t *testing.T) {
	rep := strings.Repeat
	for name, text := range map[string]string{
		"brackets": "http://x/" + rep(")", 2_000_000),
		"quotes":   rep(">", 2_000_000),
		"lines":    rep("a\n", 2_000_000),
		"links":    rep("http://x ", 200_000),
	} {
		m, err := eml.Parse([]byte("Content-Type: text/plain; format=flowed\r\n\r\n" + text))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		v, err := Render(m)
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > slowest() {
			t.Errorf("%s: %v", name, d)
		}
		if testing.Verbose() {
			t.Logf("%s: %v, %d out", name, time.Since(start), len(v.HTML))
		}
	}
	long := []Paragraph{{QuoteDepth: 1 << 20, Text: rep("word ", 100_000)}}
	if out := EncodeFlowed(long, 40, true); len(out) > 20<<20 {
		t.Errorf("flowed: %d bytes", len(out))
	}
	start := time.Now()
	EncodeFlowed([]Paragraph{{Text: rep("a ", 1_000_000)}}, 0, false)
	if d := time.Since(start); d > slowest() {
		t.Errorf("flowed: %v", d)
	}
}
