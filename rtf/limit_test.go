package rtf_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/rtf"
)

// The text limit keeps exactly that much, the paragraph it stops in included,
// and says so only when something is left out.
func TestMaxTextBytesExact(t *testing.T) {
	for name, data := range map[string]string{
		"paragraphs": `{\rtf1\ansi aaaa\par bbbb\par cccc}`,
		"runs":       `{\rtf1\ansi aa{\b aa}\par bb{\i bb}\par cc\'63c}`,
		"table":      `{\rtf1\ansi\trowd\cellx100\cellx200\intbl aaaa\cell bbbb\cell\row\pard cccc\par}`,
	} {
		full, err := rtf.ToHTML([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= len(full.Text)+2; n++ {
			c, err := rtf.ToHTML([]byte(data), rtf.WithLimits(rtf.Limits{MaxTextBytes: n}))
			if err != nil {
				t.Fatal(err)
			}
			got := strings.TrimRight(c.Text, "\r\n\t")
			cut := slices.ContainsFunc(c.Defects, func(d item.Defect) bool { return d.Code == rtf.DefectContentLimitExceeded })
			// A line break is two bytes and does not fit by half.
			if len(c.Text) > n || len(c.Text) < min(n, len(full.Text))-1 || !strings.HasPrefix(full.Text, got) || cut != (n < len(full.Text)) {
				t.Errorf("%s, %d of %d: %q, cut %v", name, n, len(full.Text), c.Text, cut)
			}
		}
	}
}
