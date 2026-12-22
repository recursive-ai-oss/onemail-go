package pop3

import (
	"context"
	"io"
)

// DotReader reads the body of a multi-line response (RFC 1939 section 3): the
// lines as sent, a leading period removed, up to the line that holds only a
// period. It holds no more than a line, so a message of any size can be read.
//
// Only CR LF ends a line here. A period after a bare LF is content: were it
// taken for the end, the sender of a message could make the rest of it pass for
// the server's replies.
//
// Read it to the end, or Close it, before reading the next response.
type DotReader struct {
	c       *Conn
	ctx     context.Context // of the command that opened the body
	pending []byte          // of the current line, in the connection's buffer
	inLine  bool            // the last segment did not end in CR LF
	done    bool
	err     error
	n       int64
}

// next makes the following segment of the body pending.
func (d *DotReader) next() error {
	line, err := d.c.w.ReadRawLine(d.ctx)
	if err != nil {
		return err
	}
	crlf := len(line) >= 2 && line[len(line)-2] == '\r'
	if !d.inLine && line[0] == '.' {
		if crlf && len(line) == 3 {
			d.done = true
			d.c.body = nil
			return nil
		}
		line = line[1:]
	}
	d.inLine = !crlf
	d.pending = line
	return nil
}

// Read implements io.Reader. A connection that ends before the terminating
// line is an error matching ErrClosed, never io.EOF.
func (d *DotReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if len(d.pending) == 0 {
			// Wait for more only with nothing to give.
			if d.done || d.err != nil || n > 0 && d.c.w.Buffered() == 0 {
				break
			}
			d.err = d.next()
			continue
		}
		k := copy(p[n:], d.pending)
		d.pending = d.pending[k:]
		n += k
	}
	d.n += int64(n)
	switch {
	case n > 0 || len(p) == 0:
		return n, nil
	case d.err != nil:
		return 0, d.err
	}
	return 0, io.EOF
}

// Close reads and discards what is left of the body, so that the connection is
// ready for the next response.
func (d *DotReader) Close() error {
	d.pending = nil
	for !d.done && d.err == nil {
		d.err = d.next()
		d.pending = nil
	}
	return d.err
}

// Complete reports whether the terminating line has been read.
func (d *DotReader) Complete() bool { return d.done }

// BytesRead returns the number of bytes Read has given.
func (d *DotReader) BytesRead() int64 { return d.n }
