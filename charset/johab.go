package charset

import (
	"strings"
	"unicode/utf8"
)

// Johab (KS X 1001 annex 3) composes a Hangul syllable from three five-bit
// fields, and holds the symbols and Hanja of KS X 1001 row by row.
var (
	johabMedial = [32]int{3: 1, 4: 2, 5: 3, 6: 4, 7: 5, 10: 6, 11: 7, 12: 8, 13: 9, 14: 10, 15: 11,
		18: 12, 19: 13, 20: 14, 21: 15, 22: 16, 23: 17, 26: 18, 27: 19, 28: 20, 29: 21}
	// leadJamo are the compatibility jamo of the initial consonants.
	leadJamo = []rune("ㄱㄲㄴㄷㄸㄹㅁㅂㅃㅅㅆㅇㅈㅉㅊㅋㅌㅍㅎ")
	// tailJamo are those of the final consonants; the absent final is the
	// ideographic space when nothing else is there either.
	tailJamo = []rune("\u3000ㄱㄲㄳㄴㄵㄶㄷㄹㄺㄻㄼㄽㄾㄿㅀㅁㅂㅄㅅㅆㅇㅈㅊㅋㅌㅍㅎ")
)

func johabHangul(code int) rune {
	lead, medial, final := code>>10&31-1, johabMedial[code>>5&31], code&31
	// 1 is the filler of each field: tail counts from 0, the absent final.
	var tail int
	switch {
	case final >= 1 && final <= 17:
		tail = final - 1
	case final >= 19 && final <= 29:
		tail = final - 2
	default:
		return utf8.RuneError
	}
	filler := code>>5&31 == 2
	switch {
	case lead >= 1 && lead <= 19 && medial > 0:
		return rune(0xAC00 + ((lead-1)*21+medial-1)*28 + tail)
	case lead >= 1 && lead <= 19 && filler && tail == 0:
		return leadJamo[lead-1]
	case lead == 0 && filler:
		return tailJamo[tail]
	case lead == 0 && medial > 0 && tail == 0:
		return rune(0x314F + medial - 1)
	}
	return utf8.RuneError
}

func decodeJohab(b []byte, s *issues) string {
	r := run{s: s}
	var out strings.Builder
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c < 0x80 {
			out.WriteByte(c)
			continue
		}
		ch := utf8.RuneError
		if i+1 < len(b) {
			t := b[i+1]
			switch {
			case c >= 0x84 && c <= 0xD3 && t >= 0x41:
				ch = johabHangul(int(c)<<8 | int(t))
			case (c >= 0xD9 && c <= 0xDE || c >= 0xE0 && c <= 0xF9) && (t >= 0x31 && t <= 0x7E || t >= 0x91 && t <= 0xFE):
				cell := int(t) - 0x31
				if t >= 0x91 {
					cell = int(t) - 0x43
				}
				row := 2 * (int(c) - 0xD9)
				if c >= 0xE0 {
					row = 2*(int(c)-0xE0) + 41
				}
				if cell >= 94 {
					row, cell = row+1, cell-94
				}
				r.out.Reset()
				r.pair(setKSC, i, byte(0x21+row), byte(0x21+cell))
				r.flush()
				if d, n := utf8.DecodeRuneInString(r.out.String()); n == r.out.Len() {
					ch = d
				}
			}
		}
		if ch == utf8.RuneError {
			s.add(InvalidBytes, i)
		} else {
			i++
		}
		out.WriteRune(ch)
	}
	return out.String()
}

// johabCode returns the two-byte Johab form of r.
func johabCode(r rune) (lead, trail byte, ok bool) {
	if r >= 0xAC00 && r <= 0xD7A3 {
		n := int(r - 0xAC00)
		medial, tail := n/28%21+1, n%28
		var m int
		for v, i := range johabMedial {
			if i == medial {
				m = v
			}
		}
		if tail >= 17 {
			tail++
		}
		code := 0x8000 | (n/588+2)<<10 | m<<5 | (tail + 1)
		return byte(code >> 8), byte(code), true
	}
	a, b, ok := eucPair(eucKR, r)
	if !ok {
		return 0, 0, false
	}
	row, cell := int(a)-0x21, int(b)-0x21
	var base int
	switch {
	case row < 12:
		base = 0xD9 + row/2
	case row >= 41 && row < 93:
		base, row = 0xE0+(row-41)/2, row-41
	default:
		return 0, 0, false
	}
	cell += row % 2 * 94
	t := cell + 0x31
	if t > 0x7E {
		t = cell + 0x43
	}
	return byte(base), byte(t), true
}

func encodeJohab(text string, s *issues) []byte {
	var out []byte
	for i, r := range text {
		if r < 0x80 {
			out = append(out, byte(r))
		} else if a, b, ok := johabCode(r); ok {
			out = append(out, a, b)
		} else {
			s.add(Unencodable, i)
			out = append(out, '?')
		}
	}
	return out
}
