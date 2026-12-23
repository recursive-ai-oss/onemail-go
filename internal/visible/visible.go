// Package visible makes text that a sender chose safe to show on a line of the
// reader's own, such as a subject, a name or a file name.
package visible

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxMarks is the most combining marks kept on one character. Unicode
// Technical Standard 39, section 5.4, names longer runs as a sign of
// disguise; stacked, they are drawn over the lines above and below.
const maxMarks = 4

// Line returns s for one line: controls, direction embeddings, overrides and
// isolates and characters that take room but show nothing become spaces, other
// characters that show nothing are removed, and a character keeps at most
// four combining marks. Joiners, variation selectors and flag tags stay where
// scripts and emoji need them.
func Line(s string) string {
	s = strings.ToValidUTF8(s, " ")
	i := 0
	for i < len(s) && s[i] >= 0x20 && s[i] < 0x7F {
		i++
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:i])
	last, _ := utf8.DecodeLastRuneInString(s[:i]) // the character written last
	marks := 0
	for at, r := range s[i:] {
		switch {
		case r < 0x20, r >= 0x7F && r <= 0x9F, r >= 0xFDD0 && r <= 0xFDEF, r&0xFFFE == 0xFFFE, r == utf8.RuneError,
			r == 0x061C, r == 0x115F, r == 0x1160, r == 0x180E, r == 0x200B, r == 0x200E, r == 0x200F,
			r >= 0x2028 && r <= 0x202E, r >= 0x2060 && r <= 0x206F, r == 0x3164, r == 0xFEFF, r == 0xFFA0,
			r >= 0xFFF0 && r <= 0xFFFB:
			r = ' '
		case r == 0x200C || r == 0x200D:
			// Persian, Indic scripts and emoji join with these; between
			// ASCII letters they only hide a difference.
			next, _ := utf8.DecodeRuneInString(s[i+at+utf8.RuneLen(r):])
			if last < 0x80 || next < 0x80 || next == utf8.RuneError || unicode.IsSpace(next) {
				r = ' '
			}
		case r == 0x00AD, r == 0x034F, r >= 0x1BCA0 && r <= 0x1BCA3, r >= 0x1D173 && r <= 0x1D17A:
			continue
		case r >= 0xE0000 && r <= 0xE007F:
			// Tags spell the regions of the black flag emoji (UTS 51).
			if last != 0x1F3F4 && (last < 0xE0020 || last > 0xE007E) {
				continue
			}
		case unicode.Is(unicode.Variation_Selector, r):
			if last == ' ' || unicode.Is(unicode.Variation_Selector, last) || last < 0x80 && unicode.IsLetter(last) {
				continue
			}
		case unicode.In(r, unicode.Mn, unicode.Me):
			if marks++; marks > maxMarks {
				continue
			}
			b.WriteRune(r)
			last = r
			continue
		}
		if !unicode.Is(unicode.Variation_Selector, r) && r != 0x200D && r != 0x200C {
			marks = 0
		}
		b.WriteRune(r)
		last = r
	}
	return b.String()
}
