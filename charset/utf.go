package charset

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func decodeUTF16(b []byte, big bool, s *issues) string {
	var out strings.Builder
	out.Grow(len(b) / 2)
	unit := func(i int) rune {
		if big {
			return rune(b[i])<<8 | rune(b[i+1])
		}
		return rune(b[i+1])<<8 | rune(b[i])
	}
	i := 0
	for ; i+1 < len(b); i += 2 {
		r := unit(i)
		if utf16.IsSurrogate(r) {
			pair := utf8.RuneError
			if i+3 < len(b) {
				pair = utf16.DecodeRune(r, unit(i+2))
			}
			if pair == utf8.RuneError {
				s.add(InvalidBytes, i)
			} else {
				i += 2
			}
			r = pair
		}
		out.WriteRune(r)
	}
	if i < len(b) {
		s.add(InvalidBytes, i)
		out.WriteRune(utf8.RuneError)
	}
	return out.String()
}

func encodeUTF16(text string, big bool) []byte {
	out := make([]byte, 0, 2*len(text))
	put := func(u uint16) {
		if big {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	for _, r := range text {
		if r > 0xFFFF {
			high, low := utf16.EncodeRune(r)
			put(uint16(high))
			put(uint16(low))
			continue
		}
		put(uint16(r))
	}
	return out
}

func decodeUTF32(b []byte, big bool, s *issues) string {
	var out strings.Builder
	i := 0
	for ; i+3 < len(b); i += 4 {
		var u uint32
		if big {
			u = uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
		} else {
			u = uint32(b[i+3])<<24 | uint32(b[i+2])<<16 | uint32(b[i+1])<<8 | uint32(b[i])
		}
		if u > utf8.MaxRune || !utf8.ValidRune(rune(u)) {
			s.add(InvalidBytes, i)
			u = uint32(utf8.RuneError)
		}
		out.WriteRune(rune(u))
	}
	if i < len(b) {
		s.add(InvalidBytes, i)
		out.WriteRune(utf8.RuneError)
	}
	return out.String()
}

func encodeUTF32(text string, big bool) []byte {
	out := make([]byte, 0, 4*len(text))
	for _, r := range text {
		if big {
			out = append(out, 0, byte(r>>16), byte(r>>8), byte(r))
		} else {
			out = append(out, byte(r), byte(r>>8), byte(r>>16), 0)
		}
	}
	return out
}

// The two base64 alphabets of UTF-7 (RFC 2152) and modified UTF-7 (RFC 3501
// section 5.1.3), which uses "," for "/".
var (
	utf7Base64     = base64.RawStdEncoding
	modifiedBase64 = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,").WithPadding(base64.NoPadding)
)

func sextet(c byte, slash byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+':
		return 62
	case c == slash:
		return 63
	}
	return -1
}

// decodeRun decodes the base64 run at the start of b into UTF-16 units and
// returns how many bytes it took and whether it was well formed.
func decodeRun(b []byte, slash byte, out *strings.Builder) (n int, ok bool) {
	var bits uint32
	var count int
	var high rune
	ok = true
	for n < len(b) {
		v := sextet(b[n], slash)
		if v < 0 {
			break
		}
		n++
		bits = bits<<6 | uint32(v)
		if count += 6; count < 16 {
			continue
		}
		count -= 16
		r := rune(bits >> count & 0xFFFF)
		switch {
		case high != 0:
			if pair := utf16.DecodeRune(high, r); pair != utf8.RuneError {
				out.WriteRune(pair)
				high = 0
				continue
			}
			ok = false
			out.WriteRune(utf8.RuneError)
			high = 0
			fallthrough
		default:
			if r >= 0xD800 && r < 0xDC00 {
				high = r
				continue
			}
			if utf16.IsSurrogate(r) {
				ok = false
				r = utf8.RuneError
			}
			out.WriteRune(r)
		}
	}
	if high != 0 {
		ok = false
		out.WriteRune(utf8.RuneError)
	}
	if n == 0 || count >= 6 || bits&(1<<count-1) != 0 {
		ok = false
	}
	return n, ok
}

func decodeUTF7(b []byte, s *issues) string {
	var out strings.Builder
	out.Grow(len(b))
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c >= 0x80:
			s.add(InvalidUTF7, i)
			out.WriteRune(utf8.RuneError)
		case c != '+':
			out.WriteByte(c)
		case i+1 < len(b) && b[i+1] == '-':
			out.WriteByte('+')
			i++
		default:
			n, ok := decodeRun(b[i+1:], '/', &out)
			if !ok {
				s.add(InvalidUTF7, i)
				if n == 0 {
					out.WriteRune(utf8.RuneError)
				}
			}
			i += n
			if i+1 < len(b) && b[i+1] == '-' {
				i++
			}
		}
	}
	return out.String()
}

func utf7Direct(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' ||
		r < 0x80 && strings.IndexByte("'(),-./:? \t\r\n", byte(r)) >= 0
}

func encodeUTF7(text string) []byte {
	var out []byte
	start := -1 // of the run waiting to be written in base64
	flush := func(end int, next rune) {
		if start < 0 {
			return
		}
		out = append(out, '+')
		out = utf7Base64.AppendEncode(out, encodeUTF16(text[start:end], true))
		if next == '-' || next < 0x80 && next >= 0 && sextet(byte(next), '/') >= 0 {
			out = append(out, '-')
		}
		start = -1
	}
	for i, r := range text {
		switch {
		case utf7Direct(r):
			flush(i, r)
			out = append(out, byte(r))
		case r == '+' && start < 0:
			out = append(out, '+', '-')
		default:
			if start < 0 {
				start = i
			}
		}
	}
	flush(len(text), -1)
	return out
}

// DecodeModifiedUTF7 decodes the modified UTF-7 of IMAP mailbox names
// (RFC 3501 section 5.1.3).
func DecodeModifiedUTF7(b []byte) (string, []Issue) {
	var s issues
	var out strings.Builder
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c < 0x20 || c > 0x7E:
			s.add(InvalidModifiedUTF7, i)
			out.WriteRune(utf8.RuneError)
		case c != '&':
			out.WriteByte(c)
		case i+1 < len(b) && b[i+1] == '-':
			out.WriteByte('&')
			i++
		default:
			start := i
			n, ok := decodeRun(b[i+1:], ',', &out)
			i += n
			if i+1 < len(b) && b[i+1] == '-' {
				i++
			} else {
				ok = false
			}
			if !ok {
				s.add(InvalidModifiedUTF7, start)
			}
		}
	}
	return out.String(), s.list
}

// EncodeModifiedUTF7 writes text in the modified UTF-7 of IMAP mailbox names.
func EncodeModifiedUTF7(text string) []byte {
	var out []byte
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		out = append(out, '&')
		out = modifiedBase64.AppendEncode(out, encodeUTF16(text[start:end], true))
		out = append(out, '-')
		start = -1
	}
	for i, r := range text {
		if r >= 0x20 && r <= 0x7E {
			flush(i)
			out = append(out, byte(r))
			if r == '&' {
				out = append(out, '-')
			}
		} else if start < 0 {
			start = i
		}
	}
	flush(len(text))
	return out
}
