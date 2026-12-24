package imap

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
	"recursiveai.org/go/onemail/sasl"
)

// Conn is the protocol layer of a connection: it writes commands and reads
// responses, and knows only what the wire needs, which is the capabilities,
// the tags and whether names are UTF-8. A Client is built on it.
//
// A Conn is not safe for concurrent use; Close may be called at any time.
// After an I/O error, a timeout, a cancellation, a limit or a protocol
// violation the stream cannot be followed, and every later call returns that
// first error.
type Conn struct {
	w        *wire.Conn
	src      *wireSource
	r        *Reader
	cfg      *config
	host     string
	port     int
	greeting *Response

	caps    []string // upper case, sorted
	fresh   bool     // caps were heard since the flag was cleared
	enabled []string
	utf8    bool // UTF8=ACCEPT or IMAP4rev2 was enabled
	tags    uint64
	mode    LiteralMode
	idleTag string
	queue   []*Response // read while waiting for something else
	held    *budget     // of the queue
	observe func(*Response)
}

type wireSource struct {
	w   *wire.Conn
	ctx context.Context
}

func (s *wireSource) line(int) ([]byte, error) {
	line, err := s.w.ReadRawLine(s.ctx)
	return slices.Clone(line), err
}

func (s *wireSource) Read(p []byte) (int, error) { return s.w.Read(s.ctx, p) }

func (s *wireSource) Buffered() int { return s.w.Buffered() }

// DialConn connects to a server, given as "host" or "host:port" (the port
// follows [WithSecurity]), and reads the greeting. It does not send STARTTLS
// by itself.
func DialConn(ctx context.Context, address string, opts ...Option) (*Conn, error) {
	cfg := newConfig(opts)
	if _, _, err := net.SplitHostPort(address); err != nil {
		port := "143"
		if cfg.security == TLS {
			port = "993"
		}
		address = net.JoinHostPort(strings.Trim(address, "[]"), port)
	}
	w, err := wire.Dial(ctx, address, cfg.wire)
	if err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(address)
	n, _ := strconv.Atoi(port)
	return open(ctx, w, &Conn{cfg: cfg, host: host, port: n})
}

// NewConn reads the greeting from a connection that is already open. host is
// the server's name, which its certificate is checked against. With [TLS]
// security a connection that is not a *tls.Conn is encrypted first.
func NewConn(ctx context.Context, nc net.Conn, host string, opts ...Option) (*Conn, error) {
	cfg := newConfig(opts)
	w := wire.New(nc, host, cfg.wire)
	if cfg.wire.ImplicitTLS && !w.Secure() {
		if err := w.StartTLS(ctx); err != nil {
			nc.Close()
			return nil, err
		}
	}
	c := &Conn{cfg: cfg, host: host}
	if a := nc.RemoteAddr(); a != nil {
		if _, p, err := net.SplitHostPort(a.String()); err == nil {
			c.port, _ = strconv.Atoi(p)
		}
	}
	return open(ctx, w, c)
}

func open(ctx context.Context, w *wire.Conn, c *Conn) (*Conn, error) {
	cfg := c.cfg
	c.w, c.src = w, &wireSource{w: w}
	c.r = newReader(c.src, cfg.limits)
	if cfg.noGreeting {
		return c, nil
	}
	g, err := c.ReadResponse(ctx)
	switch {
	case err != nil:
	case g.Kind == Untagged && (g.Status == "OK" || g.Status == "PREAUTH"):
		c.greeting = g
		return c, nil
	case g.Kind == Untagged && g.Status == "BYE":
		err = &CommandError{Response: g}
	default:
		err = ErrViolation
	}
	w.Close()
	return nil, err
}

// Greeting returns the server's first response, or nil with WithoutGreeting.
func (c *Conn) Greeting() *Response { return c.greeting }

// Close closes the connection without LOGOUT.
func (c *Conn) Close() error { return c.w.Close() }

// TLSState returns the state of the TLS session, and false on an unencrypted
// connection. A [sasl.Target] takes it, so that [sasl.Select] can bind the
// authentication to the session.
func (c *Conn) TLSState() (tls.ConnectionState, bool) { return c.w.TLSState() }

// Secure reports whether the connection is encrypted.
func (c *Conn) Secure() bool { return c.w.Secure() }

// ReadTimeout returns the longest wait for the server; zero means none.
func (c *Conn) ReadTimeout() time.Duration { return c.w.ReadTimeout() }

// WriteTimeout returns the longest time one write may take; zero means none.
func (c *Conn) WriteTimeout() time.Duration { return c.w.WriteTimeout() }

// Compressed reports whether DEFLATE is in use.
func (c *Conn) Compressed() bool { return c.w.Compressed() }

// UTF8 reports whether mailbox names and strings may be UTF-8.
func (c *Conn) UTF8() bool { return c.utf8 || c.onlyRev2() }

// Capabilities returns what the server last announced, in upper case and
// sorted. It is empty after STARTTLS or authentication until the server says
// again.
func (c *Conn) Capabilities() []string { return slices.Clone(c.caps) }

// HasCapability reports whether the server offers name, compared without
// regard to ASCII case. A server speaking IMAP4rev2 offers the extensions
// that revision took in (RFC 9051 appendix E) without listing them.
func (c *Conn) HasCapability(name string) bool {
	name = upper(name)
	if _, ok := slices.BinarySearch(c.caps, name); ok {
		return true
	}
	rev2 := c.onlyRev2() || slices.Contains(c.enabled, "IMAP4REV2")
	return rev2 && slices.Contains(rev2Extensions, name)
}

var rev2Extensions = []string{"BINARY", "ENABLE", "ESEARCH", "IDLE", "LIST-EXTENDED", "LIST-STATUS",
	"LITERAL-", "MOVE", "NAMESPACE", "SASL-IR", "SPECIAL-USE", "STATUS=SIZE", "UIDPLUS", "UNSELECT"}

func (c *Conn) onlyRev2() bool {
	_, rev2 := slices.BinarySearch(c.caps, "IMAP4REV2")
	_, rev1 := slices.BinarySearch(c.caps, "IMAP4REV1")
	return rev2 && !rev1
}

// SetLiteralHandler sets the handler for literals of FETCH responses; nil
// buffers them.
func (c *Conn) SetLiteralHandler(h LiteralHandler) { c.r.SetLiteralHandler(h) }

// ReadResponse reads the next response.
func (c *Conn) ReadResponse(ctx context.Context) (*Response, error) {
	if len(c.queue) > 0 {
		res := c.queue[0]
		c.queue = c.queue[1:]
		return res, nil
	}
	return c.receive(ctx)
}

// receive reads from the server and notes what the wire layer needs.
func (c *Conn) receive(ctx context.Context) (*Response, error) {
	if err := c.w.Err(); err != nil {
		return nil, err
	}
	c.src.ctx = ctx
	c.r.SetUTF8(c.UTF8())
	res, err := c.r.ReadResponse()
	if err != nil {
		// Wherever it happened, the next response cannot be found.
		err = c.w.Fail(err)
		c.w.Close()
		return nil, err
	}
	if caps, ok := res.Capabilities(); ok {
		for i := range caps {
			caps[i] = upper(caps[i])
		}
		slices.Sort(caps)
		c.caps, c.fresh = slices.Compact(caps), true
	}
	if res.Kind == Untagged && res.Name == "ENABLED" {
		for _, name := range atoms(res.Data) {
			name = upper(name)
			if !slices.Contains(c.enabled, name) && len(c.enabled) < 100 {
				c.enabled = append(c.enabled, name)
			}
			c.utf8 = c.utf8 || name == "UTF8=ACCEPT" || name == "IMAP4REV2"
		}
	}
	if c.observe != nil {
		c.observe(res)
	}
	return res, nil
}

// ReadLine returns the next line as it is, without its line end, and whether
// it ended in a bare LF. It is for syntax ReadResponse does not know.
func (c *Conn) ReadLine(ctx context.Context) (line []byte, bareLF bool, err error) {
	line, bareLF, err = c.w.ReadLine(ctx)
	return slices.Clone(line), bareLF, err
}

// WriteLine sends line and CRLF at once. A line holding CR, LF or NUL is
// refused.
func (c *Conn) WriteLine(ctx context.Context, line string) error {
	if err := c.w.WriteLine(ctx, line); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}

// StartCompression compresses both directions from here on, for a caller that
// has sent COMPRESS and read the OK itself; Compress does all of it. It fails
// with ErrViolation when input is already waiting, which was not compressed.
func (c *Conn) StartCompression(ctx context.Context) error { return c.w.Compress(ctx) }

// NextTag returns a tag not used before on this connection.
func (c *Conn) NextTag() string {
	c.tags++
	return "a" + strconv.FormatUint(c.tags, 10)
}

func (c *Conn) encoding() encoding {
	return encoding{
		utf8:        c.UTF8(),
		literalPlus: c.HasCapability("LITERAL+"),
		literalMin:  c.HasCapability("LITERAL-"),
		mode:        c.mode,
	}
}

// SetLiteralMode sets how literals added with LiteralAuto are announced,
// strings and mailbox names that need a literal included.
func (c *Conn) SetLiteralMode(m LiteralMode) { c.mode = m }

// Send writes a command without waiting for its completion, so that commands
// can be pipelined, and returns its tag. A synchronising literal waits for the
// server's go-ahead; sent is false when the server answered the command
// instead, and that answer is then the next to be read with ReadResponse.
func (c *Conn) Send(ctx context.Context, cmd *Command) (tag string, sent bool, err error) {
	tag = cmd.tag
	if tag == "" {
		tag = c.NextTag()
	}
	if err := c.w.Err(); err != nil {
		return tag, false, err
	}
	segments, err := cmd.encode(tag, c.encoding())
	if err != nil {
		return tag, false, err
	}
	for _, s := range segments {
		if err := c.writeText(ctx, s); err != nil {
			return tag, false, err
		}
		if s.literal == nil {
			continue
		}
		if s.sync {
			if err := c.w.Flush(ctx); err != nil {
				return tag, false, err
			}
			for {
				res, err := c.receive(ctx)
				if err != nil {
					return tag, false, err
				}
				if res.Kind == Continuation {
					break
				}
				if err := c.hold(res); err != nil {
					return tag, false, err
				}
				if res.Kind == Tagged && res.Tag == tag {
					return tag, false, nil
				}
			}
		}
		if err := c.writeLiteral(ctx, s); err != nil {
			return tag, false, err
		}
	}
	return tag, true, c.w.Flush(ctx)
}

// hold keeps a response read while waiting for something else.
func (c *Conn) hold(res *Response) error {
	if len(c.queue) == 0 {
		c.held = c.budget()
	}
	if !c.held.take(res) {
		return c.w.Fail(c.held.err())
	}
	c.queue = append(c.queue, res)
	return nil
}

func (c *Conn) writeText(ctx context.Context, s segment) error {
	at := 0
	for _, r := range s.secrets {
		if err := c.w.Write(ctx, s.text[at:r[0]]); err != nil {
			return err
		}
		if err := c.w.WriteSecret(ctx, s.text[r[0]:r[1]]); err != nil {
			return err
		}
		at = r[1]
	}
	return c.w.Write(ctx, s.text[at:])
}

func (c *Conn) writeLiteral(ctx context.Context, s segment) error {
	buf := make([]byte, min(s.size, 32<<10))
	for left := s.size; left > 0; {
		n, err := s.literal.Read(buf[:min(left, int64(len(buf)))])
		if n > 0 {
			write := c.w.Write
			if s.secret {
				write = c.w.WriteSecret
			}
			if err := write(ctx, buf[:n]); err != nil {
				return err
			}
			left -= int64(n)
		}
		if err != nil && left > 0 {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			// The server is owed bytes that will not come.
			c.w.Fail(err)
			c.w.Close()
			return err
		}
	}
	return nil
}

// Result is the outcome of a command.
type Result struct {
	// Completion is the tagged response. NO and BAD are results, not errors.
	Completion *Response
	// Untagged holds the other responses, in order.
	Untagged []*Response
}

// OK reports whether the command succeeded.
func (r *Result) OK() bool { return r.Completion.Status == "OK" }

// Execute sends a command and reads until its completion, collecting the
// untagged responses, within Limits.MaxItems and Limits.MaxResponse in all.
func (c *Conn) Execute(ctx context.Context, cmd *Command) (*Result, error) {
	res := &Result{}
	var err error
	kept := c.budget()
	res.Completion, err = c.ExecuteFunc(ctx, cmd, func(r *Response) {
		if kept.take(r) {
			res.Untagged = append(res.Untagged, r)
		}
	})
	if err == nil {
		err = kept.err()
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ExecuteFunc is Execute for a command of any size of answer: each untagged
// response is handed to each as it is read, and none is kept.
func (c *Conn) ExecuteFunc(ctx context.Context, cmd *Command, each func(*Response)) (*Response, error) {
	tag, _, err := c.Send(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return c.complete(ctx, tag, each)
}

// complete reads until the completion of tag.
func (c *Conn) complete(ctx context.Context, tag string, each func(*Response)) (*Response, error) {
	for {
		res, err := c.ReadResponse(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case res.Kind == Tagged && res.Tag == tag:
			return res, nil
		case res.Kind == Untagged && each != nil:
			each(res)
		}
	}
}

// StartTLS sends STARTTLS and, on OK, runs the handshake. It fails with
// ErrViolation, closing the connection, when the server has sent anything
// after the OK: such bytes arrived unprotected. The capabilities are
// forgotten.
func (c *Conn) StartTLS(ctx context.Context) (*Result, error) {
	res, err := c.Execute(ctx, NewCommand("STARTTLS"))
	if err != nil || !res.OK() {
		return res, err
	}
	if len(c.queue) > 0 {
		c.w.Close()
		return nil, c.w.Fail(ErrViolation)
	}
	if err := c.w.StartTLS(ctx); err != nil {
		return nil, err
	}
	c.caps, c.enabled, c.utf8 = nil, nil, false
	return res, nil
}

// Compress sends COMPRESS DEFLATE (RFC 4978) and, on OK, compresses both
// directions.
func (c *Conn) Compress(ctx context.Context) (*Result, error) {
	res, err := c.Execute(ctx, NewCommand("COMPRESS").Atom("DEFLATE"))
	if err != nil || !res.OK() {
		return res, err
	}
	if err := c.w.Compress(ctx); err != nil {
		return nil, err
	}
	return res, nil
}

func (c *Conn) mayUseSecrets() error {
	if !c.w.Secure() && !c.cfg.allowInsecure {
		return ErrInsecureAuth
	}
	return nil
}

// Login sends LOGIN. It is refused without TLS unless AllowInsecureAuth was
// given, and when the server announces LOGINDISABLED.
func (c *Conn) Login(ctx context.Context, user, password string) (*Result, error) {
	if err := c.mayUseSecrets(); err != nil {
		return nil, err
	}
	if c.HasCapability("LOGINDISABLED") {
		return nil, ErrLoginDisabled
	}
	c.fresh = false
	res, err := c.Execute(ctx, NewCommand("LOGIN").String(user).Secret(password))
	if err == nil && res.OK() && !c.fresh {
		c.caps = nil // RFC 9051 section 6.2: they may have changed
	}
	return res, err
}

// Authenticate runs a SASL exchange with AUTHENTICATE, sending the initial
// response with the command when the server offers SASL-IR (RFC 4959). A
// challenge that cannot be answered cancels the exchange and is returned as
// the error.
func (c *Conn) Authenticate(ctx context.Context, m sasl.Mechanism) (*Result, error) {
	info := m.Info()
	if !info.Cleartext {
		if err := c.mayUseSecrets(); err != nil {
			return nil, err
		}
	}
	if !isWord(info.Name) {
		return nil, argumentError("not a mechanism name")
	}
	if err := c.w.Err(); err != nil {
		return nil, err
	}
	initial, err := m.Start()
	if err != nil {
		return nil, err
	}
	tag := c.NextTag()
	line := tag + " AUTHENTICATE " + info.Name
	pending := initial != nil
	if pending && c.HasCapability("SASL-IR") {
		pending = false
		line += " "
		if len(initial) == 0 {
			line += "="
		}
	}
	if err := c.w.WriteString(ctx, line); err != nil {
		return nil, err
	}
	if initial != nil && !pending {
		if err := c.w.WriteSecret(ctx, base64.StdEncoding.AppendEncode(nil, initial)); err != nil {
			return nil, err
		}
	}
	c.fresh = false
	send := func(secret []byte, plain string) error {
		if err := c.w.WriteSecret(ctx, secret); err != nil {
			return err
		}
		if err := c.w.WriteString(ctx, plain+"\r\n"); err != nil {
			return err
		}
		return c.w.Flush(ctx)
	}
	if err := send(nil, ""); err != nil {
		return nil, err
	}
	result, kept := &Result{}, c.budget()
	var failed error
	for rounds := 0; ; rounds++ {
		res, err := c.ReadResponse(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case res.Kind == Untagged:
			if kept.take(res) {
				result.Untagged = append(result.Untagged, res)
			}
		case res.Kind == Continuation:
			if failed != nil || rounds > 100 {
				err := c.w.Fail(ErrViolation)
				c.w.Close()
				return nil, err
			}
			var answer []byte
			if pending {
				answer, pending = initial, false
			} else {
				var challenge []byte
				if challenge, err = base64.StdEncoding.DecodeString(strings.TrimRight(res.Text, " ")); err != nil {
					failed = sasl.ErrExchange
				} else {
					answer, failed = m.Next(challenge)
				}
			}
			if errors.Is(failed, sasl.ErrServerProof) {
				c.w.Close()
				return nil, failed
			}
			if failed != nil {
				err = send(nil, "*")
			} else {
				err = send(base64.StdEncoding.AppendEncode(nil, answer), "")
			}
			if err != nil {
				return nil, err
			}
		case res.Tag == tag:
			if failed != nil {
				// A server that takes a cancelled exchange for a success is
				// signed in where the client is not.
				if res.Status == "OK" {
					c.w.Close()
				}
				return nil, failed
			}
			result.Completion = res
			if result.OK() {
				err := m.Done()
				if pending {
					err = fmt.Errorf("%w: success before the credentials were sent", sasl.ErrExchange)
				}
				if err != nil {
					// The server says yes to an exchange that is not complete.
					c.w.Close()
					return nil, err
				}
				if !c.fresh {
					c.caps = nil
				}
			}
			return result, nil
		}
	}
}

// IdleStart sends IDLE and waits for the server to accept it. A nil completion
// means the server is idling: read what it reports with ReadResponse and end
// with IdleDone. Otherwise the server refused.
func (c *Conn) IdleStart(ctx context.Context) (completion *Response, err error) {
	tag, _, err := c.Send(ctx, NewCommand("IDLE"))
	if err != nil {
		return nil, err
	}
	var before []*Response
	kept := c.budget()
	for {
		res, err := c.ReadResponse(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case res.Kind == Continuation:
			c.idleTag = tag
			c.queue = append(before, c.queue...)
			return nil, nil
		case res.Kind == Tagged && res.Tag == tag:
			c.queue = append(before, c.queue...)
			return res, nil
		case res.Kind == Untagged && kept.take(res):
			before = append(before, res)
		}
	}
}

// IdleDone sends DONE and reads the completion of IDLE.
func (c *Conn) IdleDone(ctx context.Context) (*Result, error) {
	if c.idleTag == "" {
		return nil, argumentError("not idling")
	}
	if err := c.writeDone(ctx); err != nil {
		return nil, err
	}
	tag := c.idleTag
	c.idleTag = ""
	res := &Result{}
	var err error
	kept := c.budget()
	res.Completion, err = c.complete(ctx, tag, func(r *Response) {
		if kept.take(r) {
			res.Untagged = append(res.Untagged, r)
		}
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (c *Conn) writeDone(ctx context.Context) error {
	if err := c.w.WriteString(ctx, "DONE\r\n"); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}
