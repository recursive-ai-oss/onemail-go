package smtp

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/sasl"
)

// Conn is a connection to an SMTP server, with nothing done unasked: not even
// the greeting is read. It is not safe for concurrent use.
type Conn struct {
	w    *wire.Conn
	cfg  *config
	host string
	port int
	caps *Capabilities
}

// withPort adds the security's port to an address that has none.
func withPort(address string, s Security) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	port := map[Security]string{TLS: "465", NoTLS: "25"}[s]
	if port == "" {
		port = "587"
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

// Close closes the connection without saying QUIT.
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

// Capabilities returns what the last EHLO announced, nil before one and after
// STARTTLS.
func (c *Conn) Capabilities() *Capabilities { return c.caps }

// ReadReply reads one reply. A reply of code 421 ends the connection
// (RFC 5321 section 3.8): it is returned, and later calls fail.
func (c *Conn) ReadReply(ctx context.Context) (Reply, error) {
	var r Reply
	lim := c.w.Limits()
	for size := 0; ; {
		line, bare, err := c.w.ReadLine(ctx)
		if err != nil {
			return Reply{}, err
		}
		if size += len(line) + 2; size > lim.Response {
			return Reply{}, c.w.Fail(&item.LimitError{Limit: "reply size", Max: int64(lim.Response)})
		}
		if len(r.Lines) >= lim.ReplyLines {
			return Reply{}, c.w.Fail(&item.LimitError{Limit: "reply lines", Max: int64(lim.ReplyLines)})
		}
		last, ok := r.addLine(line, bare)
		if !ok {
			return Reply{}, c.w.Fail(fmt.Errorf("%w: not an SMTP reply", ErrViolation))
		}
		if last {
			if r.Code == 421 {
				c.w.Fail(fmt.Errorf("%w: 421", ErrClosed))
			}
			return r, nil
		}
	}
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

func (c *Conn) sendLine(ctx context.Context, line string) error {
	if err := c.w.WriteLine(ctx, line); err != nil {
		return err
	}
	return c.w.Flush(ctx)
}

func (c *Conn) roundTrip(ctx context.Context, line string) (Reply, error) {
	if err := c.sendLine(ctx, line); err != nil {
		return Reply{}, err
	}
	return c.ReadReply(ctx)
}

// Send writes a command without reading its reply. args may be empty.
func (c *Conn) Send(ctx context.Context, verb, args string) error {
	line, err := commandLine(verb, args)
	if err != nil {
		return err
	}
	return c.sendLine(ctx, line)
}

// Command writes a command and reads its reply. Whatever the reply's code, it
// is not an error.
func (c *Conn) Command(ctx context.Context, verb, args string) (Reply, error) {
	line, err := commandLine(verb, args)
	if err != nil {
		return Reply{}, err
	}
	return c.roundTrip(ctx, line)
}

// Pipeline writes the command lines in one go and reads one reply for each
// (RFC 2920). The caller keeps to the groups the RFC allows.
func (c *Conn) Pipeline(ctx context.Context, lines ...string) ([]Reply, error) {
	for _, l := range lines {
		if err := wire.CheckArgument(l); err != nil {
			return nil, err
		}
	}
	for _, l := range lines {
		if err := c.w.WriteLine(ctx, l); err != nil {
			return nil, err
		}
	}
	if err := c.w.Flush(ctx); err != nil {
		return nil, err
	}
	replies := make([]Reply, 0, len(lines))
	for range lines {
		r, err := c.ReadReply(ctx)
		if err != nil {
			return replies, err
		}
		replies = append(replies, r)
	}
	return replies, nil
}

func checkDomain(domain string) error {
	if domain == "" || strings.ContainsAny(domain, " \r\n\x00") {
		return argumentError("the client's name must be one word")
	}
	return nil
}

// Ehlo introduces the client and records the server's capabilities.
func (c *Conn) Ehlo(ctx context.Context, domain string) (Reply, error) {
	if err := checkDomain(domain); err != nil {
		return Reply{}, err
	}
	r, err := c.roundTrip(ctx, "EHLO "+domain)
	if err != nil {
		return r, err
	}
	if r.Code != 250 {
		return r, &ReplyError{Kind: ErrCommand, Reply: r}
	}
	c.caps = parseCapabilities(r)
	return r, nil
}

// UpgradeTLS runs the TLS handshake on the connection, for a caller that has
// sent STARTTLS itself and read the reply. It refuses when the server sent
// anything beyond that reply, and forgets the capabilities.
func (c *Conn) UpgradeTLS(ctx context.Context) error {
	if err := c.w.StartTLS(ctx); err != nil {
		return err
	}
	c.caps = nil
	return nil
}

// StartTLS sends STARTTLS and encrypts the connection (RFC 3207). A server's
// refusal is a *[ReplyError] of kind ErrTLSRequired. The capabilities are
// forgotten: send Ehlo again.
func (c *Conn) StartTLS(ctx context.Context) error {
	if c.w.Secure() {
		return argumentError("the connection is already encrypted")
	}
	r, err := c.roundTrip(ctx, "STARTTLS")
	if err != nil {
		return err
	}
	if r.Code != 220 {
		return &ReplyError{Kind: ErrTLSRequired, Reply: r}
	}
	return c.UpgradeTLS(ctx)
}

// maxAuthLine is the longest AUTH command that carries its initial response
// (RFC 4954 section 4, RFC 5321 section 4.5.3.1.4).
const maxAuthLine = 510

// Authenticate runs one SASL exchange (RFC 4954). Unless [AllowInsecureAuth] was
// given, a mechanism that needs encryption is refused without TLS before
// anything is written. A refusal is a *[ReplyError] of kind ErrAuth; a failure
// on the client's side matches sasl.ErrExchange or sasl.ErrCredentials.
func (c *Conn) Authenticate(ctx context.Context, m sasl.Mechanism) (Reply, error) {
	info := m.Info()
	if !c.w.Secure() && !info.Cleartext && !c.cfg.allowInsecure {
		return Reply{}, ErrInsecureAuth
	}
	if info.Name == "" || strings.ContainsAny(info.Name, " \r\n\x00") {
		return Reply{}, argumentError("bad mechanism name")
	}
	initial, err := m.Start()
	if err != nil {
		return Reply{}, err
	}
	command := "AUTH " + info.Name
	var pending []byte // an initial response too long for the command
	var arg string
	if initial != nil {
		arg = base64.StdEncoding.EncodeToString(initial)
		if arg == "" {
			arg = "="
		}
		if len(command)+1+len(arg) > maxAuthLine {
			pending, arg = initial, ""
		}
	}
	if err := c.w.WriteString(ctx, command); err != nil {
		return Reply{}, err
	}
	if arg != "" {
		if err := c.w.WriteString(ctx, " "); err != nil {
			return Reply{}, err
		}
	}
	if err := c.secretLine(ctx, arg); err != nil {
		return Reply{}, err
	}
	for range 32 {
		r, err := c.ReadReply(ctx)
		if err != nil {
			return r, err
		}
		switch r.Code {
		case 235:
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
		case 334:
			var response []byte
			challenge, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.Text()))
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
				cancelled, rerr := c.roundTrip(ctx, "*")
				if rerr != nil {
					return r, errors.Join(err, rerr)
				}
				// Anything but a refusal leaves the server signed in or still
				// in the exchange.
				if cancelled.Code < 400 {
					c.w.Close()
				}
				return r, err
			}
			if err := c.secretLine(ctx, base64.StdEncoding.EncodeToString(response)); err != nil {
				return r, err
			}
		default:
			return r, &ReplyError{Kind: ErrAuth, Reply: r}
		}
	}
	return Reply{}, c.w.Fail(fmt.Errorf("%w: the exchange does not end", ErrViolation))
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

// Mail sends MAIL FROM; see [MailCommand].
func (c *Conn) Mail(ctx context.Context, sender string, o MailOptions) (Reply, error) {
	line, err := MailCommand(sender, o)
	if err != nil {
		return Reply{}, err
	}
	return c.roundTrip(ctx, line)
}

// Rcpt sends RCPT TO; see [RcptCommand].
func (c *Conn) Rcpt(ctx context.Context, recipient string, o RcptOptions) (Reply, error) {
	line, err := RcptCommand(recipient, o)
	if err != nil {
		return Reply{}, err
	}
	return c.roundTrip(ctx, line)
}

// The methods below give the bytes of the connection to code that speaks what
// the methods above do not.

// ReadLine returns the next line without its line end, and whether it ended in
// a bare LF. The bytes are valid until the next read.
func (c *Conn) ReadLine(ctx context.Context) (line []byte, bareLF bool, err error) {
	return c.w.ReadLine(ctx)
}

// ReadRawLine returns the next line with its line end. The bytes are valid
// until the next read.
func (c *Conn) ReadRawLine(ctx context.Context) ([]byte, error) { return c.w.ReadRawLine(ctx) }

// Read reads up to len(p) bytes, waiting only when none are buffered.
func (c *Conn) Read(ctx context.Context, p []byte) (int, error) { return c.w.Read(ctx, p) }

// Discard skips the next n bytes.
func (c *Conn) Discard(ctx context.Context, n int64) error { return c.w.Skip(ctx, n) }

// Write queues bytes to send, as they are.
func (c *Conn) Write(ctx context.Context, p []byte) error { return c.w.Write(ctx, p) }

// WriteSecret queues bytes that the trace shows as asterisks.
func (c *Conn) WriteSecret(ctx context.Context, p []byte) error { return c.w.WriteSecret(ctx, p) }

// Buffered returns the number of bytes queued and not yet flushed.
func (c *Conn) Buffered() int { return c.w.Pending() }

// Flush sends what is queued.
func (c *Conn) Flush(ctx context.Context) error { return c.w.Flush(ctx) }
