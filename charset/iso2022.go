package charset

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onehtml/encoding"
)

// The character sets the ISO-2022 and HZ escapes designate.
type set uint8

const (
	setASCII set = iota
	setRoman
	setKana
	setJIS0208
	setJIS0212
	setGB
	setKSC
	setLatin1
	setGreek
	setPlane2
)

// A double-byte set is decoded through the EUC form of it.
var (
	eucJP, _ = encoding.Lookup("euc-jp")
	eucKR, _ = encoding.Lookup("euc-kr")
	gbk, _   = encoding.Lookup("gbk")
	greek, _ = encoding.Lookup("iso-8859-7")
)

func (c set) double() bool {
	return c == setJIS0208 || c == setJIS0212 || c == setGB || c == setKSC || c == setPlane2
}

func (c set) table() encoding.Encoding {
	switch c {
	case setGB:
		return gbk
	case setKSC:
		return eucKR
	}
	return eucJP
}

// run gathers the EUC form of a stretch of one double-byte set, so that it is
// decoded in one call.
type run struct {
	out   strings.Builder
	euc   []byte
	set   set
	start int // where the first pair stands in the input
	next  int // where the next one does if nothing lies between
	s     *issues
}

func (r *run) pair(c set, at int, a, b byte) {
	// The offset of an issue is worked out from start, so a run holds only pairs
	// that follow each other.
	if len(r.euc) > 0 && (r.set != c || at != r.next) {
		r.flush()
	}
	if len(r.euc) == 0 {
		r.set, r.start = c, at
	}
	r.next = at + 2
	if c == setJIS0212 {
		r.euc = append(r.euc, 0x8F)
	}
	r.euc = append(r.euc, a|0x80, b|0x80)
}

func (r *run) flush() {
	if len(r.euc) > 0 {
		var found issues
		r.out.WriteString(decodeWeb(r.set.table(), r.euc, 0, &found, InvalidISO2022))
		for _, i := range found.list {
			// A pair of JIS X 0212 is three bytes in EUC and two in the input.
			width := 2
			if r.set == setJIS0212 {
				width = 3
			}
			r.s.add(i.Kind, r.start+i.Offset/width*2)
		}
		r.euc = r.euc[:0]
	}
}

func (r *run) rune(c rune) {
	r.flush()
	r.out.WriteRune(c)
}

func (r *run) bad(at int) {
	r.s.add(InvalidISO2022, at)
	r.rune(utf8.RuneError)
}

var escapes = []struct {
	seq string
	set set
}{
	{"(B", setASCII}, {"(J", setRoman}, {"(I", setKana}, {"$@", setJIS0208}, {"$B", setJIS0208},
	{"$(@", setJIS0208}, {"$(B", setJIS0208}, {"$(D", setJIS0212}, {"$A", setGB}, {"$(C", setKSC},
	{"$(O", setJIS0208}, {"$(Q", setJIS0208}, {"$(P", setPlane2},
}

// inRepertoire reports whether the label of a variant includes a set.
func inRepertoire(page int, c set, seq string) bool {
	if c == setASCII {
		return true
	}
	if page == 50225 {
		return c == setKSC
	}
	switch {
	case c == setRoman || seq == "$@" || seq == "$B":
		return true
	case page == -1:
		return c == setJIS0212
	case page == -2:
		return c == setJIS0212 || c == setGB || c == setKSC || c == setLatin1 || c == setGreek
	case page == -3:
		return c == setPlane2 || seq == "$(O" || seq == "$(Q"
	case page == 50221 || page == 50222:
		return c == setKana
	}
	return false
}

func decodeISO2022(page int, b []byte, s *issues) string {
	r := run{s: s}
	r.out.Grow(len(b))
	g0, g2 := setASCII, setASCII
	shifted := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		cur := g0
		if shifted {
			if page == 50225 {
				cur = setKSC
			} else {
				cur = setKana
			}
		}
		switch {
		case c == 0x1B:
			rest := b[i+1:]
			switch {
			case page == 50225 && bytes.HasPrefix(rest, []byte("$)C")):
				i += 3
				continue
			case len(rest) >= 2 && rest[0] == '.' && (rest[1] == 'A' || rest[1] == 'F'):
				g2 = setLatin1
				if rest[1] == 'F' {
					g2 = setGreek
				}
				if page != -2 {
					s.add(AmbiguousISO2022Repertoire, i)
				}
				i += 2
				continue
			case len(rest) >= 2 && rest[0] == 'N' && g2 != setASCII && rest[1] >= 0x20 && rest[1] < 0x80:
				high := []byte{rest[1] | 0x80}
				if g2 == setLatin1 {
					r.rune(rune(high[0]))
				} else {
					r.flush()
					r.out.WriteString(decodeWeb(greek, high, i, s, InvalidISO2022))
				}
				i += 2
				continue
			}
			known := false
			for _, e := range escapes {
				if len(rest) >= len(e.seq) && string(rest[:len(e.seq)]) == e.seq {
					if !inRepertoire(page, e.set, e.seq) {
						s.add(AmbiguousISO2022Repertoire, i)
					}
					g0, known = e.set, true
					i += len(e.seq)
					break
				}
			}
			if !known {
				r.bad(i)
			}
		case c == 0x0E || c == 0x0F:
			if page != 50222 && page != 50225 {
				r.bad(i)
				continue
			}
			shifted = c == 0x0E
		case c == '\r' || c == '\n':
			g0, shifted = setASCII, false
			r.rune(rune(c))
		case c >= 0x80:
			r.bad(i)
		case c <= 0x20 || c == 0x7F:
			r.rune(rune(c))
		case cur.double():
			if i+1 >= len(b) || b[i+1] <= 0x20 || b[i+1] >= 0x7F {
				r.bad(i)
				continue
			}
			if cur == setPlane2 {
				s.add(UnsupportedCharacterSet, i)
				r.rune(utf8.RuneError)
			} else {
				r.pair(cur, i, c, b[i+1])
			}
			i++
		case cur == setKana:
			if c > 0x5F {
				r.bad(i)
				continue
			}
			r.rune(0xFF40 + rune(c))
		default:
			r.rune(rune(c))
		}
	}
	r.flush()
	return r.out.String()
}

func decodeHZ(b []byte, s *issues) string {
	r := run{s: s}
	r.out.Grow(len(b))
	gb := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		var next byte
		if i+1 < len(b) {
			next = b[i+1]
		}
		switch {
		case c >= 0x80:
			r.bad(i)
		case c == '\r' || c == '\n':
			gb = false
			r.rune(rune(c))
		case gb && c == '~' && next == '}':
			gb = false
			i++
		case gb && c > 0x20 && c < 0x7F:
			if next <= 0x20 || next >= 0x7F {
				r.bad(i)
				continue
			}
			r.pair(setGB, i, c, next)
			i++
		case c != '~':
			r.rune(rune(c))
		case next == '{':
			gb = true
			i++
		case next == '~':
			r.rune('~')
			i++
		case next == '\n':
			i++
		case next == '\r' && i+2 < len(b) && b[i+2] == '\n':
			i += 2
		default:
			r.bad(i)
		}
	}
	r.flush()
	return r.out.String()
}

// eucPair returns the two bytes of r in an EUC table, without their high bits.
func eucPair(w encoding.Encoding, r rune) (a, b byte, ok bool) {
	enc := w.Encode(string(r))
	if len(enc) != 2 || enc[0] < 0xA1 || enc[1] < 0xA1 {
		return 0, 0, false
	}
	return enc[0] & 0x7F, enc[1] & 0x7F, true
}

func encodeISO2022(page int, text string, s *issues) []byte {
	var out []byte
	if page == 50225 {
		out = append(out, "\x1b$)C"...)
		shifted := false
		for i, r := range text {
			a, b, ok := byte(0), byte(0), false
			if r >= 0x80 {
				a, b, ok = eucPair(eucKR, r)
				if !ok {
					s.add(Unencodable, i)
					r = '?'
				}
			}
			if ok != shifted {
				shifted = ok
				if ok {
					out = append(out, 0x0E)
				} else {
					out = append(out, 0x0F)
				}
			}
			if ok {
				out = append(out, a, b)
			} else {
				out = append(out, byte(r))
			}
		}
		if shifted {
			out = append(out, 0x0F)
		}
		return out
	}
	cur := "(B"
	switchTo := func(seq string) {
		if cur != seq {
			cur = seq
			out = append(append(out, 0x1B), seq...)
		}
	}
	for i, r := range text {
		if r < 0x80 && r != 0x1B && r != 0x0E && r != 0x0F {
			switchTo("(B")
			out = append(out, byte(r))
			continue
		}
		if r >= 0xFF61 && r <= 0xFF9F && (page == 50221 || page == 50222) {
			switchTo("(I")
			out = append(out, byte(r-0xFF40))
			continue
		}
		if r >= 0x80 {
			if a, b, ok := eucPair(eucJP, r); ok {
				switchTo("$B")
				out = append(out, a, b)
				continue
			}
		}
		s.add(Unencodable, i)
		switchTo("(B")
		out = append(out, '?')
	}
	switchTo("(B")
	return out
}

func encodeHZ(text string, s *issues) []byte {
	var out []byte
	gb := false
	for i, r := range text {
		a, b, ok := byte(0), byte(0), false
		if r >= 0x80 {
			a, b, ok = eucPair(gbk, r)
			if !ok {
				s.add(Unencodable, i)
				r = '?'
			}
		}
		if ok != gb {
			gb = ok
			if ok {
				out = append(out, "~{"...)
			} else {
				out = append(out, "~}"...)
			}
		}
		switch {
		case ok:
			out = append(out, a, b)
		case r == '~':
			out = append(out, "~~"...)
		default:
			out = append(out, byte(r))
		}
	}
	if gb {
		out = append(out, "~}"...)
	}
	return out
}
