package wire

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/onemail/item"
)

const (
	initialBuffer = 4 << 10
	writeBuffer   = 32 << 10
	writeChunk    = 64 << 10
	readAhead     = 64 << 10 // buffer of a connection that reads long literals
)

// Conn is a connection to a mail server. One goroutine may read while another
// writes; otherwise it is not safe for concurrent use. Close may be called at
// any time.
//
// After an I/O error, a timeout, a cancellation, a limit or a protocol
// violation the stream cannot be resynchronised: every later call returns that
// first error.
type Conn struct {
	nc   net.Conn
	cfg  Config
	host string
	lim  Limits

	src    io.Reader // nc, or the inflater over it
	buf    []byte
	r, w   int
	out    []byte
	zw     *flate.Writer
	zout   []byte // compressed bytes not yet written
	secure bool
	wctx   context.Context // of the write in progress

	readTimeout  atomic.Int64
	writeTimeout time.Duration

	mu     sync.Mutex
	broken error
}

// New returns a Conn over an open connection. host is the server's name, used
// to verify its certificate when the configuration names none. A *tls.Conn
// counts as encrypted. New does not read or write, whatever ImplicitTLS says.
func New(nc net.Conn, host string, cfg Config) *Conn {
	c := &Conn{nc: nc, cfg: cfg, host: host, lim: cfg.Limits.WithDefaults(), src: nc}
	c.readTimeout.Store(int64(timeout(cfg.ReadTimeout, DefaultReadTimeout)))
	c.writeTimeout = timeout(cfg.WriteTimeout, DefaultWriteTimeout)
	_, c.secure = nc.(*tls.Conn)
	return c
}

// Dial connects to address, a host and port, and runs the TLS handshake at once
// when the configuration says ImplicitTLS.
func Dial(ctx context.Context, address string, cfg Config) (*Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrArgument, err)
	}
	dctx := ctx
	if d := timeout(cfg.ConnectTimeout, DefaultConnectTimeout); d > 0 {
		var cancel context.CancelFunc
		dctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	dial := cfg.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	nc, err := dial(dctx, "tcp", address)
	if err != nil {
		return nil, connectError(ctx, dctx, err)
	}
	c := New(nc, host, cfg)
	if cfg.ImplicitTLS {
		if err := c.handshake(ctx, dctx); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// connectError tells the caller's cancellation and the connect timeout from
// other failures.
func connectError(parent, bounded context.Context, err error) error {
	if perr := parent.Err(); perr != nil {
		return perr
	}
	if bounded.Err() != nil {
		return fmt.Errorf("onemail: connecting: %w", os.ErrDeadlineExceeded)
	}
	return err
}

// Limits returns the limits in force, defaults filled in.
func (c *Conn) Limits() Limits { return c.lim }

// Secure reports whether the connection is encrypted.
func (c *Conn) Secure() bool { return c.secure }

// TLSState returns the state of the TLS session, and false without one.
func (c *Conn) TLSState() (tls.ConnectionState, bool) {
	if tc, ok := c.nc.(*tls.Conn); ok {
		return tc.ConnectionState(), true
	}
	return tls.ConnectionState{}, false
}

// Compressed reports whether DEFLATE is in use.
func (c *Conn) Compressed() bool { return c.zw != nil }

// Err returns the error that made the connection unusable, or nil.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.broken
}

// Fail makes the connection unusable with err, unless it already is, and
// returns the error in force. Protocol readers call it when a response cannot
// be followed.
func (c *Conn) Fail(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken == nil {
		c.broken = err
	}
	return c.broken
}

// Close closes the connection without writing anything.
func (c *Conn) Close() error {
	c.Fail(net.ErrClosed)
	return c.nc.Close()
}

// ReadTimeout returns the longest wait for the server; zero means none.
func (c *Conn) ReadTimeout() time.Duration { return time.Duration(c.readTimeout.Load()) }

// WriteTimeout returns the longest time one write may take; zero means none.
func (c *Conn) WriteTimeout() time.Duration { return c.writeTimeout }

// SetReadTimeout changes the read timeout; zero or less means none. IDLE needs
// a long one.
func (c *Conn) SetReadTimeout(d time.Duration) { c.readTimeout.Store(int64(max(d, 0))) }

// StartTLS encrypts the connection, after the protocol's own acknowledgement of
// STARTTLS has been read. It refuses, and fails the connection, when bytes
// beyond that acknowledgement have already arrived: someone on the path can
// append plaintext to it and have it read as part of the encrypted session.
func (c *Conn) StartTLS(ctx context.Context) error {
	if err := c.Err(); err != nil {
		return err
	}
	switch {
	case c.secure:
		return fmt.Errorf("%w: the connection is already encrypted", ErrArgument)
	case c.zw != nil:
		return fmt.Errorf("%w: TLS cannot start inside compression", ErrArgument)
	case c.r != c.w:
		err := c.Fail(fmt.Errorf("%w: data received ahead of the TLS handshake", ErrViolation))
		c.nc.Close()
		return err
	}
	if err := c.Flush(ctx); err != nil {
		return err
	}
	hctx := ctx
	if d := timeout(c.cfg.ConnectTimeout, DefaultConnectTimeout); d > 0 {
		var cancel context.CancelFunc
		hctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	return c.handshake(ctx, hctx)
}

func (c *Conn) handshake(parent, bounded context.Context) error {
	var conf *tls.Config
	if c.cfg.TLS != nil {
		conf = c.cfg.TLS.Clone()
	} else {
		conf = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if conf.ServerName == "" {
		conf.ServerName = c.host
	}
	tc := tls.Client(&tlsSocket{c.nc, bufio.NewReaderSize(c.nc, readAhead)}, conf)
	// Deadlines of earlier reads and writes must not cut the handshake short.
	c.nc.SetDeadline(time.Time{})
	if err := tc.HandshakeContext(bounded); err != nil {
		c.nc.Close()
		if parent.Err() != nil || bounded.Err() != nil {
			return c.Fail(connectError(parent, bounded, err))
		}
		return c.Fail(&TLSError{Err: err})
	}
	c.nc, c.src, c.secure = tc, tc, true
	return nil
}

// tlsSocket is what TLS reads from: a buffer over the connection, so that the
// records that have arrived are taken in fewer system calls.
type tlsSocket struct {
	net.Conn
	r *bufio.Reader
}

func (s *tlsSocket) Read(p []byte) (int, error) { return s.r.Read(p) }

// Compress puts raw DEFLATE (RFC 1951) around both directions, as COMPRESS does
// (RFC 4978). Like StartTLS it refuses when input is already buffered.
func (c *Conn) Compress(ctx context.Context) error {
	if err := c.Err(); err != nil {
		return err
	}
	if c.zw != nil {
		return fmt.Errorf("%w: the connection is already compressed", ErrArgument)
	}
	if c.r != c.w {
		return c.Fail(fmt.Errorf("%w: data received ahead of compression", ErrViolation))
	}
	if err := c.Flush(ctx); err != nil {
		return err
	}
	zw, err := flate.NewWriter(compressedWriter{c}, flate.DefaultCompression)
	if err != nil {
		return err
	}
	c.zw, c.src = zw, flate.NewReader(c.nc)
	return nil
}

// ioError classifies a failed read or write.
func (c *Conn) ioError(ctx context.Context, err error) error {
	var ne net.Error
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.As(err, &ne) && ne.Timeout():
	default:
		err = fmt.Errorf("%w: %w", ErrClosed, err)
	}
	return c.Fail(err)
}

// watch ends a blocked call when ctx is done, by moving its deadline into the
// past. The returned function must be called after the call.
func watch(ctx context.Context, set func(time.Time) error) (stop func()) {
	if ctx.Done() == nil {
		return func() {}
	}
	done := make(chan struct{})
	cancel := context.AfterFunc(ctx, func() {
		set(time.Unix(1, 0))
		close(done)
	})
	return func() {
		if !cancel() {
			<-done // so that it cannot spoil a later deadline
		}
	}
}

func deadline(d time.Duration) time.Time {
	if d <= 0 {
		return time.Time{}
	}
	return time.Now().Add(d)
}

// receive reads from the connection once, under the read timeout.
func (c *Conn) receive(ctx context.Context, p []byte) (int, error) {
	if err := c.Err(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, c.Fail(err)
	}
	if err := c.nc.SetReadDeadline(deadline(time.Duration(c.readTimeout.Load()))); err != nil {
		return 0, c.ioError(ctx, err)
	}
	stop := watch(ctx, c.nc.SetReadDeadline)
	defer stop()
	for range 100 {
		n, err := c.src.Read(p)
		if n > 0 {
			return n, nil // an error with data comes again on the next read
		}
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, c.ioError(ctx, err)
		}
	}
	return 0, c.ioError(ctx, io.ErrNoProgress)
}

// fill reads more bytes behind those buffered, growing the buffer when it is
// full.
func (c *Conn) fill(ctx context.Context) error {
	if c.r > 0 && (c.r == c.w || c.w == len(c.buf)) {
		c.w = copy(c.buf, c.buf[c.r:c.w])
		c.r = 0
	}
	if c.w == len(c.buf) {
		grown := make([]byte, max(initialBuffer, 2*len(c.buf)))
		copy(grown, c.buf[:c.w])
		c.buf = grown
	}
	n, err := c.receive(ctx, c.buf[c.w:])
	c.w += n
	return err
}

func (c *Conn) trace(sent bool, data []byte) {
	if c.cfg.Trace != nil && len(data) > 0 {
		c.cfg.Trace(sent, data)
	}
}

// take consumes n buffered bytes.
func (c *Conn) take(n int) []byte {
	b := c.buf[c.r : c.r+n]
	c.r += n
	c.trace(false, b)
	return b
}

// ReadRawLine returns the next line with its line end, which is LF with or
// without CR before it. The bytes are valid until the next read.
func (c *Conn) ReadRawLine(ctx context.Context) ([]byte, error) {
	if err := c.Err(); err != nil {
		return nil, err
	}
	scanned := 0
	for {
		if i := bytes.IndexByte(c.buf[c.r+scanned:c.w], '\n'); i >= 0 {
			n := scanned + i + 1
			content := n - 1
			if content > 0 && c.buf[c.r+content-1] == '\r' {
				content--
			}
			if content > c.lim.Line {
				return nil, c.lineTooLong()
			}
			return c.take(n), nil
		}
		scanned = c.w - c.r
		// One byte more than the limit may be the CR of the line end.
		if scanned-1 > c.lim.Line {
			return nil, c.lineTooLong()
		}
		if err := c.fill(ctx); err != nil {
			return nil, err
		}
	}
}

func (c *Conn) lineTooLong() error {
	return c.Fail(&item.LimitError{Limit: "line length", Max: int64(c.lim.Line)})
}

// ReadLine returns the next line without its line end, and whether it ended in
// a bare LF. The bytes are valid until the next read.
func (c *Conn) ReadLine(ctx context.Context) (line []byte, bareLF bool, err error) {
	line, err = c.ReadRawLine(ctx)
	if err != nil {
		return nil, false, err
	}
	line = line[:len(line)-1]
	if n := len(line); n > 0 && line[n-1] == '\r' {
		return line[:n-1], false, nil
	}
	return line, true, nil
}

// Read reads up to len(p) bytes, waiting only when none are buffered.
func (c *Conn) Read(ctx context.Context, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, c.Err()
	}
	if c.r == c.w {
		if err := c.Err(); err != nil {
			return 0, err
		}
		// A long read goes past the buffer. Without TLS a longer one is
		// worth it: the middle of a literal is then read together with what
		// follows it, in a third of the system calls. A TLS connection
		// gives one record a call, so buffering would only add a copy.
		if len(p) >= readAhead || len(p) >= initialBuffer && (c.secure || c.zw != nil) {
			n, err := c.receive(ctx, p)
			c.trace(false, p[:n])
			return n, err
		}
		if len(p) >= initialBuffer && len(c.buf) < readAhead {
			c.buf, c.r, c.w = make([]byte, readAhead), 0, 0
		}
		if err := c.fill(ctx); err != nil {
			return 0, err
		}
	}
	n := copy(p, c.buf[c.r:c.w])
	c.take(n)
	return n, nil
}

// Buffered returns the number of bytes received and not yet read.
func (c *Conn) Buffered() int { return c.w - c.r }

// Literal returns a reader of the next n bytes, a literal the server has
// announced. It must be read to its end or closed before anything else is read.
func (c *Conn) Literal(ctx context.Context, n int64) (*Literal, error) {
	if err := c.Err(); err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, c.Fail(fmt.Errorf("%w: negative literal size", ErrViolation))
	}
	if n > c.lim.Literal {
		return nil, c.Fail(&item.LimitError{Limit: "literal size", Max: c.lim.Literal})
	}
	return &Literal{c: c, ctx: ctx, n: n}, nil
}

// Literal reads the bytes of one literal.
type Literal struct {
	c   *Conn
	ctx context.Context
	n   int64
}

// Remaining returns the number of bytes not yet read.
func (l *Literal) Remaining() int64 { return l.n }

// Read implements io.Reader.
func (l *Literal) Read(p []byte) (int, error) {
	if l.n == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.c.Read(l.ctx, p)
	l.n -= int64(n)
	return n, err
}

// Close discards what was not read.
func (l *Literal) Close() error {
	err := l.c.Skip(l.ctx, l.n)
	l.n = 0
	return err
}

// Skip discards the next n bytes.
func (c *Conn) Skip(ctx context.Context, n int64) error {
	for n > 0 {
		if c.r == c.w {
			if err := c.fill(ctx); err != nil {
				return err
			}
		}
		k := int(min(n, int64(c.w-c.r)))
		c.take(k)
		n -= int64(k)
	}
	return c.Err()
}

// Pending returns the number of bytes written and not yet flushed.
func (c *Conn) Pending() int { return len(c.out) }

// Write queues p. Large writes go to the network at once.
func (c *Conn) Write(ctx context.Context, p []byte) error {
	if err := c.Err(); err != nil {
		return err
	}
	c.trace(true, p)
	return c.queue(ctx, p)
}

// WriteSecret queues bytes that the trace shows as asterisks.
func (c *Conn) WriteSecret(ctx context.Context, p []byte) error {
	if err := c.Err(); err != nil {
		return err
	}
	if c.cfg.Trace != nil {
		c.trace(true, bytes.Repeat([]byte{'*'}, len(p)))
	}
	return c.queue(ctx, p)
}

// WriteString queues s.
func (c *Conn) WriteString(ctx context.Context, s string) error {
	return c.Write(ctx, []byte(s))
}

// WriteLine queues the parts and CRLF. A part holding CR, LF or NUL is refused
// and nothing is queued.
func (c *Conn) WriteLine(ctx context.Context, parts ...string) error {
	n := 2
	for _, p := range parts {
		if err := CheckArgument(p); err != nil {
			return err
		}
		n += len(p)
	}
	line := make([]byte, 0, n)
	for _, p := range parts {
		line = append(line, p...)
	}
	return c.Write(ctx, append(line, '\r', '\n'))
}

func (c *Conn) queue(ctx context.Context, p []byte) error {
	if len(c.out)+len(p) <= writeBuffer {
		c.out = append(c.out, p...)
		return nil
	}
	if err := c.send(ctx, c.out); err != nil {
		return err
	}
	c.out = c.out[:0]
	if len(p) <= writeBuffer {
		c.out = append(c.out, p...)
		return nil
	}
	return c.send(ctx, p)
}

// Flush sends what is queued.
func (c *Conn) Flush(ctx context.Context) error {
	if err := c.Err(); err != nil {
		return err
	}
	if err := c.send(ctx, c.out); err != nil {
		return err
	}
	c.out = c.out[:0]
	if c.zw != nil {
		stop := watch(ctx, c.nc.SetWriteDeadline)
		defer stop()
		c.wctx = ctx
		if err := c.zw.Flush(); err != nil {
			return c.ioError(ctx, err)
		}
		if err := c.sendCompressed(); err != nil {
			return c.ioError(ctx, err)
		}
	}
	return nil
}

// send writes p to the network, through the compressor when there is one.
func (c *Conn) send(ctx context.Context, p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return c.Fail(err)
	}
	stop := watch(ctx, c.nc.SetWriteDeadline)
	defer stop()
	c.wctx = ctx
	var w io.Writer = deadlineWriter{c}
	if c.zw != nil {
		w = c.zw
	}
	for len(p) > 0 {
		k := min(len(p), writeChunk)
		if _, err := w.Write(p[:k]); err != nil {
			return c.ioError(ctx, err)
		}
		p = p[k:]
	}
	return nil
}

// compressedWriter gathers what the compressor gives out, which comes in small
// pieces, so that a flush reaches the network in one write. A server may take a
// command for finished while the rest of its compressed bytes are still on the
// way, and then wait on them instead of doing its work.
type compressedWriter struct{ c *Conn }

func (w compressedWriter) Write(p []byte) (int, error) {
	w.c.zout = append(w.c.zout, p...)
	if len(w.c.zout) >= writeChunk {
		if err := w.c.sendCompressed(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (c *Conn) sendCompressed() error {
	if len(c.zout) == 0 {
		return nil
	}
	_, err := deadlineWriter{c}.Write(c.zout)
	c.zout = c.zout[:0]
	return err
}

// deadlineWriter gives each write its own deadline.
type deadlineWriter struct{ c *Conn }

func (w deadlineWriter) Write(p []byte) (int, error) {
	if err := w.c.nc.SetWriteDeadline(deadline(w.c.writeTimeout)); err != nil {
		return 0, err
	}
	// The deadline just set may have overtaken a cancellation's.
	if err := w.c.wctx.Err(); err != nil {
		return 0, err
	}
	return w.c.nc.Write(p)
}
