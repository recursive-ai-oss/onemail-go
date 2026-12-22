package dkim

import (
	"bytes"
	"hash"
)

// Canonicalization is how header or body bytes are normalised before hashing
// (RFC 6376 section 3.4). The zero value means the default of the operation.
type Canonicalization string

// The canonicalisations.
const (
	Simple  Canonicalization = "simple"
	Relaxed Canonicalization = "relaxed"
)

// CanonicalHeader returns one header field, folds and line ending included, in
// canonical form ending in CRLF. A bare LF counts as CRLF.
func CanonicalHeader(field []byte, c Canonicalization) []byte {
	return appendHeader(nil, field, c)
}

func appendHeader(dst, field []byte, c Canonicalization) []byte {
	field = trimEOL(field)
	if c != Relaxed {
		for {
			i := bytes.IndexByte(field, '\n')
			if i < 0 {
				break
			}
			dst = append(dst, trimCR(field[:i])...)
			dst = append(dst, '\r', '\n')
			field = field[i+1:]
		}
		return append(append(dst, field...), '\r', '\n')
	}
	name, value, _ := bytes.Cut(field, []byte{':'})
	for _, b := range bytes.TrimRight(name, " \t\r\n") {
		dst = append(dst, lowerByte(b))
	}
	dst = append(dst, ':')
	start, space := len(dst), false
	for i := 0; i < len(value); i++ {
		switch b := value[i]; {
		case b == '\n', b == '\r' && i+1 < len(value) && value[i+1] == '\n':
		case b == ' ' || b == '\t':
			space = true
		default:
			if space && len(dst) > start {
				dst = append(dst, ' ')
			}
			space = false
			dst = append(dst, b)
		}
	}
	return append(dst, '\r', '\n')
}

func trimEOL(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\n' {
		b = trimCR(b[:n-1])
	}
	return b
}

func trimCR(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\r' {
		b = b[:n-1]
	}
	return b
}

func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

var crlf = []byte("\r\n")

// sinkBuffer is how many canonical bytes are gathered for one write to the hash.
const sinkBuffer = 4 << 10

// bodySink receives canonical body bytes, hashes those within the limit and
// notes where in the source the last hashed one came from.
type bodySink struct {
	h            hash.Hash
	limit        int64 // negative: none
	total        int64 // canonical length of the body
	hashed       int64
	coveredUntil int
	buf          []byte
}

func (s *bodySink) write(p []byte, sourceEnd int) {
	s.total += int64(len(p))
	if s.limit >= 0 {
		if left := s.limit - s.hashed; int64(len(p)) > left {
			p = p[:left]
		}
	}
	if len(p) == 0 {
		return
	}
	s.hashed += int64(len(p))
	s.coveredUntil = sourceEnd
	if len(s.buf)+len(p) > cap(s.buf) {
		s.h.Write(s.buf)
		s.buf = s.buf[:0]
		if len(p) >= cap(s.buf)/2 {
			// A long line goes straight to the hash rather than be copied.
			s.h.Write(p)
			return
		}
	}
	s.buf = append(s.buf, p...)
}

// canonicalBody feeds the canonical form of body to s (RFC 6376 sections 3.4.3
// and 3.4.4): empty lines at the end are dropped, and a bare LF counts as CRLF.
func canonicalBody(s *bodySink, body []byte, c Canonicalization) {
	relaxed := c == Relaxed
	empties, emptyStart, written := 0, 0, false
	if s.buf == nil {
		s.buf = make([]byte, 0, min(len(body)+64, sinkBuffer))
	}
	var scratch []byte
	for at := 0; at < len(body); {
		line, end := body[at:], len(body)
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line, end = trimCR(line[:i]), at+i+1
		}
		if len(line) == 0 || relaxed && len(bytes.Trim(line, " \t")) == 0 {
			if empties == 0 {
				emptyStart = at
			}
			empties++
			at = end
			continue
		}
		// The empty lines held back are not at the end after all.
		for p := emptyStart; empties > 0; empties-- {
			p += bytes.IndexByte(body[p:], '\n') + 1
			s.write(crlf, p)
		}
		if relaxed && !tidy(line) {
			scratch = appendRelaxed(scratch[:0], line)
			line = scratch
		}
		s.write(line, end)
		s.write(crlf, end)
		written = true
		at = end
	}
	if !written && !relaxed {
		s.write(crlf, len(body))
	}
	s.h.Write(s.buf)
	s.buf = s.buf[:0]
}

// tidy reports whether relaxed canonicalisation leaves a line as it is: no tab,
// no two spaces in a row and no space at the end.
func tidy(line []byte) bool {
	if bytes.IndexByte(line, '\t') >= 0 {
		return false
	}
	spaced := false
	for _, b := range line {
		if b == ' ' && spaced {
			return false
		}
		spaced = b == ' '
	}
	return !spaced
}

// appendRelaxed appends line with each run of spaces and tabs made one space and
// none left at the end.
func appendRelaxed(dst, line []byte) []byte {
	gap := false
	for _, b := range line {
		if b == ' ' || b == '\t' {
			gap = true
			continue
		}
		if gap {
			dst, gap = append(dst, ' '), false
		}
		dst = append(dst, b)
	}
	return dst
}

// CanonicalBody returns body in canonical form.
func CanonicalBody(body []byte, c Canonicalization) []byte {
	var b buffer
	canonicalBody(&bodySink{h: &b, limit: -1}, body, c)
	return b.Bytes()
}

// buffer is a bytes.Buffer that serves as the sink's hash.
type buffer struct{ bytes.Buffer }

func (b *buffer) Sum(p []byte) []byte { return append(p, b.Bytes()...) }
func (b *buffer) Size() int           { return b.Len() }
func (b *buffer) BlockSize() int      { return 1 }
