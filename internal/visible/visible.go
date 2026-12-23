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

// maxTags is the most tag characters kept after a black flag.
const maxTags = 8

// following is the character after the one s starts with, or utf8.RuneError.
func following(s string) rune {
	_, size := utf8.DecodeRuneInString(s)
	next, _ := utf8.DecodeRuneInString(s[size:])
	return next
}

// joins says whether the joiner or non-joiner j has a use between last and
// next.
func joins(last, j, next rune) bool {
	switch {
	case virama(last):
		// Also at the end of a word: the older spelling of Malayalam chillu
		// letters and Bengali khanda ta (Unicode, sections 12.2 and 12.9).
		return true
	case j == 0x200C && unicode.Is(unicode.Arabic, next) && unicode.IsLetter(next):
		// Persian writes its endings on Latin words and numbers this way.
		return last >= 0x80 || unicode.IsLetter(last) || unicode.IsDigit(last)
	}
	return last >= 0x80 && next >= 0x80 && next != utf8.RuneError && !unicode.IsSpace(next)
}

// virama says whether r is the sign that takes the vowel from a consonant in
// one of the scripts of India or Sri Lanka.
func virama(r rune) bool {
	switch r {
	case 0x094D, 0x09CD, 0x0A4D, 0x0ACD, 0x0B4D, 0x0BCD, 0x0C4D, 0x0CCD, 0x0D4D, 0x0DCA:
		return true
	}
	return false
}

// Line returns s for one line: controls, direction embeddings, overrides and
// isolates and characters that take room but show nothing become spaces, other
// characters that show nothing are removed, and a character keeps at most
// four combining marks. Joiners, the Mongolian vowel separator, variation
// selectors and flag tags stay where scripts and emoji need them.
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
	marks, tags := 0, 0
	for at, r := range s[i:] {
		switch {
		case r == 0x180E && unicode.Is(unicode.Mongolian, last) && unicode.Is(unicode.Mongolian, following(s[i+at:])):
			// It sets off a last vowel inside a Mongolian word.
		case r < 0x20, r >= 0x7F && r <= 0x9F, r >= 0xFDD0 && r <= 0xFDEF, r&0xFFFE == 0xFFFE, r == utf8.RuneError,
			r == 0x061C, r == 0x115F, r == 0x1160, r == 0x180E, r == 0x200B, r == 0x200E, r == 0x200F,
			r >= 0x2028 && r <= 0x202E, r >= 0x2060 && r <= 0x206F, r == 0x3164, r == 0xFEFF, r == 0xFFA0,
			r >= 0xFFF0 && r <= 0xFFFB:
			r = ' '
		case r == 0x200C || r == 0x200D:
			// Persian, Indic scripts and emoji join with these; between
			// ASCII letters they only hide a difference. No text has two in a
			// row.
			if last == 0x200C || last == 0x200D {
				continue
			}
			if !joins(last, r, following(s[i+at:])) {
				r = ' '
			}
		case r == 0x00AD, r == 0x034F, r >= 0x1BCA0 && r <= 0x1BCA3, r >= 0x1D173 && r <= 0x1D17A:
			continue
		case r >= 0xE0000 && r <= 0xE007F:
			// Tags spell the regions of the black flag emoji (UTS 51).
			if last == 0x1F3F4 {
				tags = 0
			} else if last < 0xE0020 || last > 0xE007E {
				continue
			}
			// A region takes few tags, and then the one that ends them.
			if tags++; tags > maxTags {
				continue
			}
		case unicode.Is(unicode.Variation_Selector, r):
			if last == ' ' || last == 0x200C || last == 0x200D || unicode.Is(unicode.Variation_Selector, last) || last < 0x80 && unicode.IsLetter(last) {
				continue
			}
		case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
			// The rest of the characters that show nothing.
			continue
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
