package imap

import (
	"bufio"
	"io"
	"math"

	"recursiveai.org/go/onemail/item"
)

// Limits bounds what a server can make the client hold. A zero field keeps the
// default; a negative one removes the limit. Reading past a limit returns an
// *item.LimitError, after which the stream cannot be resynchronised.
type Limits struct {
	// MaxLine is the length of one line, without its line end. Default 1 MiB.
	MaxLine int
	// MaxResponse is the bytes one response may hold: its lines and buffered
	// literals. It also bounds what one call keeps of many responses, such as
	// a mailbox listing. Default 64 MiB.
	MaxResponse int64
	// MaxBufferedLiteral is the largest literal kept in memory. A larger one
	// is discarded and reported as a defect. Default 16 MiB.
	MaxBufferedLiteral int64
	// MaxLiteral is the largest literal accepted at all, streamed ones
	// included. Default 4 GiB.
	MaxLiteral int64
	// MaxNesting is the depth of lists. Default 64.
	MaxNesting int
	// MaxItems is the number of values in one response. Default 1,000,000.
	MaxItems int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	l.MaxLine = limit(l.MaxLine, 1<<20, math.MaxInt)
	l.MaxResponse = limit(l.MaxResponse, 64<<20, math.MaxInt64)
	l.MaxBufferedLiteral = limit(l.MaxBufferedLiteral, 16<<20, math.MaxInt64)
	l.MaxLiteral = limit(l.MaxLiteral, 4<<30, math.MaxInt64)
	l.MaxNesting = limit(l.MaxNesting, 64, math.MaxInt)
	l.MaxItems = limit(l.MaxItems, 1_000_000, math.MaxInt)
	return l
}

func limit[T int | int64](v, def, none T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return none
	}
	return v
}

// Literal describes a literal of a FETCH response that is about to be read.
type Literal struct {
	// Seq is the message sequence number of the response.
	Seq uint32
	// Item is the FETCH item the literal belongs to, as the server wrote it,
	// such as "BODY[1]".
	Item string
	// Size is the number of bytes announced.
	Size int64
}

// LiteralHandler takes literals of FETCH responses as streams, before the rest
// of the response is read. r yields exactly lit.Size bytes, or
// io.ErrUnexpectedEOF if the connection ends first; it is valid only during the
// call. Return taken true when done (unread bytes are discarded), or false,
// without reading, to have the literal buffered as usual. An error ends
// reading.
type LiteralHandler func(lit Literal, r io.Reader) (taken bool, err error)

// Reader reads server responses from a stream. It is not safe for concurrent
// use.
type Reader struct {
	src     source
	lim     Limits
	utf8    bool
	handler LiteralHandler

	// state of the response being read
	size   int64 // bytes held
	offset int64 // bytes of the response consumed before the current line
	count  int   // values
	// The values of the lists still open, one after another, and where each
	// nested list starts. A finished list is copied out at its own size.
	open  []Value
	marks []int
}

// NewReader returns a Reader on r with the given limits.
func NewReader(r io.Reader, limits Limits) *Reader {
	return newReader(&bufferedSource{bufio.NewReaderSize(r, 4096)}, limits)
}

func newReader(src source, limits Limits) *Reader {
	return &Reader{src: src, lim: limits.withDefaults()}
}

// source is where a Reader gets its bytes.
type source interface {
	// line returns the next line with its end, in a buffer of the caller's own.
	// It fails with an *item.LimitError beyond max bytes of content, and with
	// io.EOF only when the stream ends before the line's first byte.
	line(max int) ([]byte, error)
	// Read reads the bytes of literals.
	io.Reader
	Buffered() int
}

type bufferedSource struct{ *bufio.Reader }

func (s *bufferedSource) line(max int) ([]byte, error) {
	var line []byte
	for {
		frag, err := s.ReadSlice('\n')
		// Two bytes of line end do not count against the limit.
		if len(line)+len(frag)-2 > max {
			return nil, lineTooLong(max)
		}
		line = append(line, frag...)
		switch {
		case err == nil:
			return line, nil
		case err == io.EOF && len(line) > 0:
			return nil, io.ErrUnexpectedEOF
		case err != bufio.ErrBufferFull:
			return nil, err
		}
	}
}

func lineTooLong(max int) error {
	return &item.LimitError{Limit: "line length", Max: int64(max)}
}

// SetLiteralHandler sets the handler for FETCH literals; nil buffers them.
func (r *Reader) SetLiteralHandler(h LiteralHandler) { r.handler = h }

// SetUTF8 says that mailbox names are sent as UTF-8, as after
// ENABLE UTF8=ACCEPT (RFC 6855), rather than in modified UTF-7.
func (r *Reader) SetUTF8(on bool) { r.utf8 = on }

// Buffered returns the number of bytes received and not yet parsed.
func (r *Reader) Buffered() int { return r.src.Buffered() }

// ReadResponse reads the next response. At the end of the stream between
// responses it returns io.EOF, and io.ErrUnexpectedEOF inside one. Damaged
// input is not an error: it is reported in Response.Defects. Only the
// underlying reader, a limit (*item.LimitError) or a LiteralHandler fail.
func (r *Reader) ReadResponse() (*Response, error) {
	r.size, r.offset, r.count = 0, 0, 0
	res := &Response{utf8: r.utf8}
	line, err := r.readLine(res, true)
	if err != nil {
		return nil, err
	}
	res.FirstLine = string(line)
	if err := r.parse(res, line); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	res.size = r.size
	return res, nil
}

// readLine reads up to LF and returns the line without its end, in a buffer of
// its own.
func (r *Reader) readLine(res *Response, first bool) ([]byte, error) {
	line, err := r.src.line(r.lim.MaxLine)
	if err != nil {
		if err == io.EOF && !first {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	line = line[:len(line)-1]
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	} else {
		r.defect(res, DefectBareLineFeed, len(line))
	}
	if len(line) > r.lim.MaxLine {
		return nil, lineTooLong(r.lim.MaxLine)
	}
	if err := r.hold(int64(len(line))); err != nil {
		return nil, err
	}
	return line, nil
}

func (r *Reader) hold(n int64) error {
	if n > r.lim.MaxResponse-r.size {
		return &item.LimitError{Limit: "response size", Max: r.lim.MaxResponse}
	}
	r.size += n
	return nil
}

// maxDefects bounds the list on one response.
const maxDefects = 64

func (r *Reader) defect(res *Response, code item.Code, pos int) {
	if len(res.Defects) >= maxDefects {
		return
	}
	res.Defects = append(res.Defects, item.Defect{Family: Family, Code: code, Offset: r.offset + int64(pos)})
}

// word returns the bytes from pos up to the next space, and the position after
// the spaces that follow.
func word(line []byte, pos int) ([]byte, int) {
	i := pos
	for i < len(line) && line[i] != ' ' {
		i++
	}
	w := line[pos:i]
	for i < len(line) && line[i] == ' ' {
		i++
	}
	return w, i
}

func statusWord(w []byte) string {
	if len(w) < 2 || len(w) > 7 {
		return ""
	}
	switch s := upper(string(w)); s {
	case "OK", "NO", "BAD", "PREAUTH", "BYE":
		return s
	}
	return ""
}

func (r *Reader) parse(res *Response, line []byte) error {
	tag, pos := word(line, 0)
	switch string(tag) {
	case "+":
		res.Kind = Continuation
		res.Text = string(line[pos:])
		return nil
	case "*":
		res.Kind = Untagged
	case "":
		res.Kind = Untagged
		r.defect(res, DefectMalformed, 0)
		return nil
	default:
		res.Kind = Tagged
		res.Tag = string(tag)
	}
	w, next := word(line, pos)
	if s := statusWord(w); s != "" {
		res.Status = s
		return r.parseStatus(res, line, next)
	}
	if res.Kind == Tagged {
		// A tagged line is always a status; anything else is not a completion.
		res.Kind, res.Tag = Untagged, ""
		r.defect(res, DefectMalformed, 0)
		return nil
	}
	if len(w) > 0 && w[0] >= '0' && w[0] <= '9' {
		n, ok := parseNumber(w)
		if !ok || n > math.MaxUint32 {
			r.defect(res, DefectMalformed, pos)
			return nil
		}
		res.Number, res.HasNumber = uint32(n), true
		pos = next
		w, next = word(line, pos)
	}
	if len(w) == 0 {
		r.defect(res, DefectMalformed, pos)
		return nil
	}
	res.Name = upper(string(w))
	var err error
	res.Data, err = r.values(res, line, next, true)
	return err
}

// parseStatus reads "[code] text". Status text never carries literals, so
// "{5}" at its end is just text and cannot swallow the next line.
func (r *Reader) parseStatus(res *Response, line []byte, pos int) error {
	if pos < len(line) && line[pos] == '[' {
		if end := codeEnd(line, pos+1); end >= 0 {
			raw := line[pos+1 : end]
			name, args := word(raw, 0)
			code := &ResponseCode{Name: upper(string(name)), Raw: string(raw)}
			// Without literals: a code cannot ask for the next line.
			base := r.offset
			r.offset += int64(pos + 1)
			var err error
			code.Args, err = r.values(res, raw, args, false)
			r.offset = base
			if err != nil {
				return err
			}
			res.Code = code
			pos = end + 1
			for pos < len(line) && line[pos] == ' ' {
				pos++
			}
		} else {
			r.defect(res, DefectMalformed, pos)
		}
	}
	res.Text = string(line[pos:])
	return nil
}

// codeEnd finds the "]" that closes a response code, skipping quoted strings.
func codeEnd(line []byte, pos int) int {
	for i := pos; i < len(line); i++ {
		switch line[i] {
		case ']':
			return i
		case '"':
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' {
					i++
				}
			}
		}
	}
	return -1
}
