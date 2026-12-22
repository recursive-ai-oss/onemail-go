package contentline

import "io"

// Writer writes content lines to a stream one at a time, for output too large
// or too simple to build as a [Document] first. Lines are folded and parameters
// encoded as [Document.Encode] does with the same options; the line ending is
// CRLF unless [WithNewLine] says otherwise.
//
// Bytes are written as each method is called, so wrap a file or connection in a
// bufio.Writer for many short lines. Once writing has failed, every method
// returns that error. A Writer is not safe for concurrent use.
type Writer struct {
	out writer
	// open are the BEGIN lines not yet ended.
	open []*Property
}

// NewWriter returns a writer to w.
func NewWriter(w io.Writer, opts ...WriteOption) *Writer {
	x := &Writer{out: writer{w: w, ended: true, cfg: writeConfig{width: 75, newline: "\r\n"}}}
	for _, o := range opts {
		o(&x.out.cfg)
	}
	return x
}

// Begin writes the BEGIN line of a component. It returns [ErrInvalid] for a
// name that cannot be written.
func (w *Writer) Begin(name string) error {
	c, err := NewComponent(name)
	if err != nil {
		return err
	}
	w.open = append(w.open, c.end)
	w.out.line(c.begin)
	return w.out.err
}

// End writes the END line of the innermost open component. It returns
// [ErrInvalid] when none is open.
func (w *Writer) End() error {
	if len(w.open) == 0 {
		return ErrInvalid
	}
	end := w.open[len(w.open)-1]
	w.open = w.open[:len(w.open)-1]
	w.out.line(end)
	return w.out.err
}

// WriteProperty writes one property as a line of its own. A property that was
// read and not changed is written as it was stored.
func (w *Writer) WriteProperty(p *Property) error {
	if p == nil {
		return ErrInvalid
	}
	w.out.line(p)
	return w.out.err
}

// WriteRaw writes bytes exactly as they are, such as a stored line or a byte
// order mark. Nothing is checked or added: the caller answers for what they
// mean. A property written after bytes that do not end a line starts on a new
// one.
func (w *Writer) WriteRaw(b []byte) error {
	w.out.write(b)
	return w.out.err
}

// WriteLineEnd writes the line ending, which after a complete line gives a
// blank one.
func (w *Writer) WriteLineEnd() error {
	w.out.write([]byte(w.out.cfg.newline))
	return w.out.err
}

// Close reports a failed write or a component left open, as [ErrInvalid]. It
// writes nothing and does not close the underlying writer.
func (w *Writer) Close() error {
	if w.out.err == nil && len(w.open) > 0 {
		return ErrInvalid
	}
	return w.out.err
}
