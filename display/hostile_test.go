package display

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/scaling"
)

// Each input would cost quadratic time or unbounded output without a limit.
func TestHostileSize(t *testing.T) {
	for name := range hostileHTML(scaling.Factor) {
		scaling.Check(t, name, func(divisor int) {
			html := hostileHTML(divisor)[name]()
			r := Sanitize(html, AllowRemoteContent())
			if len(r.HTML) > 70<<20 {
				t.Errorf("%s: %d bytes of output", name, len(r.HTML))
			}
			if name != "deep" && name != "formatting" && !strings.Contains(r.HTML, "KEEP") {
				t.Errorf("%s: the text before the hostile part is gone", name)
			}
			if testing.Verbose() {
				t.Logf("%s: %d in, %d out, truncated %v", name, len(html), len(r.HTML), r.Truncated)
			}
		})
	}
}

// hostileHTML is the inputs, their repeated parts divided by the divisor.
func hostileHTML(divisor int) map[string]func() string {
	rep := func(s string, n int) string { return strings.Repeat(s, n/divisor) }
	return map[string]func() string{
		"deep":             func() string { return "<p>KEEP</p>" + rep("<div>", 100_000) + "x" },
		"formatting":       func() string { return "<p>KEEP</p>" + rep("<b><i>", 100_000) },
		"copied attribute": func() string { return "<p>KEEP</p><font title='" + rep("t", 2_000_000) + "'>" + rep("<p>x", 100_000) },
		"copied style": func() string {
			return "<p>KEEP</p><font style='" + rep("color:red;", 100_000) + "'>" + rep("<p>x", 100_000)
		},
		"copied attributes":   func() string { return "<p>KEEP</p><b " + attributeRun(3000/divisor) + ">" + rep("<p>x</p>", 50_000) },
		"selectors":           func() string { return "<style>" + rep("a,", 500_000) + "b{color:red}</style><p>KEEP</p>" },
		"rules":               func() string { return "<style>" + rep("a{color:red}", 80_000) + "</style><p>KEEP</p>" },
		"braces":              func() string { return "<style>" + rep("a{", 400_000) + "</style><p>KEEP</p>" },
		"functions":           func() string { return "<p>KEEP</p><div style='width:" + rep("calc(", 100_000) + "'>t</div>" },
		"srcset":              func() string { return "<p>KEEP</p><img srcset='" + rep("x ", 1_000_000) + "'>" },
		"srcset descriptors":  func() string { return "<p>KEEP</p><img srcset='x " + rep("(", 1_000_000) + "'>" },
		"comments":            func() string { return "<p>KEEP</p>" + rep("<!--x-->", 500_000) },
		"less than":           func() string { return "<p>KEEP</p>" + rep("<", 1_000_000) },
		"attributes":          func() string { return "<p>KEEP</p><p " + attributeRun(100_000/divisor) + ">x" },
		"unclosed foster":     func() string { return "<p>KEEP</p>" + rep("<table><tr><td>", 50_000) },
		"misnested anchors":   func() string { return "<p>KEEP</p>" + rep("<a><div>", 50_000) },
		"many dropped":        func() string { return "<p>KEEP</p>" + rep("<svg><g>", 200_000) },
		"adoption with lists": func() string { return "<p>KEEP</p>" + rep("<li><button><div><li></div></button></li>", 20_000) },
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
	for name, text := range map[string]func(d int) string{
		"brackets": func(d int) string { return "http://x/" + rep(")", 2_000_000/d) },
		"quotes":   func(d int) string { return rep(">", 2_000_000/d) },
		"lines":    func(d int) string { return rep("a\n", 2_000_000/d) },
		"links":    func(d int) string { return rep("http://x ", 200_000/d) },
	} {
		scaling.Check(t, name, func(d int) {
			m, err := eml.Parse([]byte("Content-Type: text/plain; format=flowed\r\n\r\n" + text(d)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Render(m); err != nil {
				t.Fatal(err)
			}
		})
	}
	if out := EncodeFlowed([]Paragraph{{QuoteDepth: 1 << 20, Text: rep("word ", 100_000)}}, 40, true); len(out) > 20<<20 {
		t.Errorf("flowed: %d bytes", len(out))
	}
	scaling.Check(t, "flowed", func(d int) {
		EncodeFlowed([]Paragraph{{Text: rep("a ", 1_000_000/d)}}, 0, false)
	})
}
