package eml

import "io"

// Writer writes a message as it is produced. It has two uses, which may be
// mixed only between whole entities: copying the events of a [Reader], byte for
// byte or with some replaced, and building a new message entity by entity. A
// Writer is not safe for concurrent use.
type Writer struct {
	dst      io.Writer
	boundary func() string
	err      error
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

// NewWriter returns a Writer to dst.
func NewWriter(dst io.Writer, opts ...WriterOption) *Writer {
	w := &Writer{dst: dst}
	for _, o := range opts {
		o(w)
	}
	return w
}

// WriteEvent writes the bytes an event covers. Events that cover none write
// nothing. Writing every event of a Reader reproduces its input.
func (w *Writer) WriteEvent(e Event) error { return w.write(e.Bytes()) }

// write keeps the first error of the destination and returns it from then on.
func (w *Writer) write(b []byte) error {
	if w.err == nil && len(b) > 0 {
		_, w.err = w.dst.Write(b)
	}
	return w.err
}

// WriteField writes one header field, for use in place of an EventHeader while
// copying events, or as an extra field beside one.
func (w *Writer) WriteField(f Field) error {
	if f.line == nil {
		return ErrInvalidHeader
	}
	return w.write(f.line)
}

// BeginEntity starts a message, or a part of the multipart or message entity
// that is open: it writes the boundary line if one is due, then h and the empty
// line. A multipart Content-Type without a boundary is given one.
func (w *Writer) BeginEntity(h *Header) error { return errNotImplemented }

// Write writes body content of the open leaf, encoding it as that entity's
// Content-Transfer-Encoding says.
func (w *Writer) Write(p []byte) (int, error) { return 0, errNotImplemented }

// EndEntity ends the entity opened last, writing a multipart's closing
// boundary.
func (w *Writer) EndEntity() error { return errNotImplemented }

// Close ends any open entities. It does not close the destination.
func (w *Writer) Close() error { return w.err }
