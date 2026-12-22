package charset

import (
	"strings"
	"unicode/utf8"
)

// dosRune returns the character of a byte in a PC code page.
func dosRune(page int, c byte) rune {
	switch {
	case c < 0x80:
		// Code page 864 puts the Arabic percent sign in place of "%".
		if page == 864 && c == '%' {
			return 0x066A
		}
		return rune(c)
	case page == 858:
		// Code page 858 is 850 with the euro sign in place of the dotless i.
		if c == 0xD5 {
			return '\u20AC'
		}
		page = 850
	}
	return rune(dosTables[page][c-0x80])
}

func decodeDOS(page int, b []byte, s *issues) string {
	var out strings.Builder
	out.Grow(len(b))
	for i, c := range b {
		r := dosRune(page, c)
		if r == utf8.RuneError {
			s.add(InvalidBytes, i)
		}
		out.WriteRune(r)
	}
	return out.String()
}

func encodeDOS(page int, text string, s *issues) []byte {
	var high map[rune]byte
	out := make([]byte, 0, len(text))
	for i, r := range text {
		if r < 0x80 && (page != 864 || r != '%') {
			out = append(out, byte(r))
			continue
		}
		if high == nil {
			high = make(map[rune]byte, 130)
			for c := 255; c >= 0x80; c-- {
				high[dosRune(page, byte(c))] = byte(c)
			}
			if page == 864 {
				high[0x066A] = '%'
			}
			delete(high, utf8.RuneError)
		}
		c, ok := high[r]
		if !ok {
			s.add(Unencodable, i)
			c = '?'
		}
		out = append(out, c)
	}
	return out
}
