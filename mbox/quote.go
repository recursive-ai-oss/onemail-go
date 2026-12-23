package mbox

import (
	"bytes"
	"io"
)

var quotedLine = []byte("\n>")

// put appends src to dst. Reading transforms a buffer onto itself, and until
// a ">" is dropped what is appended is already where it belongs.
func put(dst, src []byte) []byte {
	if n := len(dst); len(src) > 0 && cap(dst)-n >= len(src) && &dst[:n+1][n] == &src[0] {
		return dst[:n+len(src)]
	}
	return append(dst, src...)
}

// quoting adds or removes the ">" of quoted "From " lines, a piece at a time
// and in constant memory.
type quoting struct {
	nested bool // mboxrd: lines of any number of ">" count
	strip  bool

	quotes  int // ">" seen at the start of the line
	matched int // bytes of "From " seen after them
	held    bool
	mid     bool // past the part of the line that matters
}

// unquoting returns the transformation reading applies, nil for none.
func unquoting(v Variant, lengthValid bool) *quoting {
	switch {
	case v == VariantMboxcl2, v == VariantUnknown && lengthValid:
		return nil
	case v == VariantMboxo, v == VariantMboxcl:
		return &quoting{strip: true}
	}
	return &quoting{strip: true, nested: true}
}

// transform appends src, transformed, to dst. When stripping, one ">" is held
// back until the line shows whether it goes; flush releases it at the end.
func (q *quoting) transform(dst, src []byte) []byte {
	for i := 0; i < len(src); i++ {
		if q.mid && q.strip {
			// Only a line starting ">" can change, so all before the next one
			// is copied in one piece.
			if n := bytes.Index(src[i:], quotedLine); n >= 0 {
				dst = put(dst, src[i:i+n+1])
				i += n
				q.mid, q.quotes = false, 0
				continue
			}
			if src[len(src)-1] == '\n' {
				q.mid, q.quotes = false, 0
			}
			return put(dst, src[i:])
		}
		if q.mid {
			// Nothing more happens to this line, so it is copied whole.
			if n := bytes.IndexByte(src[i:], '\n'); n >= 0 {
				dst = append(dst, src[i:i+n+1]...)
				i += n
				q.mid, q.quotes = false, 0
				continue
			}
			return append(dst, src[i:]...)
		}
		c := src[i]
		switch {
		case c == '>' && q.matched == 0:
			q.quotes++
			if q.strip {
				if q.held {
					dst = append(dst, '>')
				}
				q.held = true
				if !q.nested && q.quotes > 1 {
					dst = q.release(dst)
					q.mid = true
				}
				continue
			}
			if !q.nested {
				q.mid = true
			}
			dst = append(dst, c)
			continue
		case c == from[q.matched]:
			q.matched++
			if q.matched < len(from) {
				continue
			}
			switch {
			case !q.strip:
				dst = append(dst, '>')
			case q.quotes > 0:
				q.held = false
			}
			dst = append(dst, from...)
			q.matched, q.mid = 0, true
			continue
		}
		dst = q.flush(dst)
		q.mid = true
		dst = append(dst, c)
		if c == '\n' {
			q.mid, q.quotes = false, 0
		}
	}
	return dst
}

func (q *quoting) release(dst []byte) []byte {
	if q.held {
		dst = append(dst, '>')
		q.held = false
	}
	return dst
}

// flush appends what is held back.
func (q *quoting) flush(dst []byte) []byte {
	dst = append(q.release(dst), from[:q.matched]...)
	q.matched = 0
	return dst
}

// quotedReader applies a quoting to what it reads.
type quotedReader struct {
	r    io.Reader
	q    quoting
	in   []byte
	out  []byte
	rest []byte
	err  error
}

// gap is room enough for what one read can owe from the one before: a held ">"
// and part of "From ".
const gap = 8

func (t *quotedReader) Read(p []byte) (int, error) {
	for len(t.rest) == 0 {
		if t.err != nil {
			return 0, t.err
		}
		if len(p) >= 8*gap {
			// Transform in the caller's buffer: the output never catches up
			// with input still to be looked at. A read that owes nothing from
			// the one before can start at the front.
			at := gap
			if t.q.strip && !t.q.held && t.q.matched == 0 {
				at = 0
			}
			n, err := t.r.Read(p[at:])
			out := t.q.transform(p[:0], p[at:at+n])
			if t.err = err; err == io.EOF {
				out = t.q.flush(out)
			}
			if len(out) > 0 {
				return len(out), nil
			}
			continue
		}
		if t.in == nil {
			t.in = make([]byte, 512)
			t.out = make([]byte, 0, 512+gap)
		}
		n, err := t.r.Read(t.in)
		t.out = t.q.transform(t.out[:0], t.in[:n])
		if t.err = err; err == io.EOF {
			t.out = t.q.flush(t.out)
		}
		t.rest = t.out
	}
	n := copy(p, t.rest)
	t.rest = t.rest[n:]
	return n, nil
}
