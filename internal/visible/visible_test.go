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

// Spellings that scripts use stay, joiners at the end of a word included.
func TestLineKeepsSpellings(t *testing.T) {
	for name, s := range map[string]string{
		"Malayalam chillu":     "\u0d05\u0d35\u0d28\u0d4d\u200d \u0d35",
		"Malayalam at the end": "\u0d05\u0d35\u0d28\u0d4d\u200d",
		"Bengali khanda ta":    "\u09b9\u09a0\u09a4\u09cd\u200d \u0995",
		"Persian after Latin":  "PDF\u200c\u0647\u0627",
		"Persian after digits": "2020\u200c\u0647\u0627",
		"Mongolian":            "\u182e\u1823\u1829\u180e\u1820",
		"emoji":                "\U0001f468\u200d\U0001f469 \u2764\ufe0f\u200d\U0001f525 \U0001f3f4\U000e0067\U000e0062\U000e0073\U000e0063\U000e0074\U000e007f",
	} {
		if got := Line(s); got != s {
			t.Errorf("%s: %+q became %+q", name, s, got)
		}
	}
}

// What would hide a difference or push text past a cut does not stay.
func TestLineRemovesDisguises(t *testing.T) {
	for s, want := range map[string]string{
		"Pay\u200cPal":                         "Pay Pal",
		"a\u0301\u200db":                       "a\u0301 b",
		"Pay \u200c\u0647":                     "Pay  \u0647",
		"a\u180eb":                             "a b",
		"\u182e\u180eb":                        "\u182e b",
		"Pay\u200bPal\u200e\u200f":             "Pay Pal  ",
		"Pay\u17b4\u17b5Pal":                   "PayPal",
		"Pay\U000e0080\U000e01f0\U000e0fffPal": "PayPal",
		"\u00e9" + strings.Repeat("\u200d", 50) + "\u00e9":       "\u00e9\u200d\u00e9",
		"\u00e9" + strings.Repeat("\u200d\ufe0f", 50) + "\u00e9": "\u00e9\u200d\u00e9",
		"\U0001f3f4" + strings.Repeat("\U000e0061", 50):          "\U0001f3f4" + strings.Repeat("\U000e0061", 8),
	} {
		if got := Line(s); got != want {
			t.Errorf("Line(%+q) = %+q, want %+q", s, got, want)
		}
	}
}
