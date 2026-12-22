package mbox

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// ErrSender is returned for an envelope sender holding CR, LF or NUL, which
// could start a line of its own.
var ErrSender = errors.New("mbox: invalid envelope sender")

// maxHeaderBlock is the largest header a Content-Length is added to.
const maxHeaderBlock = 1 << 20

// Writer appends records to an mbox. The output is complete after every call.
// The default variant is mboxrd. A Writer is not safe for concurrent use.
//
// After an error the output may end in part of a record.
type Writer struct {
	w      *bufio.Writer
	c      config
	closer io.Closer
	// The last bytes of the output, to tell what a new record needs before it.
	tail [3]byte
	n    int
}

// NewWriter writes a new mbox to w.
func NewWriter(w io.Writer, opts ...Option) *Writer {
	c := newConfig(opts)
	if c.variant == VariantUnknown {
		c.variant = VariantMboxrd
	}
	return &Writer{w: bufio.NewWriter(w), c: c}
}

// NewAppendWriter adds to the mbox in f. It reads the last bytes, so that a
// line ending or an empty line that is missing is added before the first new
// record. Existing bytes are not changed.
func NewAppendWriter(f io.ReadWriteSeeker, opts ...Option) (*Writer, error) {
	w := NewWriter(f, opts...)
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if size > 0 {
		n := min(size, int64(len(w.tail)))
		if _, err := f.Seek(-n, io.SeekEnd); err != nil {
			return nil, err
		}
		var last [3]byte
		if _, err := io.ReadFull(f, last[:n]); err != nil {
			return nil, err
		}
		w.wrote(last[:n])
	}
	return w, nil
}

// OpenAppend adds to the named mbox, which is created if it does not exist.
// Close the Writer when done.
func OpenAppend(name string, opts ...Option) (*Writer, error) {
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	w, err := NewAppendWriter(f, opts...)
	if err != nil {
		f.Close()
		return nil, err
	}
	w.closer = f
	return w, nil
}

// Close closes the file if [OpenAppend] opened it.
func (w *Writer) Close() error {
	if w.closer == nil {
		return nil
	}
	return w.closer.Close()
}

// Variant returns the variant written.
func (w *Writer) Variant() Variant { return w.c.variant }

func (w *Writer) wrote(b []byte) {
	for i := max(len(b)-len(w.tail), 0); i < len(b); i++ {
		copy(w.tail[:], w.tail[1:])
		w.tail[len(w.tail)-1] = b[i]
	}
	w.n = min(w.n+len(b), len(w.tail))
}

func (w *Writer) write(b []byte) error {
	w.wrote(b)
	_, err := w.w.Write(b)
	return err
}

func (w *Writer) eol() string {
	if w.c.crlf {
		return "\r\n"
	}
	return "\n"
}

func (w *Writer) endsLine() bool { return w.n == 0 || w.tail[2] == '\n' }

// endLine adds a line ending if the output lacks one.
func (w *Writer) endLine() error {
	if w.endsLine() {
		return nil
	}
	return w.write([]byte(w.eol()))
}

// separate makes the output ready for an envelope line: empty, or ending in an
// empty line.
func (w *Writer) separate() error {
	if err := w.endLine(); err != nil {
		return err
	}
	if w.n == 0 || w.tail[1] == '\n' || w.tail[0] == '\n' && w.tail[1] == '\r' || w.n == 1 || w.n == 2 && w.tail[1] == '\r' {
		return nil
	}
	return w.write([]byte(w.eol()))
}

// WriteMessage appends a message, quoted as the variant requires. An empty
// sender is the default sender, and a zero date the clock's time; the envelope
// line states it in UTC. The message's bytes are not converted; one that does
// not end in a line ending gets one.
//
// For mboxcl and mboxcl2 the message is held in memory, any Content-Length is
// removed and a correct one added as the last header field. A header block over
// 1 MiB is refused with an [item.LimitError].
func (w *Writer) WriteMessage(r io.Reader, sender string, date time.Time) error {
	if sender == "" {
		sender = w.c.sender
	}
	if strings.ContainsAny(sender, "\r\n\x00") {
		return ErrSender
	}
	if date.IsZero() {
		date = w.c.now()
	}
	var data []byte
	lengthed := w.c.variant == VariantMboxcl || w.c.variant == VariantMboxcl2
	if lengthed {
		// Read first, so that nothing is written for a message that is
		// refused.
		b, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if data, err = w.withLength(b); err != nil {
			return err
		}
	}
	if err := w.separate(); err != nil {
		return err
	}
	line := "From " + sender + " " + date.UTC().Format(time.ANSIC) + w.eol()
	if err := w.write([]byte(line)); err != nil {
		return err
	}
	if lengthed {
		if err := w.write(data); err != nil {
			return err
		}
	} else if err := w.copyQuoted(r); err != nil {
		return err
	}
	if err := w.write([]byte(w.eol())); err != nil {
		return err
	}
	return w.w.Flush()
}

func (w *Writer) copyQuoted(r io.Reader) error {
	q := quoting{nested: w.c.variant == VariantMboxrd}
	in := make([]byte, 32<<10)
	var out []byte
	for {
		n, err := r.Read(in)
		out = q.transform(out[:0], in[:n])
		if err == io.EOF {
			out = q.flush(out)
		}
		if werr := w.write(out); werr != nil {
			return werr
		}
		switch err {
		case nil:
		case io.EOF:
			// The envelope line ends in LF, so an empty message adds nothing.
			return w.endLine()
		default:
			return err
		}
	}
}

// withLength returns the message as an mboxcl or mboxcl2 record stores it.
func (w *Writer) withLength(msg []byte) ([]byte, error) {
	var head, body []byte
	eol := w.eol()
	if i := bytes.IndexByte(msg, '\n'); i >= 0 {
		eol = "\n"
		if i > 0 && msg[i-1] == '\r' {
			eol = "\r\n"
		}
	}
	dropping := false
	for at := 0; at < len(msg); {
		end := len(msg)
		if i := bytes.IndexByte(msg[at:], '\n'); i >= 0 {
			end = at + i + 1
		}
		line := msg[at:end]
		at = end
		if isEmptyLine(line) {
			body = msg[at:]
			break
		}
		if line[0] != ' ' && line[0] != '\t' {
			name, _, found := bytes.Cut(line, []byte(":"))
			dropping = found && noted(bytes.TrimRight(name, " \t")) == "content-length"
		}
		if !dropping {
			if len(head)+len(line) > maxHeaderBlock {
				return nil, &item.LimitError{Limit: "header block", Max: maxHeaderBlock}
			}
			head = append(head, line...)
		}
	}
	if w.c.variant == VariantMboxcl {
		q := quoting{}
		body = q.flush(q.transform(nil, body))
	}
	if len(body) > 0 && body[len(body)-1] != '\n' {
		body = append(body[:len(body):len(body)], eol...)
	}
	if len(head) > 0 && head[len(head)-1] != '\n' {
		head = append(head, eol...)
	}
	head = append(head, "Content-Length: "...)
	head = strconv.AppendInt(head, int64(len(body)), 10)
	head = append(head, eol+eol...)
	return append(head, body...), nil
}

// WritePreamble copies the preamble of f, byte for byte.
func (w *Writer) WritePreamble(f *File) error {
	n, err := f.PreambleLength()
	if err != nil {
		return err
	}
	return w.copy(io.NewSectionReader(f.r, 0, n))
}

// CopyMessage copies the record of m byte for byte, whatever the variant of the
// Writer: copying a file's preamble and every record reproduces it. Only a
// missing line ending before the record is added.
func (w *Writer) CopyMessage(m *Message) error {
	if err := w.endLine(); err != nil {
		return err
	}
	return w.copy(m.Record())
}

func (w *Writer) copy(r io.Reader) error {
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if werr := w.write(buf[:n]); werr != nil {
			return werr
		}
		if err == io.EOF {
			return w.w.Flush()
		}
		if err != nil {
			return err
		}
	}
}
