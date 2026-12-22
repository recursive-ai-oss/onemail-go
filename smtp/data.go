package smtp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
)

// DataWriter takes the content of a message after DATA. It doubles the period
// at the start of a line (RFC 5321 section 4.5.2), a line being what follows
// CRLF, and changes nothing else.
type DataWriter struct {
	c         *Conn
	ctx       context.Context
	last, pen byte // the last two bytes written
	n         int64
	done      bool
}

// Data sends DATA. When the server does not answer 354 the writer is nil and
// the error a *[ReplyError] with the reply. The context serves the writer's
// calls too.
func (c *Conn) Data(ctx context.Context) (*DataWriter, Reply, error) {
	r, err := c.roundTrip(ctx, "DATA")
	if err != nil {
		return nil, r, err
	}
	if r.Code != 354 {
		return nil, r, &ReplyError{Kind: ErrCommand, Reply: r}
	}
	return c.dataWriter(ctx), r, nil
}

func (c *Conn) dataWriter(ctx context.Context) *DataWriter {
	return &DataWriter{c: c, ctx: ctx, last: '\n', pen: '\r'}
}

// Write implements io.Writer.
func (d *DataWriter) Write(p []byte) (int, error) {
	if d.done {
		return 0, errors.New("smtp: write after Finish")
	}
	written := 0
	for len(p) > 0 {
		if p[0] == '.' && d.pen == '\r' && d.last == '\n' {
			if err := d.c.w.Write(d.ctx, []byte{'.'}); err != nil {
				return written, err
			}
		}
		// Everything up to and including the next LF goes in one piece.
		n := bytes.IndexByte(p, '\n') + 1
		if n == 0 {
			n = len(p)
		}
		if err := d.c.w.Write(d.ctx, p[:n]); err != nil {
			return written, err
		}
		if n > 1 {
			d.pen = p[n-2]
		} else {
			d.pen = d.last
		}
		d.last = p[n-1]
		written += n
		d.n += int64(n)
		p = p[n:]
	}
	return written, nil
}

// Finish ends the data, adding a CRLF when the content does not end in one, and
// reads the server's reply. A writer that is not finished leaves the
// connection in the middle of a message: close it.
func (d *DataWriter) Finish() (Reply, error) {
	if d.done {
		return Reply{}, errors.New("smtp: Finish called twice")
	}
	d.done = true
	end := ".\r\n"
	if d.pen != '\r' || d.last != '\n' {
		end = "\r\n" + end
	}
	if err := d.c.w.WriteString(d.ctx, end); err != nil {
		return Reply{}, err
	}
	if err := d.c.w.Flush(d.ctx); err != nil {
		return Reply{}, err
	}
	return d.c.ReadReply(d.ctx)
}

// BDAT sends one chunk (RFC 3030) without reading the reply, so that chunks can
// be pipelined: read one reply with [Conn.ReadReply] for each.
func (c *Conn) BDAT(ctx context.Context, chunk []byte, last bool) error {
	line := "BDAT " + strconv.Itoa(len(chunk))
	if last {
		line += " LAST"
	}
	if err := c.w.WriteLine(ctx, line); err != nil {
		return err
	}
	if err := c.w.Write(ctx, chunk); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}

// Normalize returns data with every bare CR and bare LF turned into CRLF, as a
// Client sends it. Sign a message after this, not before. data itself is
// returned when there is nothing to change.
func Normalize(data []byte) []byte {
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			i++
		} else if data[i] == '\r' || data[i] == '\n' {
			var b bytes.Buffer
			b.Grow(len(data) + len(data)/32 + 2)
			io.Copy(&b, &crlfReader{r: bytes.NewReader(data)})
			return b.Bytes()
		}
	}
	return data
}

// crlfReader turns bare CR and LF into CRLF.
type crlfReader struct {
	r   io.Reader
	in  [16 << 10]byte
	out []byte
	buf []byte
	cr  bool // a CR has been read and not yet written
	err error
}

func (c *crlfReader) Read(p []byte) (int, error) {
	for len(c.out) == 0 {
		if c.err != nil {
			if c.cr && c.err == io.EOF {
				c.cr, c.out = false, append(c.buf[:0], '\r', '\n')
				break
			}
			return 0, c.err
		}
		n, err := c.r.Read(c.in[:])
		c.err = err
		out := c.appendCRLF(c.buf[:0], c.in[:n])
		c.buf, c.out = out, out
	}
	n := copy(p, c.out)
	c.out = c.out[n:]
	return n, nil
}

// appendCRLF appends in to dst, a line at a time, with bare CR and LF made
// CRLF. A CR that ends in is held until what follows it is known.
func (c *crlfReader) appendCRLF(dst, in []byte) []byte {
	if c.cr && len(in) > 0 {
		c.cr = false
		dst = append(dst, '\r', '\n')
		if in[0] == '\n' {
			in = in[1:]
		}
	}
	for len(in) > 0 {
		lf := bytes.IndexByte(in, '\n')
		line := in
		if lf >= 0 {
			line = in[:lf]
		}
		switch cr := bytes.IndexByte(line, '\r'); {
		case cr < 0 && lf < 0:
			return append(dst, line...)
		case cr < 0:
			dst = append(append(dst, line...), '\r', '\n')
			in = in[lf+1:]
		case lf >= 0 && cr == lf-1:
			dst = append(dst, in[:lf+1]...)
			in = in[lf+1:]
		case cr == len(in)-1:
			c.cr = true
			return append(dst, in[:cr]...)
		default:
			// A bare CR inside the line.
			dst = append(append(dst, in[:cr]...), '\r', '\n')
			in = in[cr+1:]
		}
	}
	return dst
}

// normalized reports whether data has no bare CR or LF.
func normalized(data []byte) bool {
	for len(data) > 0 {
		lf := bytes.IndexByte(data, '\n')
		if lf < 0 {
			return bytes.IndexByte(data, '\r') < 0
		}
		if cr := bytes.IndexByte(data[:lf], '\r'); cr < 0 || cr != lf-1 {
			return false
		}
		data = data[lf+1:]
	}
	return true
}
