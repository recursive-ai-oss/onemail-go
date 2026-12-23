package eml

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// Writer writes a message as it is produced. It has two uses, which may be
// mixed only between whole entities: copying the events of a [Reader], byte for
// byte or with some replaced, and building a new message entity by entity. A
// Writer is not safe for concurrent use.
//
// The first error of the destination is kept and returned from then on. So is
// [ErrBoundaryInContent], for content with a line starting "--" and the
// boundary of a multipart that holds it: what has been written cannot be given
// another boundary.
type Writer struct {
	dst      io.Writer
	boundary func() string
	eol      string
	width    int

	written int64
	// headerEnd reports that the last write ended a header block.
	headerEnd bool
	// closed reports that the last write was a closing boundary line.
	closed bool
	stack  []*openEntity
	err    error

	// binary and unbroken configure [NewEncoder] only.
	binary, unbroken bool
}

// openEntity is an entity started by BeginEntity.
type openEntity struct {
	kind     EntityKind
	boundary string
	// body reports that something has been written after the header block.
	body bool
	// encoder writes a leaf's content when it has a transfer encoding.
	encoder io.WriteCloser
	// guard looks for the multipart's delimiter in the content of its parts.
	guard finder
}

// WriterOption configures [NewWriter].
type WriterOption func(*Writer)

// WithBoundaries makes next supply the boundary of each multipart that does not
// name one, for output that must be reproducible. Each call must return a
// string that no content holds at the start of a line after "--". By default
// boundaries are random.
func WithBoundaries(next func() string) WriterOption {
	return func(w *Writer) { w.boundary = next }
}

// WithNewLine sets the line ending of the header blocks, boundary lines and
// encoded content the Writer generates: "\r\n", the default, or "\n". For
// [NewEncoder] "" asks for unbroken base64; a Writer ignores it.
func WithNewLine(eol string) WriterOption {
	return func(w *Writer) {
		w.unbroken = eol == ""
		if eol == "\n" || eol == "\r\n" {
			w.eol = eol
		}
	}
}

// WithFoldWidth sets the length header lines are folded to by
// [Writer.WriteHeader], 78 by default. Lines with encoded words stay within 76.
func WithFoldWidth(n int) WriterOption {
	return func(w *Writer) {
		if n > 0 {
			w.width = min(n, maxLine)
		}
	}
}

// NewWriter returns a Writer to dst.
func NewWriter(dst io.Writer, opts ...WriterOption) *Writer {
	w := &Writer{dst: dst, eol: "\r\n", width: foldWidth, boundary: randomBoundary}
	for _, o := range opts {
		o(w)
	}
	return w
}

// Written returns the number of bytes written to the destination.
func (w *Writer) Written() int64 { return w.written }

// WriteEvent writes the bytes an event covers. Events that cover none write
// nothing. Writing every event of a Reader reproduces its input.
func (w *Writer) WriteEvent(e Event) error { return w.write(e.Bytes()) }

// write keeps the first error of the destination and returns it from then on.
func (w *Writer) write(b []byte) error {
	if w.err == nil && len(b) > 0 {
		var n int
		n, w.err = w.dst.Write(b)
		w.written += int64(n)
		w.headerEnd, w.closed = false, false
	}
	return w.err
}

// endContent checks the last line of what was written, which a delimiter is
// about to end.
func (w *Writer) endContent() error {
	for _, e := range w.stack {
		if e.kind == KindMultipart {
			if e.guard.end(); e.guard.found && w.err == nil {
				w.err = fmt.Errorf("%w %q", ErrBoundaryInContent, e.boundary)
			}
			e.guard.n = 0
		}
	}
	return w.err
}

// content writes bytes that belong to a part, refusing any that would read as
// a delimiter of a multipart that holds it.
func (w *Writer) content(b []byte) error {
	if w.err != nil {
		return w.err
	}
	for _, e := range w.stack {
		if e.kind == KindMultipart {
			e.guard.Write(b)
			if e.guard.found {
				w.err = fmt.Errorf("%w %q", ErrBoundaryInContent, e.boundary)
				return w.err
			}
		}
	}
	return w.write(b)
}

type contentWriter struct{ w *Writer }

func (c contentWriter) Write(p []byte) (int, error) {
	if err := c.w.content(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// WriteField writes one header field, for use in place of an EventHeader while
// copying events, or as an extra field beside one.
func (w *Writer) WriteField(f Field) error {
	if f.line == nil {
		return ErrInvalidHeader
	}
	if f.start < 0 && w.eol == "\n" {
		return w.content([]byte(strings.ReplaceAll(string(f.line), "\r\n", "\n")))
	}
	return w.content(f.line)
}

// WriteHeader writes one header field from text, encoded and folded as
// [Header.Set] does, with the Writer's line ending and fold width.
func (w *Writer) WriteHeader(name, value string) error {
	f, err := newField(name, value, w.eol, w.width)
	if err != nil {
		return err
	}
	return w.content(f.line)
}

// WriteHeaderEnd writes the empty line that ends a header block written field
// by field.
func (w *Writer) WriteHeaderEnd() error {
	err := w.content([]byte(w.eol))
	w.headerEnd = true
	return err
}

// WriteDelimiter writes a boundary line, or with closing the last one of a
// multipart, and its line ending. The line ending in front of it belongs to the
// delimiter too (RFC 2046 section 5.1.1) and is written, except at the start of
// the output, after WriteHeaderEnd, where there is no preamble, and after a
// closing line, which has just ended one.
func (w *Writer) WriteDelimiter(boundary string, closing bool) error {
	if !validBoundary(boundary) {
		return fmt.Errorf("%w: boundary %q", ErrInvalidHeader, boundary)
	}
	return w.delimiter(boundary, closing, w.written > 0 && !w.headerEnd && !w.closed)
}

func (w *Writer) delimiter(boundary string, closing, lead bool) error {
	var line []byte
	if lead {
		line = append(line, w.eol...)
	}
	line = append(line, "--"...)
	line = append(line, boundary...)
	if closing {
		line = append(line, "--"...)
	}
	err := w.write(append(line, w.eol...))
	w.closed = closing
	return err
}

func (w *Writer) top() *openEntity {
	if len(w.stack) == 0 {
		return nil
	}
	return w.stack[len(w.stack)-1]
}

// BeginEntity starts a message, or a part of the multipart or message entity
// that is open: it writes the boundary line if one is due, then h and the empty
// line. A multipart Content-Type without a boundary is given one. h is not
// changed and may be nil. A multipart with the boundary of one that is open,
// or whose delimiter lines would be that one's closing line or the reverse,
// gives [ErrBoundaryInContent] with nothing written, and the Writer can go on.
func (w *Writer) BeginEntity(h *Header) error {
	if w.err != nil {
		return w.err
	}
	parent := w.top()
	if parent != nil && (parent.kind == KindLeaf || parent.kind == KindMessage && parent.body) {
		return errors.New("eml: the open entity cannot hold another")
	}
	var header Header
	if h != nil {
		header = *h
	}
	e := &Entity{Header: header}
	open := &openEntity{kind: KindLeaf}
	mediaType, params := e.ContentType()
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		open.kind = KindMultipart
		open.boundary = params.Get("boundary")
		if open.boundary == "" {
			e.setBoundary(mediaType, w.boundary())
			open.boundary, header = e.boundary, e.Header
		}
		if !validBoundary(open.boundary) {
			return fmt.Errorf("%w: boundary %q", ErrInvalidHeader, open.boundary)
		}
		for _, outer := range w.stack {
			// The closing line of "b" is the delimiter line of "b--".
			if b := outer.boundary; outer.kind == KindMultipart &&
				(b == open.boundary || b+"--" == open.boundary || b == open.boundary+"--") {
				return fmt.Errorf("%w %q: its lines would be those of a multipart that is open", ErrBoundaryInContent, open.boundary)
			}
		}
		open.guard = finder{mark: []byte("--" + open.boundary), content: true}
	case mediaType == "message/rfc822" || mediaType == "message/global":
		open.kind = KindMessage
	}
	if parent != nil && parent.kind == KindMultipart {
		// Two multiparts must not share a delimiter.
		if err := w.endContent(); err != nil {
			return err
		}
		if err := w.delimiter(parent.boundary, false, parent.body && !w.closed); err != nil {
			return err
		}
	}
	if parent != nil {
		parent.body = true
	}
	for _, f := range header.fields {
		if err := w.WriteField(f); err != nil {
			return err
		}
		if n := len(f.line); f.line[n-1] != '\n' {
			if err := w.content([]byte(w.eol)); err != nil {
				return err
			}
		}
	}
	if err := w.WriteHeaderEnd(); err != nil {
		return err
	}
	if open.kind == KindLeaf {
		switch enc := transferEncoding(&header); enc {
		case EncodingBase64, EncodingQuotedPrintable, EncodingUUEncode:
			open.encoder = encoderFor(contentWriter{w}, enc, w.eol)
		}
	}
	w.stack = append(w.stack, open)
	return nil
}

// Write writes body content of the open leaf, encoding it as that entity's
// Content-Transfer-Encoding says. In an open multipart it writes the preamble,
// before the first part; with no entity open, the bytes as they are.
func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	e := w.top()
	if e != nil {
		if e.kind == KindMessage {
			return 0, errors.New("eml: a message entity holds an entity, not bytes")
		}
		e.body = e.body || len(p) > 0
		if e.encoder != nil {
			if n, err := e.encoder.Write(p); err != nil {
				return n, err
			}
			return len(p), w.err
		}
	}
	if err := w.content(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// EndEntity ends the entity opened last, writing a multipart's closing
// boundary.
func (w *Writer) EndEntity() error {
	e := w.top()
	if e == nil {
		return errors.New("eml: no entity is open")
	}
	if e.encoder != nil {
		if err := e.encoder.Close(); err != nil && w.err == nil {
			w.err = err
		}
	}
	if err := w.endContent(); err != nil {
		return err
	}
	w.stack = w.stack[:len(w.stack)-1]
	if e.kind == KindMultipart {
		return w.delimiter(e.boundary, true, e.body && !w.closed)
	}
	return w.err
}

// Close ends any open entities. It does not close the destination.
func (w *Writer) Close() error {
	for len(w.stack) > 0 {
		if err := w.EndEntity(); err != nil {
			return err
		}
	}
	return w.err
}
