package pop3

import (
	"context"
	"crypto/md5"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/sasl"
)

// Conn is a connection to a POP3 server, with nothing done unasked: not even
// the greeting is read. It is not safe for concurrent use.
type Conn struct {
	w         *wire.Conn
	cfg       *config
	host      string
	port      int
	caps      *Capabilities
	greeting  *Response
	timestamp string
	body      *DotReader // the multi-line response being read
	utf8      bool
}

// withPort adds the security's port to an address that has none.
func withPort(address string, s Security) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	port := "110"
	if s == TLS {
		port = "995"
	}
	return net.JoinHostPort(strings.Trim(address, "[]"), port)
}

// DialConn connects to a server, given as "host" or "host:port". With
// [WithSecurity] [TLS] the handshake runs at once.
func DialConn(ctx context.Context, address string, opts ...Option) (*Conn, error) {
	return dial(ctx, address, newConfig(opts))
}

func dial(ctx context.Context, address string, cfg *config) (*Conn, error) {
	address = withPort(address, cfg.security)
	w, err := wire.Dial(ctx, address, cfg.wire)
	if err != nil {
		return nil, err
	}
	host, port, _ := net.SplitHostPort(address)
	n, _ := strconv.Atoi(port)
	return &Conn{w: w, cfg: cfg, host: host, port: n}, nil
}

// NewConn uses a connection the caller has opened. host is the server's name,
// which its certificate is checked against. A *tls.Conn counts as encrypted.
// Nothing is read or written, whatever the security option says.
func NewConn(nc net.Conn, host string, opts ...Option) *Conn {
	return newConn(nc, host, newConfig(opts))
}

func newConn(nc net.Conn, host string, cfg *config) *Conn {
	c := &Conn{w: wire.New(nc, host, cfg.wire), cfg: cfg, host: host}
	if a := nc.RemoteAddr(); a != nil {
		if _, p, err := net.SplitHostPort(a.String()); err == nil {
			c.port, _ = strconv.Atoi(p)
		}
	}
	return c
}

// Close closes the connection without saying QUIT, so nothing is deleted.
func (c *Conn) Close() error { return c.w.Close() }

// Err returns the error that made the connection unusable, or nil.
func (c *Conn) Err() error { return c.w.Err() }

// Secure reports whether the connection is encrypted.
func (c *Conn) Secure() bool { return c.w.Secure() }

// TLSState returns the state of the TLS session, and false without one.
func (c *Conn) TLSState() (tls.ConnectionState, bool) { return c.w.TLSState() }

// ReadTimeout returns the longest wait for the server; zero means none.
func (c *Conn) ReadTimeout() time.Duration { return c.w.ReadTimeout() }

// WriteTimeout returns the longest time one write may take; zero means none.
func (c *Conn) WriteTimeout() time.Duration { return c.w.WriteTimeout() }

// SetReadTimeout changes the read timeout; zero or less means none.
func (c *Conn) SetReadTimeout(d time.Duration) { c.w.SetReadTimeout(d) }

// Capabilities returns what the last [Conn.Capa] announced: nil before one,
// after STLS, and when the server refused it.
func (c *Conn) Capabilities() *Capabilities { return c.caps }

// Greeting returns the server's first line, reading it on the first call. Call
// it before any command. Whatever its status, it is not an error.
func (c *Conn) Greeting(ctx context.Context) (Response, error) {
	if c.greeting != nil {
		return *c.greeting, nil
	}
	r, err := c.ReadResponse(ctx)
	if err != nil {
		return r, err
	}
	c.greeting, c.timestamp = &r, apopTimestamp(r.Text)
	return r, nil
}

// APOPTimestamp returns the timestamp of the greeting, angle brackets
// included, or "" when there is none that APOP may use.
func (c *Conn) APOPTimestamp() string { return c.timestamp }

// apopTimestamp finds a msg-id (RFC 1939 section 7). Only printable ASCII with
// an "@" is taken: anything looser helps an attacker choose colliding
// challenges that reveal the password.
func apopTimestamp(text string) string {
	i := strings.IndexByte(text, '<')
	if i < 0 {
		return ""
	}
	n := strings.IndexByte(text[i:], '>')
	if n < 0 {
		return ""
	}
	s := text[i : i+n+1]
	for j := range len(s) {
		if s[j] <= ' ' || s[j] >= 0x7f {
			return ""
		}
	}
	if !strings.Contains(s, "@") {
		return ""
	}
	return s
}

// idle refuses to go on while a multi-line response has not been read.
func (c *Conn) idle() error {
	if c.body != nil && c.body.err == nil {
		return argumentError("the last multi-line response has not been read to its end")
	}
	return c.w.Err()
}

// ReadResponse reads one status line.
func (c *Conn) ReadResponse(ctx context.Context) (Response, error) {
	if err := c.idle(); err != nil {
		return Response{}, err
	}
	line, bare, err := c.w.ReadLine(ctx)
	if err != nil {
		return Response{}, err
	}
	return parseResponse(line, bare), nil
}

func commandLine(verb, args string) (string, error) {
	if err := wire.CheckArgument(verb); err != nil {
		return "", err
	}
	if err := wire.CheckArgument(args); err != nil {
		return "", err
	}
	if args != "" {
		return verb + " " + args, nil
	}
	return verb, nil
}

// Queue writes a command without sending it yet; see [Conn.Flush]. With
// PIPELINING a caller queues several and then reads one response for each
// (RFC 2449 section 6.6). args may be empty.
func (c *Conn) Queue(ctx context.Context, verb, args string) error {
	line, err := commandLine(verb, args)
	if err != nil {
		return err
	}
	return c.w.WriteLine(ctx, line)
}

// Flush sends what is queued.
func (c *Conn) Flush(ctx context.Context) error { return c.w.Flush(ctx) }

// Send queues a command and sends it, without reading the response.
func (c *Conn) Send(ctx context.Context, verb, args string) error {
	if err := c.Queue(ctx, verb, args); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}

// Command sends a command and reads its status line. Whatever the status, it is
// not an error.
func (c *Conn) Command(ctx context.Context, verb, args string) (Response, error) {
	if err := c.idle(); err != nil {
		return Response{}, err
	}
	if err := c.Send(ctx, verb, args); err != nil {
		return Response{}, err
	}
	return c.ReadResponse(ctx)
}

// command is Command with any status but +OK made an error of the kind.
func (c *Conn) command(ctx context.Context, verb, args string, kind error) (Response, error) {
	r, err := c.Command(ctx, verb, args)
	if err != nil {
		return r, err
	}
	return r, c.check(r, kind)
}

func (c *Conn) check(r Response, kind error) error {
	switch r.Status {
	case OK:
		return nil
	case Err:
		return &ResponseError{Kind: kind, Response: r}
	}
	return c.w.Fail(fmt.Errorf("%w: neither +OK nor -ERR", ErrViolation))
}

// ReadMultiline reads a status line and, after +OK, gives the body that
// follows. The body is nil after anything else. Use it for commands sent with
// Queue or Send.
func (c *Conn) ReadMultiline(ctx context.Context) (Response, *DotReader, error) {
	r, err := c.ReadResponse(ctx)
	if err != nil || r.Status != OK {
		return r, nil, err
	}
	c.body = &DotReader{c: c, ctx: ctx}
	return r, c.body, nil
}

// Multiline sends a command whose +OK is followed by a body, such as RETR or
// TOP. ctx also bounds the reading of the body.
func (c *Conn) Multiline(ctx context.Context, verb, args string) (Response, *DotReader, error) {
	if err := c.idle(); err != nil {
		return Response{}, nil, err
	}
	if err := c.Send(ctx, verb, args); err != nil {
		return Response{}, nil, err
	}
	return c.ReadMultiline(ctx)
}

// lines reads the lines of a listing into f, at most most of them and no more
// than the response limit in all. Listings are made by the server, so a bare LF
// is taken as a line end.
func (c *Conn) lines(ctx context.Context, most int, f func(line []byte)) error {
	lim := c.w.Limits()
	for n, size := 0, 0; ; n++ {
		line, _, err := c.w.ReadLine(ctx)
		if err != nil {
			return err
		}
		if len(line) > 0 && line[0] == '.' {
			if len(line) == 1 {
				return nil
			}
			line = line[1:]
		}
		if size += len(line) + 2; size > lim.Response {
			return c.w.Fail(&item.LimitError{Limit: "response size", Max: int64(lim.Response)})
		}
		if n >= most {
			return c.w.Fail(&item.LimitError{Limit: "listing lines", Max: int64(most)})
		}
		f(line)
	}
}

// listing sends a command answered by a listing.
func (c *Conn) listing(ctx context.Context, verb string, most int, f func(line []byte)) error {
	if _, err := c.command(ctx, verb, "", ErrCommand); err != nil {
		return err
	}
	return c.lines(ctx, most, f)
}

// Capa asks for the server's capabilities (RFC 2449) and records them. A server
// without CAPA answers -ERR, which is a *[ResponseError].
func (c *Conn) Capa(ctx context.Context) (*Capabilities, error) {
	c.caps = nil
	var lines []string
	err := c.listing(ctx, "CAPA", c.w.Limits().ReplyLines, func(l []byte) { lines = append(lines, string(l)) })
	if err != nil {
		return nil, err
	}
	c.caps = parseCapabilities(lines)
	return c.caps, nil
}

// number reads a non-negative decimal number.
func number(s string) (int64, bool) {
	if s == "" || s[0] == '+' || s[0] == '-' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// numbered reads "number value ...", the form of STAT, LIST and UIDL answers.
func numbered(s string) (int, string, bool) {
	f := strings.Fields(s)
	if len(f) < 2 {
		return 0, "", false
	}
	n, ok := number(f[0])
	if !ok || n > int64(maxInt) {
		return 0, "", false
	}
	return int(n), f[1], true
}

const maxInt = int(^uint(0) >> 1)

func unreadable(verb string) error {
	return fmt.Errorf("%w: unreadable %s answer", ErrViolation, verb)
}

// Stat returns the number of messages and their total size in bytes.
func (c *Conn) Stat(ctx context.Context) (count int, size int64, err error) {
	r, err := c.command(ctx, "STAT", "", ErrCommand)
	if err != nil {
		return 0, 0, err
	}
	count, v, ok := numbered(r.Text)
	if size, ok = sizeOf(v, ok); !ok {
		return 0, 0, unreadable("STAT")
	}
	return count, size, nil
}

func sizeOf(s string, ok bool) (int64, bool) {
	n, good := number(s)
	return n, ok && good
}

// ListEntry is a message and its size, from LIST.
type ListEntry struct {
	Number int
	Size   int64
}

// UIDEntry is a message and its unique id, from UIDL. The id stays the same
// from one session to the next; the number does not.
type UIDEntry struct {
	Number int
	UID    string
}

// List returns the size of every message.
func (c *Conn) List(ctx context.Context) ([]ListEntry, error) {
	out := []ListEntry{}
	good := true
	err := c.listing(ctx, "LIST", c.w.Limits().Items, func(l []byte) {
		n, v, ok := numbered(string(l))
		size, ok := sizeOf(v, ok)
		good = good && ok
		if ok {
			out = append(out, ListEntry{n, size})
		}
	})
	if err == nil && !good {
		err = unreadable("LIST")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UIDL returns the unique id of every message (RFC 1939 section 7).
func (c *Conn) UIDL(ctx context.Context) ([]UIDEntry, error) {
	out := []UIDEntry{}
	good := true
	err := c.listing(ctx, "UIDL", c.w.Limits().Items, func(l []byte) {
		n, v, ok := numbered(string(l))
		good = good && ok
		if ok {
			out = append(out, UIDEntry{n, v})
		}
	})
	if err == nil && !good {
		err = unreadable("UIDL")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpgradeTLS runs the TLS handshake on the connection, for a caller that has
// sent STLS itself and read the reply. It refuses when the server sent anything
// beyond that reply, and forgets the capabilities.
func (c *Conn) UpgradeTLS(ctx context.Context) error {
	if err := c.idle(); err != nil {
		return err
	}
	if err := c.w.StartTLS(ctx); err != nil {
		return err
	}
	c.caps = nil
	return nil
}

// StartTLS sends STLS and encrypts the connection (RFC 2595). A server's
// refusal is a *[ResponseError] of kind ErrTLSRequired. The capabilities are
// forgotten: ask again.
func (c *Conn) StartTLS(ctx context.Context) (Response, error) {
	if c.w.Secure() {
		return Response{}, argumentError("the connection is already encrypted")
	}
	if c.utf8 {
		// RFC 6856 section 2.1.
		return Response{}, argumentError("STLS may not follow UTF8")
	}
	r, err := c.command(ctx, "STLS", "", ErrTLSRequired)
	if err != nil {
		return r, err
	}
	return r, c.UpgradeTLS(ctx)
}

func (c *Conn) mayAuthenticate() error {
	if !c.w.Secure() && !c.cfg.allowInsecure {
		return ErrInsecureAuth
	}
	return nil
}

func checkAll(args ...string) error {
	for _, a := range args {
		if err := wire.CheckArgument(a); err != nil {
			return err
		}
	}
	return nil
}

// secretLine ends a line with bytes the trace must not show, and sends it.
func (c *Conn) secretLine(ctx context.Context, secret string) error {
	if err := c.w.WriteSecret(ctx, []byte(secret)); err != nil {
		return err
	}
	if err := c.w.WriteString(ctx, "\r\n"); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}

// secretCommand sends a command whose last argument is a secret.
func (c *Conn) secretCommand(ctx context.Context, clear, secret string) (Response, error) {
	if err := c.w.WriteString(ctx, clear); err != nil {
		return Response{}, err
	}
	if err := c.secretLine(ctx, secret); err != nil {
		return Response{}, err
	}
	r, err := c.ReadResponse(ctx)
	if err != nil {
		return r, err
	}
	return r, c.check(r, ErrAuth)
}

// Login sends USER and PASS. Without TLS it needs [AllowInsecureAuth]. The
// response is that of PASS, or of USER when that one was refused; a refusal is
// a *[ResponseError] of kind ErrAuth.
func (c *Conn) Login(ctx context.Context, user, password string) (Response, error) {
	if err := checkAll(user, password); err != nil {
		return Response{}, err
	}
	if err := c.mayAuthenticate(); err != nil {
		return Response{}, err
	}
	r, err := c.command(ctx, "USER", user, ErrAuth)
	if err != nil {
		return r, err
	}
	return c.secretCommand(ctx, "PASS ", password)
}

// APOP logs in with a digest of the greeting's timestamp and the password
// (RFC 1939 section 7); [Conn.Greeting] must have been called. The digest is
// MD5, which lets whoever sees it guess at the password, so without TLS it
// needs [AllowInsecureAuth]. A greeting without a timestamp is a
// *[FeatureError].
func (c *Conn) APOP(ctx context.Context, user, password string) (Response, error) {
	if err := checkAll(user, password); err != nil {
		return Response{}, err
	}
	if strings.Contains(user, " ") {
		return Response{}, argumentError("an APOP name cannot hold a space")
	}
	if c.timestamp == "" {
		return Response{}, &FeatureError{Feature: "APOP"}
	}
	if err := c.mayAuthenticate(); err != nil {
		return Response{}, err
	}
	if err := c.idle(); err != nil {
		return Response{}, err
	}
	sum := md5.Sum([]byte(c.timestamp + password))
	return c.secretCommand(ctx, "APOP "+user+" ", hex.EncodeToString(sum[:]))
}

// maxAuthCommand is the longest AUTH command, without its line end, that may
// carry an initial response (RFC 5034 section 4).
const maxAuthCommand = 253

// Authenticate runs one SASL exchange (RFC 5034). Unless [AllowInsecureAuth] was
// given, a mechanism that needs encryption is refused without TLS before
// anything is written. A refusal is a *[ResponseError] of kind ErrAuth; a
// failure on the client's side matches sasl.ErrExchange or
// sasl.ErrCredentials.
func (c *Conn) Authenticate(ctx context.Context, m sasl.Mechanism) (Response, error) {
	info := m.Info()
	if !c.w.Secure() && !info.Cleartext && !c.cfg.allowInsecure {
		return Response{}, ErrInsecureAuth
	}
	if info.Name == "" || strings.ContainsAny(info.Name, " \r\n\x00") {
		return Response{}, argumentError("bad mechanism name")
	}
	if err := c.idle(); err != nil {
		return Response{}, err
	}
	initial, err := m.Start()
	if err != nil {
		return Response{}, err
	}
	command := "AUTH " + info.Name
	var pending []byte // an initial response too long for the command
	var arg string
	if initial != nil {
		arg = base64.StdEncoding.EncodeToString(initial)
		if arg == "" {
			arg = "="
		}
		if len(command)+1+len(arg) > maxAuthCommand {
			pending, arg = initial, ""
		}
	}
	if arg != "" {
		command += " "
	}
	if err := c.w.WriteString(ctx, command); err != nil {
		return Response{}, err
	}
	if err := c.secretLine(ctx, arg); err != nil {
		return Response{}, err
	}
	for range 32 {
		r, err := c.ReadResponse(ctx)
		if err != nil {
			return r, err
		}
		if r.Status != Continuation {
			if err := c.check(r, ErrAuth); err != nil {
				return r, err
			}
			err := m.Done()
			if pending != nil {
				err = fmt.Errorf("%w: success before the credentials were sent", sasl.ErrExchange)
			}
			if err != nil {
				// The server thinks the session is authenticated and the
				// client does not trust it: it cannot go on.
				c.w.Close()
				return r, err
			}
			return r, nil
		}
		var response []byte
		challenge, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Text))
		switch {
		case err != nil:
			err = fmt.Errorf("%w: the challenge is not base64", sasl.ErrExchange)
		case pending != nil && len(challenge) == 0:
			response, pending = pending, nil
		default:
			response, err = m.Next(challenge)
		}
		if err != nil {
			if errors.Is(err, sasl.ErrServerProof) {
				c.w.Close()
				return r, err
			}
			// "*" cancels the exchange.
			cancelled, rerr := c.Command(ctx, "*", "")
			if rerr != nil {
				return r, errors.Join(err, rerr)
			}
			// Anything but a refusal leaves the server signed in or still in
			// the exchange.
			if cancelled.Status != Err {
				c.w.Close()
			}
			return r, err
		}
		if err := c.secretLine(ctx, base64.StdEncoding.EncodeToString(response)); err != nil {
			return r, err
		}
	}
	return Response{}, c.w.Fail(fmt.Errorf("%w: the exchange does not end", ErrViolation))
}

// UTF8 switches the session to UTF-8 (RFC 6856). It is for the state before
// authentication, and STLS may not follow it.
func (c *Conn) UTF8(ctx context.Context) error {
	_, err := c.command(ctx, "UTF8", "", ErrCommand)
	if err == nil {
		c.utf8 = true
	}
	return err
}

// Language is a language the server can answer in (RFC 6856 section 3).
type Language struct {
	// Tag is the language tag, as "en".
	Tag string
	// Description names the language, in that language.
	Description string
}

// Languages lists the languages of the server.
func (c *Conn) Languages(ctx context.Context) ([]Language, error) {
	var out []Language
	err := c.listing(ctx, "LANG", c.w.Limits().ReplyLines, func(l []byte) {
		tag, description, _ := strings.Cut(string(l), " ")
		out = append(out, Language{tag, description})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetLanguage chooses the language of the server's texts; "*" asks for the
// server's choice. The response's text starts with the tag chosen.
func (c *Conn) SetLanguage(ctx context.Context, tag string) (Response, error) {
	if tag == "" || strings.Contains(tag, " ") {
		return Response{}, argumentError("a language tag is one word")
	}
	return c.command(ctx, "LANG", tag, ErrCommand)
}

var _ io.ReadCloser = (*DotReader)(nil)
