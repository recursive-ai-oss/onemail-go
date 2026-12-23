package visible

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLine(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain <a@b>", "plain <a@b>"},
		{"a\u202egpj.exe", "a gpj.exe"},
		{"a\u2066b\u2069\u200ec\td\r\n", "a b  c d  "},
		{"Pay\u200dPal\u200c", "Pay Pal "},
		{"Pay\u00adPal\u034f", "PayPal"},
		{"a\u3164\u115fb", "a  b"},
		{"x" + strings.Repeat("\u0301", 90) + "y\u0302", "x" + strings.Repeat("\u0301", 4) + "y\u0302"},
		// What honest text needs stays.
		{"می\u200cخواهم", "می\u200cخواهم"},
		{"👩\u200d💻 ❤\ufe0f 1\ufe0f\u20e3", "👩\u200d💻 ❤\ufe0f 1\ufe0f\u20e3"},
		{"🏴\U000e0067\U000e0062\U000e007f", "🏴\U000e0067\U000e0062\U000e007f"},
		{"a\U000e0067b", "ab"},
		{"Việt Nam שָׁלוֹם", "Việt Nam שָׁלוֹם"},
	} {
		if got := Line(c.in); got != c.want {
			t.Errorf("Line(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Joiners and variation selectors between marks do not start the count again.
func TestMarksAcrossJoiners(t *testing.T) {
	if got := Line("x" + strings.Repeat("\u0301\u200d\ufe0f", 9)); strings.Count(got, "\u0301") != 4 {
		t.Errorf("%+q", got)
	}
}

func FuzzLine(f *testing.F) {
	f.Add("a\u200d\ufe0f\u0301\xff\U000e0067")
	f.Fuzz(func(t *testing.T, s string) {
		got := Line(s)
		if !utf8.ValidString(got) || strings.ContainsAny(got, "\r\n\t\x00\u202e\u2066\u200b") || len(got) > 3*len(s) {
			t.Errorf("Line(%q) = %q", s, got)
		}
	})
}
