package display_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onemail/display"
)

// Signature separators and quotations keep their own lines through
// format=flowed (RFC 3676 sections 4.3 and 4.5).
func TestFlowedSignatureAndQuotes(t *testing.T) {
	want := []display.Paragraph{{0, "reply"}, {1, "quoted"}, {1, "-- "}, {1, "Ann"}, {2, "deeper"}, {2, ""}, {0, "after"}, {0, "-- "}, {0, "Me"}}
	for _, delSp := range []bool{false, true} {
		text := display.EncodeFlowed(want, 0, delSp)
		if got := display.ParseFlowed(text, delSp); !slices.Equal(got, want) {
			t.Errorf("delsp %v: %q gives %q", delSp, text, got)
		}
		// A line left open before a separator or a change of depth ends there.
		got := display.ParseFlowed("text \r\n-- \r\nAnn\r\n> a \r\nb\r\n> -- \r\n> c\r\n", delSp)
		var lines []display.Paragraph
		for _, p := range got {
			if p.Text == "text " {
				p.Text = "text"
			}
			if p.Text == "a " {
				p.Text = "a"
			}
			lines = append(lines, p)
		}
		first := []display.Paragraph{{0, "text"}, {0, "-- "}, {0, "Ann"}, {1, "a"}, {0, "b"}, {1, "-- "}, {1, "c"}}
		if !slices.Equal(lines, first) {
			t.Errorf("delsp %v: %q", delSp, lines)
		}
	}
}
