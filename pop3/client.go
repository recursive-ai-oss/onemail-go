package pop3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/sasl"
)

// Client is a POP3 session: greeted, secured and, when asked, authenticated.
// Message numbers start at 1 and hold for one session. It is not safe for
// concurrent use.
type Client struct {
	conn          *Conn
	authenticated bool
	busy          bool // inside Messages, with responses outstanding
}

// Dial connects to a server, given as "host" or "host:port" (the port
// follows [Security]), reads the greeting, asks for the capabilities, encrypts
// as [WithSecurity] says and authenticates when [WithCredentials] or
// [WithMechanisms] is given.
func Dial(ctx context.Context, address string, opts ...Option) (*Client, error) {
	conn, err := dial(ctx, address, newConfig(opts))
	if err != nil {
		return nil, err
	}
	return start(ctx, conn)
}

// NewClient is [Dial] over a connection the caller has opened, which is
// closed when it fails. host is the server's name. With [TLS] security a
// connection that is not a *tls.Conn is encrypted first.
func NewClient(ctx context.Context, nc net.Conn, host string, opts ...Option) (*Client, error) {
	cfg := newConfig(opts)
	conn := newConn(nc, host, cfg)
	if cfg.security == TLS && !conn.Secure() {
		if err := conn.UpgradeTLS(ctx); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return start(ctx, conn)
}

func start(ctx context.Context, conn *Conn) (*Client, error) {
	c := &Client{conn: conn}
	if err := c.open(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) open(ctx context.Context) error {
	conn, cfg := c.conn, c.conn.cfg
	r, err := conn.Greeting(ctx)
	if err != nil {
		return err
	}
	if r.Status != OK {
		return &ResponseError{Kind: ErrGreeting, Response: r}
	}
	if err := c.capa(ctx); err != nil {
		return err
	}
	if !conn.Secure() && (cfg.security == StartTLS || cfg.security == StartTLSIfOffered) {
		switch {
		case conn.caps.Has("STLS"):
			if _, err := conn.StartTLS(ctx); err != nil {
				return err
			}
			// What was announced before TLS does not count (RFC 2595
			// section 4).
			if err := c.capa(ctx); err != nil {
				return err
			}
		case cfg.security == StartTLS:
			return &FeatureError{Feature: "STLS"}
		}
	}
	if cfg.utf8 && conn.caps.Has("UTF8") {
		if err := conn.UTF8(ctx); err != nil {
			return err
		}
	}
	switch {
	case len(cfg.mechanisms) > 0:
		return c.authenticate(ctx, cfg.mechanisms)
	case cfg.credentials != nil:
		return c.credentials(ctx, *cfg.credentials)
	}
	return nil
}

// capa asks for the capabilities; a server without CAPA has none.
func (c *Client) capa(ctx context.Context) error {
	if _, err := c.conn.Capa(ctx); err != nil && !errors.Is(err, ErrCommand) {
		return err
	}
	return nil
}

// credentials authenticates with what the server offers and the caller holds.
func (c *Client) credentials(ctx context.Context, cred sasl.Credentials) error {
	conn := c.conn
	target := sasl.Target{Service: "pop", Host: conn.host, Port: conn.port, AllowInsecure: conn.cfg.allowInsecure}
	if state, ok := conn.TLSState(); ok {
		target.TLS = &state
		if state.ServerName != "" {
			target.Host = state.ServerName
		}
	}
	mechanisms, err := sasl.Select(conn.caps.Mechanisms(), cred, target)
	if err == nil {
		return c.authenticate(ctx, mechanisms)
	}
	// USER and PASS cannot act as another identity.
	if cred.Password == "" || cred.AuthzID != "" && cred.AuthzID != cred.Username {
		return fmt.Errorf("%w: %w", ErrAuth, err)
	}
	if _, err := conn.Login(ctx, cred.Username, cred.Password); err != nil {
		if errors.Is(err, ErrInsecureAuth) {
			return fmt.Errorf("%w: %w", ErrAuth, err)
		}
		return err
	}
	return c.entered(ctx)
}

func (c *Client) authenticate(ctx context.Context, mechanisms []sasl.Mechanism) error {
	var last error
	for _, m := range mechanisms {
		_, err := c.conn.Authenticate(ctx, m)
		if errors.Is(err, ErrAuth) {
			if other, ok := sasl.Rebind(m); ok {
				_, err = c.conn.Authenticate(ctx, other)
			}
		}
		if err == nil {
			return c.entered(ctx)
		}
		if !errors.Is(err, ErrInsecureAuth) {
			return err
		}
		last = fmt.Errorf("%w: %w", ErrAuth, err)
	}
	return last
}

// entered records that the session is in the transaction state, where a server
// may announce other capabilities (RFC 2449 section 5).
func (c *Client) entered(ctx context.Context) error {
	c.authenticated = true
	old := c.conn.caps
	if old == nil {
		return nil
	}
	if err := c.capa(ctx); err != nil {
		return err
	}
	if c.conn.caps == nil {
		c.conn.caps = old
	}
	return nil
}

func (c *Client) ready() error {
	if c.busy {
		return argumentError("the session is busy with Messages")
	}
	return c.conn.idle()
}

// Login authenticates with a user name and password: with SASL PLAIN when the
// server lists it, else with USER and PASS. Without TLS it needs
// [AllowInsecureAuth].
func (c *Client) Login(ctx context.Context, user, password string) error {
	if err := c.ready(); err != nil {
		return err
	}
	if err := checkAll(user, password); err != nil {
		return err
	}
	for _, m := range c.conn.caps.Mechanisms() {
		if m == "PLAIN" {
			return c.authenticate(ctx, []sasl.Mechanism{sasl.Plain("", user, password)})
		}
	}
	if _, err := c.conn.Login(ctx, user, password); err != nil {
		return err
	}
	return c.entered(ctx)
}

// Authenticate runs a SASL mechanism (AUTH, RFC 5034); see [Conn.Authenticate].
func (c *Client) Authenticate(ctx context.Context, m sasl.Mechanism) error {
	if err := c.ready(); err != nil {
		return err
	}
	return c.authenticate(ctx, []sasl.Mechanism{m})
}

// APOP authenticates with APOP; see [Conn.APOP].
func (c *Client) APOP(ctx context.Context, user, password string) error {
	if err := c.ready(); err != nil {
		return err
	}
	if _, err := c.conn.APOP(ctx, user, password); err != nil {
		return err
	}
	return c.entered(ctx)
}

// Conn returns the session's connection, to send commands the Client has no
// method for. Leave no response unread.
func (c *Client) Conn() *Conn { return c.conn }

// Capabilities returns what the server announced, nil when it has no CAPA.
func (c *Client) Capabilities() *Capabilities { return c.conn.caps }

// Authenticated reports whether the session is authenticated.
func (c *Client) Authenticated() bool { return c.authenticated }

// Err returns the error that made the session unusable, or nil.
func (c *Client) Err() error { return c.conn.Err() }

// Stat returns the number of messages and their total size in bytes, not
// counting those marked as deleted.
func (c *Client) Stat(ctx context.Context) (count int, size int64, err error) {
	if err := c.ready(); err != nil {
		return 0, 0, err
	}
	return c.conn.Stat(ctx)
}

// List returns the size of every message.
func (c *Client) List(ctx context.Context) ([]ListEntry, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	return c.conn.List(ctx)
}

// UIDL returns the unique id of every message. UIDL is optional: a server
// without it answers -ERR.
func (c *Client) UIDL(ctx context.Context) ([]UIDEntry, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	return c.conn.UIDL(ctx)
}

func checkNumber(n int) error {
	if n < 1 {
		return argumentError("message numbers start at 1")
	}
	return nil
}

// one asks about a single message with LIST or UIDL.
func (c *Client) one(ctx context.Context, verb string, n int) (string, error) {
	if err := errors.Join(c.ready(), checkNumber(n)); err != nil {
		return "", err
	}
	r, err := c.conn.command(ctx, verb, strconv.Itoa(n), ErrCommand)
	if err != nil {
		return "", err
	}
	got, v, ok := numbered(r.Text)
	if !ok || got != n {
		return "", unreadable(verb)
	}
	return v, nil
}

// Size returns the size of one message.
func (c *Client) Size(ctx context.Context, n int) (int64, error) {
	v, err := c.one(ctx, "LIST", n)
	if err != nil {
		return 0, err
	}
	size, ok := number(v)
	if !ok {
		return 0, unreadable("LIST")
	}
	return size, nil
}

// UID returns the unique id of one message.
func (c *Client) UID(ctx context.Context, n int) (string, error) { return c.one(ctx, "UIDL", n) }

func (c *Client) body(ctx context.Context, verb, args string) (*DotReader, error) {
	r, body, err := c.conn.Multiline(ctx, verb, args)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, c.conn.check(r, ErrCommand)
	}
	return body, nil
}

// Open retrieves a message as a stream (RETR). Read it to the end or Close it
// before the next call. ctx also bounds the reading.
func (c *Client) Open(ctx context.Context, n int) (*DotReader, error) {
	if err := errors.Join(c.ready(), checkNumber(n)); err != nil {
		return nil, err
	}
	return c.body(ctx, "RETR", strconv.Itoa(n))
}

// OpenTop retrieves the header of a message and the first lines of its body
// (TOP, which is optional), as a stream like that of [Client.Open].
func (c *Client) OpenTop(ctx context.Context, n, lines int) (*DotReader, error) {
	if err := errors.Join(c.ready(), checkNumber(n)); err != nil {
		return nil, err
	}
	if lines < 0 {
		return nil, argumentError("a negative number of lines")
	}
	return c.body(ctx, "TOP", strconv.Itoa(n)+" "+strconv.Itoa(lines))
}

// Retrieve writes a message to w as the server holds it, line ends included,
// and returns the number of bytes written. When w fails, the rest of the
// message is read and dropped, and the session stays usable.
func (c *Client) Retrieve(ctx context.Context, n int, w io.Writer) (int64, error) {
	body, err := c.Open(ctx, n)
	if err != nil {
		return 0, err
	}
	written, err := io.Copy(w, body)
	return written, errors.Join(err, closeAfter(body, err))
}

// closeAfter drains the body after a failure that was not the body's own.
func closeAfter(body *DotReader, err error) error {
	if err == nil || body.err != nil {
		return nil
	}
	return body.Close()
}

// parse reads a body into memory, within the response limit, and parses it.
func (c *Client) parse(body *DotReader, opts []eml.Option) (*eml.Message, error) {
	limit := c.conn.w.Limits().Response
	r := io.Reader(body)
	if limit < maxInt {
		r = io.LimitReader(body, int64(limit)+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, c.conn.w.Fail(&item.LimitError{Limit: "response size", Max: int64(limit)})
	}
	return eml.Parse(data, opts...)
}

// Message retrieves and parses a message. It is bounded by [Limits.Response];
// use [Client.Retrieve] or [Client.Open] for larger ones.
func (c *Client) Message(ctx context.Context, n int, opts ...eml.Option) (*eml.Message, error) {
	body, err := c.Open(ctx, n)
	if err != nil {
		return nil, err
	}
	return c.parse(body, opts)
}

// Top retrieves and parses the header of a message and the first lines of its
// body. The result is that of a truncated message, with the defects that
// brings.
func (c *Client) Top(ctx context.Context, n, lines int, opts ...eml.Option) (*eml.Message, error) {
	body, err := c.OpenTop(ctx, n, lines)
	if err != nil {
		return nil, err
	}
	return c.parse(body, opts)
}

func (c *Client) window() int {
	if c.conn.caps.Has("PIPELINING") {
		return c.conn.cfg.window
	}
	return 1
}

// pipeline sends verb for each number, no more than the window at a time, and
// calls read once for each response, in order. read returns false to stop, after
// which drain is called for each response still to come.
func (c *Client) pipeline(ctx context.Context, verb string, numbers []int, read func(i int) (bool, error), drain func() error) error {
	window := c.window()
	for sent, got := 0, 0; got < len(numbers); {
		for ; sent < len(numbers) && sent-got < window; sent++ {
			if err := c.conn.Queue(ctx, verb, strconv.Itoa(numbers[sent])); err != nil {
				return err
			}
		}
		if err := c.conn.Flush(ctx); err != nil {
			return err
		}
		more, err := read(got)
		got++
		if err != nil {
			return err
		}
		if !more {
			for ; got < sent; got++ {
				if err := drain(); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return nil
}

func (c *Client) checkNumbers(numbers []int) error {
	if err := c.ready(); err != nil {
		return err
	}
	for _, n := range numbers {
		if err := checkNumber(n); err != nil {
			return err
		}
	}
	return nil
}

// Messages retrieves and parses the messages of the given numbers, in that
// order, pipelining the requests when the server announces PIPELINING. Each
// step gives a message or the error for that number. The sequence goes on
// after an error that leaves the session usable, such as a *[ResponseError],
// and ends after any other. Leaving the loop early
// is safe: what was already asked for is read and dropped. The Client cannot be
// used for anything else inside the loop.
func (c *Client) Messages(ctx context.Context, numbers []int, opts ...eml.Option) iter.Seq2[*eml.Message, error] {
	return func(yield func(*eml.Message, error) bool) {
		if err := c.checkNumbers(numbers); err != nil {
			yield(nil, err)
			return
		}
		c.busy = true
		defer func() { c.busy = false }()
		stopped := false
		err := c.pipeline(ctx, "RETR", numbers, func(int) (bool, error) {
			r, body, err := c.conn.ReadMultiline(ctx)
			if err != nil {
				return false, err
			}
			var msg *eml.Message
			if body == nil {
				err = c.conn.check(r, ErrCommand)
			} else {
				msg, err = c.parse(body, opts)
			}
			// A failure that leaves the session usable is this message's alone:
			// the responses still to come must be read.
			if err != nil && c.conn.Err() != nil {
				return false, err
			}
			stopped = !yield(msg, err)
			return !stopped, nil
		}, func() error {
			_, body, err := c.conn.ReadMultiline(ctx)
			if err != nil || body == nil {
				return err
			}
			return body.Close()
		})
		if err != nil && !stopped {
			yield(nil, err)
		}
	}
}

// Delete marks messages to be removed when the session ends with [Client.Quit].
// With PIPELINING the requests are sent together. Every response is read before
// the first refusal is returned.
func (c *Client) Delete(ctx context.Context, numbers ...int) error {
	if err := c.checkNumbers(numbers); err != nil {
		return err
	}
	var refused error
	err := c.pipeline(ctx, "DELE", numbers, func(int) (bool, error) {
		r, err := c.conn.ReadResponse(ctx)
		if err != nil {
			return false, err
		}
		if err := c.conn.check(r, ErrCommand); err != nil {
			if !errors.Is(err, ErrCommand) {
				return false, err
			}
			if refused == nil {
				refused = err
			}
		}
		return true, nil
	}, nil)
	if err != nil {
		return err
	}
	return refused
}

func (c *Client) simple(ctx context.Context, verb string) error {
	if err := c.ready(); err != nil {
		return err
	}
	_, err := c.conn.command(ctx, verb, "", ErrCommand)
	return err
}

// Reset unmarks every message marked as deleted (RSET).
func (c *Client) Reset(ctx context.Context) error { return c.simple(ctx, "RSET") }

// Noop sends NOOP, which shows that the session is still alive.
func (c *Client) Noop(ctx context.Context) error { return c.simple(ctx, "NOOP") }

// Quit ends the session, which removes the messages marked as deleted, and
// closes the connection. An error means they may still be there.
func (c *Client) Quit(ctx context.Context) error {
	if err := c.ready(); err != nil {
		return err
	}
	defer c.conn.Close()
	_, err := c.conn.command(ctx, "QUIT", "", ErrCommand)
	return err
}

// Close closes the connection without saying QUIT, so nothing is deleted.
func (c *Client) Close() error { return c.conn.Close() }

// UTF8 switches the session to UTF-8 before authentication; see [Conn.UTF8].
func (c *Client) UTF8(ctx context.Context) error {
	if err := c.ready(); err != nil {
		return err
	}
	if !c.conn.caps.Has("UTF8") {
		return &FeatureError{Feature: "UTF8"}
	}
	return c.conn.UTF8(ctx)
}

// Languages lists the languages the server can answer in (LANG, RFC 6856).
func (c *Client) Languages(ctx context.Context) ([]Language, error) {
	if err := c.ready(); err != nil {
		return nil, err
	}
	return c.conn.Languages(ctx)
}

// SetLanguage chooses the language of the server's texts and returns the tag
// the server chose; "*" leaves the choice to it.
func (c *Client) SetLanguage(ctx context.Context, tag string) (string, error) {
	if err := c.ready(); err != nil {
		return "", err
	}
	r, err := c.conn.SetLanguage(ctx, tag)
	if err != nil {
		return "", err
	}
	chosen, _, _ := strings.Cut(r.Text, " ")
	return chosen, nil
}
