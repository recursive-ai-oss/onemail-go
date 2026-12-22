package eml

import (
	"bytes"
	"encoding/base64"
	"slices"
)

// maxRun bounds the lines and runs of blanks held while waiting for their end.
const maxRun = 64 << 10

// transferState decodes a transfer encoding piece by piece.
type transferState struct {
	encoding TransferEncoding
	f        found
	// base is the input offset of the next byte to be consumed.
	base int

	// base64: the sextets of an unfinished group, and whether padding was seen.
	bits   uint32
	count  int
	padded bool

	// uuencode
	begun, ended bool
}

// decode appends the decoding of in to out and returns how much of in it used.
// Unless atEOF, the rest is to be given again with more after it.
func (s *transferState) decode(out, in []byte, atEOF bool) ([]byte, int) {
	var used int
	switch s.encoding {
	case EncodingBase64:
		out, used = s.base64(out, in, atEOF), len(in)
	case EncodingQuotedPrintable:
		out, used = s.quotedPrintable(out, in, atEOF)
	case EncodingUUEncode:
		out, used = s.uuencode(out, in, atEOF)
	default:
		out, used = append(out, in...), len(in)
	}
	s.base += used
	return out, used
}

func (s *transferState) flushGroup(out []byte, at int) []byte {
	switch s.count {
	case 1:
		s.f.add(DefectTruncatedBase64Group, at)
	case 2:
		out = append(out, byte(s.bits>>4))
	case 3:
		out = append(out, byte(s.bits>>10), byte(s.bits>>2))
	}
	s.bits, s.count = 0, 0
	return out
}

func (s *transferState) base64(out, in []byte, atEOF bool) []byte {
	// Bytes before slow are part of a line that is not clean.
	slow := 0
	for i := 0; i < len(in); i++ {
		if i >= slow && s.count == 0 && !s.padded {
			var n int
			if out, n, slow = cleanLine(out, in, i); n > 0 {
				i += n - 1
				continue
			}
		}
		c := in[i]
		v := base64Value(c)
		switch {
		case v >= 0:
			if s.padded {
				s.f.add(DefectMisplacedBase64Padding, s.base+i)
				s.padded = false
			}
			s.bits = s.bits<<6 | uint32(v)
			if s.count++; s.count == 4 {
				out = append(out, byte(s.bits>>16), byte(s.bits>>8), byte(s.bits))
				s.bits, s.count = 0, 0
			}
		case c == '=':
			// Padding ends a group; what follows starts another.
			switch {
			case s.count >= 2:
				out = s.flushGroup(out, s.base+i)
				s.padded = true
			case !s.padded:
				s.f.add(DefectMisplacedBase64Padding, s.base+i)
				s.padded = true
			}
		case !isSpace(c):
			s.f.add(DefectInvalidBase64Character, s.base+i)
		}
	}
	if atEOF && s.count > 0 {
		s.f.add(DefectTruncatedBase64Group, s.base+len(in))
		out = s.flushGroup(out, s.base+len(in))
	}
	return out
}

// cleanLine decodes the line at in[i:] in one step when it is whole groups of
// the alphabet and nothing else, as nearly every line is. n is what it used, 0
// when the line has to be read byte by byte; next is where the line ends.
func cleanLine(out, in []byte, i int) (decoded []byte, n, next int) {
	n = bytes.IndexByte(in[i:], '\n')
	if n < 0 {
		return out, 0, len(in)
	}
	line := bytes.TrimSuffix(in[i:i+n], []byte("\r"))
	next = i + n + 1
	if len(line)%4 != 0 || bytes.IndexByte(line, '=') >= 0 {
		return out, 0, next
	}
	size, have := len(line)/4*3, len(out)
	out = slices.Grow(out, size)
	// The decoder skips a CR inside the line, and then gives less.
	if m, err := base64.StdEncoding.Decode(out[have:have+size], line); err != nil || m != size {
		return out, 0, next
	}
	return out[:have+size], n + 1, next
}

func (s *transferState) quotedPrintable(out, in []byte, atEOF bool) ([]byte, int) {
	i := 0
	for i < len(in) {
		eq := bytes.IndexByte(in[i:], '=')
		if eq < 0 {
			return append(out, in[i:]...), len(in)
		}
		out = append(out, in[i:i+eq]...)
		i += eq
		j := i + 1
		for j < len(in) && j-i < maxRun && (in[j] == ' ' || in[j] == '\t') {
			j++
		}
		// Two more bytes decide between an escape and a line ending.
		if !atEOF && (len(in)-i < 3 || len(in)-j < 2 && j-i < maxRun) {
			return out, i
		}
		if v, ok := hexByte(in[i+1:]); ok {
			out = append(out, v)
			i += 3
			continue
		}
		switch {
		// Half an escape at the very end.
		case len(in)-i == 2 && hexDigit(in[i+1]) >= 0:
			s.f.add(DefectTruncatedQuotedPrintableEscape, s.base+i)
			out = append(out, in[i:]...)
			i = len(in)
		case j < len(in) && in[j] == '\n':
			i = j + 1
		case j+1 < len(in) && in[j] == '\r' && in[j+1] == '\n':
			i = j + 2
		case j == len(in):
			s.f.add(DefectTruncatedQuotedPrintableEscape, s.base+i)
			out = append(out, in[i:j]...)
			i = j
		default:
			s.f.add(DefectInvalidQuotedPrintableEscape, s.base+i)
			out = append(out, in[i:j]...)
			i = j
		}
	}
	return out, i
}

// uuencode reads the lines between "begin" and "end". Each starts with the
// number of bytes it holds.
func (s *transferState) uuencode(out, in []byte, atEOF bool) ([]byte, int) {
	i := 0
	for i < len(in) {
		n := bytes.IndexByte(in[i:], '\n') + 1
		if n == 0 {
			if !atEOF && len(in)-i < maxRun {
				return out, i
			}
			n = len(in) - i
		}
		line := bytes.TrimRight(in[i:i+n], "\r\n")
		i += n
		switch {
		case !s.begun:
			s.begun = bytes.HasPrefix(line, []byte("begin "))
		case string(line) == "end":
			s.ended = true
		case !s.ended && len(line) > 0:
			want := int(line[0]-' ') & 63
			var bits uint32
			for k := 1; want > 0; k++ {
				var v byte
				if k < len(line) {
					v = (line[k] - ' ') & 63
				}
				bits = bits<<6 | uint32(v)
				if k%4 == 0 {
					g := [3]byte{byte(bits >> 16), byte(bits >> 8), byte(bits)}
					out = append(out, g[:min(want, 3)]...)
					want -= min(want, 3)
					bits = 0
				}
			}
		}
	}
	return out, i
}
