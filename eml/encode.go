package eml

import (
	"encoding/base64"
	"encoding/binary"
	"io"
	"slices"
	"sync"
)

// encodedLine is the longest line the encoders write (RFC 2045 sections 6.7
// and 6.8).
const encodedLine = 76

// WithBinary tells an encoder that CR and LF are data, to be escaped in
// quoted-printable, rather than line breaks. A Writer ignores it.
func WithBinary() WriterOption {
	return func(w *Writer) { w.binary = true }
}

// encoderFor returns the encoder for a body in a message whose lines end in
// eol. With LF line endings every CR is escaped, so that a CRLF in the content
// reads back as it was.
func encoderFor(w io.Writer, t TransferEncoding, eol string) io.WriteCloser {
	return &encoder{w: w, encoding: t, eol: eol, keepCR: eol == "\n"}
}

// NewEncoder returns a writer that applies a transfer encoding to what is
// written to it. Close must be called to write the end; it does not close w.
//
// The options that apply are [WithNewLine] and [WithBinary]. Lines end in CRLF
// by default; with WithNewLine("") base64 is written as one unbroken line, and
// the other encodings keep CRLF.
//
// Lines of base64 are separated by the line ending; the last is not followed by
// one. Line breaks in text written through quoted-printable, CRLF or LF, are
// written as the line ending. Encodings other than base64, quoted-printable and
// uuencode pass the bytes through.
func NewEncoder(w io.Writer, e TransferEncoding, opts ...WriterOption) io.WriteCloser {
	cfg := Writer{eol: "\r\n"}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.unbroken {
		cfg.eol = ""
	}
	return &encoder{w: w, encoding: e, eol: cfg.eol, binary: cfg.binary}
}

// appendEncoded appends p, encoded as encoderFor would write it, to dst.
func appendEncoded(dst, p []byte, t TransferEncoding, eol string) []byte {
	// With no writer the output stays in e.out, and e itself on the stack.
	e := encoder{encoding: t, eol: eol, keepCR: eol == "\n", out: dst}
	if !e.encode(p) {
		return append(dst, p...)
	}
	e.finish()
	return e.out
}

type encoder struct {
	w        io.Writer
	encoding TransferEncoding
	eol      string
	binary   bool
	keepCR   bool

	out []byte
	// rest holds input that does not yet make a whole line of base64 or uuencode.
	rest [45]byte
	n    int
	// line is the length of the quoted-printable line being written.
	line int
	// blank is a space or tab, and cr a carriage return, held until it is
	// known what follows it.
	blank, cr      bool
	blankByte      byte
	started, ended bool
	err            error
}

func (e *encoder) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	n := len(p)
	// The output buffer is borrowed for the length of the call: everything in
	// it is handed to the destination, which may not keep it.
	var borrowed *[]byte
	if len(e.out) == 0 && (e.encoding == EncodingBase64 || e.encoding == EncodingQuotedPrintable) {
		borrowed = outputs.Get().(*[]byte)
		e.out = (*borrowed)[:0]
	}
	if !e.encode(p) {
		var m int
		m, e.err = e.w.Write(p)
		return m, e.err
	}
	e.flush()
	if borrowed != nil {
		*borrowed, e.out = e.out, nil
		outputs.Put(borrowed)
	}
	return n, e.err
}

// encode adds p to the output, reporting false for an encoding that leaves
// bytes as they are.
func (e *encoder) encode(p []byte) bool {
	switch e.encoding {
	case EncodingBase64:
		e.base64(p)
	case EncodingQuotedPrintable:
		for i := 0; i < len(p); i++ {
			if !e.cr && !e.blank {
				if n := e.plain(p[i:]); n > 0 {
					i += n - 1
					if len(e.out) >= 32<<10 {
						e.flush()
					}
					continue
				}
			}
			e.quoted(p[i])
			if len(e.out) >= 32<<10 {
				e.flush()
			}
		}
	case EncodingUUEncode:
		e.uuencode(p)
	default:
		return false
	}
	return true
}

// outputs holds buffers for what is gathered before it is written: by the
// encoders, and by writeEntity.
var outputs = sync.Pool{New: func() any {
	b := make([]byte, 0, 32<<10+256)
	return &b
}}

func (e *encoder) flush() {
	if e.w == nil {
		return
	}
	if e.err == nil && len(e.out) > 0 {
		_, e.err = e.w.Write(e.out)
	}
	e.out = e.out[:0]
}

// Close writes what is still held. It does not close the destination.
func (e *encoder) Close() error {
	if e.ended {
		return e.err
	}
	e.ended = true
	e.finish()
	e.flush()
	return e.err
}

// finish adds what the end of the content adds.
func (e *encoder) finish() {
	switch e.encoding {
	case EncodingBase64:
		if e.n > 0 {
			e.base64Line(e.rest[:e.n])
		}
	case EncodingQuotedPrintable:
		if e.cr {
			e.cr = false
			e.escape('\r')
		}
		if e.blank {
			e.blank = false
			e.escape(e.blankByte)
		}
	case EncodingUUEncode:
		if !e.started {
			e.uuBegin()
		}
		if e.n > 0 {
			e.uuLine(e.rest[:e.n])
		}
		e.out = append(e.out, '`')
		e.out = append(e.out, e.lineEnding()...)
		e.out = append(e.out, "end"...)
	}
}

func (e *encoder) lineEnding() string {
	if e.eol == "" {
		return "\r\n"
	}
	return e.eol
}

// base64 encodes in groups of 45 bytes; base64Line breaks the lines.
func (e *encoder) base64(p []byte) {
	const group = 45
	for len(p) > 0 {
		if e.n == 0 && len(p) >= lineBytes && e.eol != "" && (e.line == 0 || e.line == encodedLine) {
			p = e.base64Lines(p)
			continue
		}
		if e.n == 0 && len(p) >= group {
			e.base64Line(p[:group])
			p = p[group:]
		} else {
			c := copy(e.rest[e.n:], p)
			e.n += c
			p = p[c:]
			if e.n == group {
				e.base64Line(e.rest[:])
				e.n = 0
			}
		}
		if len(e.out) >= 32<<10 {
			e.flush()
		}
	}
}

// lineBytes is what one full line of base64 holds.
const lineBytes = encodedLine / 4 * 3

// base64Lines encodes whole lines straight into the output, from the start of a
// line, and returns the rest of p.
func (e *encoder) base64Lines(p []byte) []byte {
	step := len(e.eol) + encodedLine
	e.out = slices.Grow(e.out, min(len(p)/lineBytes, 32<<10/step+1)*step)
	for len(p) >= lineBytes && len(e.out) < 32<<10 {
		if e.line == encodedLine {
			e.out = append(e.out, e.eol...)
		}
		at := len(e.out)
		e.out = slices.Grow(e.out, encodedLine)[:at+encodedLine]
		base64.StdEncoding.Encode(e.out[at:], p[:lineBytes])
		e.line, p = encodedLine, p[lineBytes:]
	}
	if len(e.out) >= 32<<10 {
		e.flush()
	}
	return p
}

// base64Line appends the encoding of b, a multiple of 3 bytes except at the
// end, breaking lines as they fill.
func (e *encoder) base64Line(b []byte) {
	var text [60]byte
	n := base64.StdEncoding.EncodedLen(len(b))
	base64.StdEncoding.Encode(text[:], b)
	for s := text[:n]; len(s) > 0; {
		if e.line == encodedLine && e.eol != "" {
			e.out = append(e.out, e.eol...)
			e.line = 0
		}
		c := len(s)
		if e.eol != "" {
			c = min(c, encodedLine-e.line)
		}
		e.out = append(e.out, s[:c]...)
		e.line += c
		s = s[c:]
	}
}

// printable reports whether quoted-printable writes c as it is, wherever it
// stands in a line.
func printable(c byte) bool { return c > ' ' && c < 0x7F && c != '=' }

// plain appends, in one step, as much of the start of p as is written as it is
// and fits on the line, and returns how much that was. A blank belongs to it
// when a printable byte follows, so that it cannot end a line.
func (e *encoder) plain(p []byte) int {
	fit := min(len(p), encodedLine-1-e.line)
	n := 0
	// Eight at a time while they are all printable or lone blanks.
	for n+8 <= fit {
		x := binary.LittleEndian.Uint64(p[n:])
		if !allPrintable(x) || bytesEqual(x, '=') != 0 {
			break
		}
		blank := bytesEqual(x, ' ')
		if blank&(blank>>8) != 0 || blank>>63 != 0 && (n+8 >= len(p) || !printable(p[n+8])) {
			break
		}
		n += 8
	}
	for n < fit && (printable(p[n]) || p[n] == ' ' && n+1 < len(p) && printable(p[n+1])) {
		n++
	}
	e.out = append(e.out, p[:n]...)
	e.line += n
	return n
}

// bytesEqual marks, with its high bit, each byte of x that is c.
func bytesEqual(x uint64, c byte) uint64 {
	const low = 0x7f7f7f7f7f7f7f7f
	y := x ^ 0x0101010101010101*uint64(c)
	return ^((y&low + low) | y | low)
}

// room starts a new line with a soft break unless n more characters fit, the
// "=" of a later break included.
func (e *encoder) room(n int) {
	if e.line+n > encodedLine-1 {
		e.out = append(e.out, '=')
		e.out = append(e.out, e.lineEnding()...)
		e.line = 0
	}
}

func (e *encoder) literal(c byte) {
	e.room(1)
	e.out = append(e.out, c)
	e.line++
}

func (e *encoder) escape(c byte) {
	e.room(3)
	e.out = append(e.out, '=', "0123456789ABCDEF"[c>>4], "0123456789ABCDEF"[c&15])
	e.line += 3
}

func (e *encoder) hardBreak() {
	if e.blank {
		// RFC 2045 section 6.7 rule 3: no white space may end a line.
		e.blank = false
		e.escape(e.blankByte)
	}
	e.out = append(e.out, e.lineEnding()...)
	e.line = 0
}

func (e *encoder) quoted(c byte) {
	if e.cr {
		e.cr = false
		if c == '\n' {
			e.hardBreak()
			return
		}
		e.release()
		e.escape('\r')
	}
	if !e.binary && c == '\n' {
		e.hardBreak()
		return
	}
	if !e.binary && !e.keepCR && c == '\r' {
		e.cr = true
		return
	}
	e.release()
	switch {
	case c == ' ' || c == '\t':
		e.blank, e.blankByte = true, c
	case c > ' ' && c < 0x7F && c != '=':
		e.literal(c)
	default:
		e.escape(c)
	}
}

// release writes a held blank that turned out not to end a line.
func (e *encoder) release() {
	if e.blank {
		e.blank = false
		e.literal(e.blankByte)
	}
}

func (e *encoder) uuBegin() {
	e.started = true
	e.out = append(e.out, "begin 644 data"...)
	e.out = append(e.out, e.lineEnding()...)
}

func (e *encoder) uuencode(p []byte) {
	if !e.started {
		e.uuBegin()
	}
	for len(p) > 0 {
		c := copy(e.rest[e.n:], p)
		e.n += c
		p = p[c:]
		if e.n == len(e.rest) {
			e.uuLine(e.rest[:])
			e.n = 0
		}
		if len(e.out) >= 32<<10 {
			e.flush()
		}
	}
}

func (e *encoder) uuLine(b []byte) {
	char := func(v byte) byte {
		if v &= 63; v != 0 {
			return v + ' '
		}
		return '`'
	}
	e.out = append(e.out, char(byte(len(b))))
	for i := 0; i < len(b); i += 3 {
		var g [3]byte
		copy(g[:], b[i:])
		e.out = append(e.out, char(g[0]>>2), char(g[0]<<4|g[1]>>4), char(g[1]<<2|g[2]>>6), char(g[2]))
	}
	e.out = append(e.out, e.lineEnding()...)
}
