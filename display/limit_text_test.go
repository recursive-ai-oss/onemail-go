package display_test

import (
	"testing"

	"recursiveai.org/go/onemail/display"
)

// Plain text is never longer than the limit, and is marked as cut exactly when
// it is not the whole text.
func TestTextLimitExact(t *testing.T) {
	for _, html := range []string{
		`<p>aaaa bbbb</p><p>cccc</p><ul><li>one</li><li>two</li></ul>`,
		`<blockquote><p>quoted words here</p></blockquote><table><tr><td>a</td><td>b</td></tr></table>`,
		`<p><a href="http://example.com/a">first</a> <a href="http://example.com/b">second</a></p>`,
		"<pre>one\n\n  two</pre>é漢<br>x",
	} {
		for _, style := range []display.LinkStyle{display.LinkStyle(0), display.LinkStyle(1), display.LinkStyle(2)} {
			opts := func(n int) []display.TextOption {
				return []display.TextOption{display.WithLinkStyle(style), display.WithTextLimits(display.Limits{MaxOutput: n})}
			}
			full := display.Text(html, opts(0)...)
			for n := 1; n <= len(full.Text)+2; n++ {
				got := display.Text(html, opts(n)...)
				if len(got.Text) > n || got.Truncated != (got.Text != full.Text) || n >= len(full.Text) && got.Text != full.Text {
					t.Errorf("style %d, limit %d of %d, %q: %q, truncated %v", style, n, len(full.Text), html, got.Text, got.Truncated)
					break
				}
			}
		}
	}
}
