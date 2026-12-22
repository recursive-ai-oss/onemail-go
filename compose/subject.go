package compose

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The labels common clients write before a subject, per language. There is no
// specification for them.
var prefixLabels = []string{
	"Re", "Fw", "Fwd", // English
	"AW", "WG", // German
	"SV", "Svar", "VS", "VB", "ATB", // Scandinavian
	"Antw", "Doorst", // Dutch
	"TR", "Ré", "Réf", "Rép", // French
	"RV", "PD", "Reenv", // Spanish
	"ENC", "RES", "Resp", // Portuguese
	"R", "RIF", "Inoltro", // Italian
	"Odp",        // Polish
	"VL",         // Finnish
	"YNT", "ILT", // Turkish
}

// PrefixLabels returns the reply and forward labels that [StripPrefixes]
// removes. Labels in non-Latin scripts are not among them.
func PrefixLabels() []string { return slices.Clone(prefixLabels) }

// StripPrefixes removes every leading reply or forward prefix from a subject: a
// label of [PrefixLabels] in any case, an optional counter in square brackets
// or parentheses, optional blanks and a colon. Control characters and line
// separators become spaces and trailing white space is dropped, so the result
// is safe to write as a header value.
func StripPrefixes(subject string) string {
	s := oneLine(subject)
	for {
		rest, ok := cutPrefix(strings.TrimLeftFunc(s, unicode.IsSpace))
		if !ok {
			return strings.TrimRightFunc(s, unicode.IsSpace)
		}
		s = strings.TrimLeftFunc(rest, unicode.IsSpace)
	}
}

// oneLine replaces what could end a line or hide in one by spaces.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

// cutPrefix removes one prefix.
func cutPrefix(s string) (string, bool) {
	// A label is the run of letters at the start.
	end := 0
	for end < len(s) && end <= 16 {
		r, n := utf8.DecodeRuneInString(s[end:])
		if !unicode.IsLetter(r) {
			break
		}
		end += n
	}
	label := s[:end]
	if !slices.ContainsFunc(prefixLabels, func(l string) bool { return strings.EqualFold(l, label) }) {
		return s, false
	}
	rest := s[end:]
	if rest != "" && (rest[0] == '[' || rest[0] == '(') {
		close := byte(']')
		if rest[0] == '(' {
			close = ')'
		}
		i := 1
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 1 || i == len(rest) || rest[i] != close {
			return s, false
		}
		rest = rest[i+1:]
	}
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	for _, colon := range []string{":", "："} {
		if after, ok := strings.CutPrefix(rest, colon); ok {
			return after, true
		}
	}
	return s, false
}
