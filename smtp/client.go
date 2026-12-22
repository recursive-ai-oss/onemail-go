package smtp

import (
	"context"
	"errors"
	"fmt"
	"net"

	"recursiveai.org/go/onemail/sasl"
)

// Client is a submission session: greeted, secured and, when asked,
// authenticated. It is not safe for concurrent use.
type Client struct {
	conn          *Conn
	authenticated bool
}

// Dial connects to a server, given as "host" or "host:port" (the port
// follows [Security]), reads the greeting, says EHLO, encrypts as [WithSecurity]
// says and authenticates when [WithCredentials] or [WithMechanisms] is given.
func Dial(ctx context.Context, address string, opts ...Option) (*Client, error) {
	cfg := newConfig(opts)
	if err := checkDomain(cfg.localName); err != nil {
		return nil, err
	}
	conn, err := dial(ctx, address, cfg)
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
	err := checkDomain(cfg.localName)
	if err == nil && cfg.security == TLS && !conn.Secure() {
		err = conn.UpgradeTLS(ctx)
	}
	if err != nil {
		conn.Close()
		return nil, err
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
	r, err := conn.ReadReply(ctx)
	if err != nil {
		return err
	}
	if r.Code != 220 {
		return &ReplyError{Kind: ErrGreeting, Reply: r}
	}
	if err := c.hello(ctx); err != nil {
		return err
	}
	if !conn.Secure() && (cfg.security == StartTLS || cfg.security == StartTLSIfOffered) {
		offered := conn.caps.Has("STARTTLS")
		if !offered && cfg.security == StartTLS {
			return &FeatureError{Feature: "STARTTLS"}
		}
		if offered {
			if err := conn.StartTLS(ctx); err != nil {
				return err
			}
			// What was announced before TLS does not count (RFC 3207
			// section 4.2).
			if err := c.hello(ctx); err != nil {
				return err
			}
		}
	}
	if cfg.credentials == nil && len(cfg.mechanisms) == 0 {
		return nil
	}
	if err := c.authenticate(ctx); err != nil {
		return err
	}
	c.authenticated = true
	// Servers may announce more, or a larger size, to a known user.
	return c.hello(ctx)
}

// hello says EHLO, or HELO to a server that does not know it.
func (c *Client) hello(ctx context.Context) error {
	r, err := c.conn.Ehlo(ctx, c.conn.cfg.localName)
	if err == nil || r.Code/100 != 5 {
		return err
	}
	r, err = c.conn.Command(ctx, "HELO", c.conn.cfg.localName)
	if err != nil {
		return err
	}
	if r.Code != 250 {
		return &ReplyError{Kind: ErrCommand, Reply: r}
	}
	c.conn.caps = parseCapabilities(Reply{Lines: r.Lines[:1]}) // no extensions
	return nil
}

func (c *Client) authenticate(ctx context.Context) error {
	conn, cfg := c.conn, c.conn.cfg
	mechanisms := cfg.mechanisms
	if len(mechanisms) == 0 {
		target := sasl.Target{Service: "smtp", Host: conn.host, Port: conn.port, AllowInsecure: cfg.allowInsecure}
		if state, ok := conn.TLSState(); ok {
			target.TLS = &state
			if state.ServerName != "" {
				target.Host = state.ServerName
			}
		}
		var err error
		if mechanisms, err = sasl.Select(conn.caps.Mechanisms(), *cfg.credentials, target); err != nil {
			return fmt.Errorf("%w: %w", ErrAuth, err)
		}
	}
	var last error
	for _, m := range mechanisms {
		r, err := conn.Authenticate(ctx, m)
		if errors.Is(err, ErrAuth) {
			if other, ok := sasl.Rebind(m); ok {
				r, err = conn.Authenticate(ctx, other)
			}
		}
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrInsecureAuth) {
			last = fmt.Errorf("%w: %w", ErrAuth, err)
			continue
		}
		// Only a mechanism the server does not take is worth replacing; a
		// refused password is not sent again in another form.
		if errors.Is(err, ErrAuth) && (r.Code == 504 || r.Code == 534) {
			last = err
			continue
		}
		return err
	}
	return last
}

// Conn returns the session's connection, to send commands the Client has no
// method for. Leave no transaction open and no reply unread.
func (c *Client) Conn() *Conn { return c.conn }

// Capabilities returns what the server announced.
func (c *Client) Capabilities() *Capabilities { return c.conn.caps }

// Authenticated reports whether the session is authenticated.
func (c *Client) Authenticated() bool { return c.authenticated }

func (c *Client) expect250(ctx context.Context, verb string) (Reply, error) {
	r, err := c.conn.Command(ctx, verb, "")
	if err == nil && r.Code != 250 {
		err = &ReplyError{Kind: ErrCommand, Reply: r}
	}
	return r, err
}

// Noop sends NOOP, which shows that the session is still alive.
func (c *Client) Noop(ctx context.Context) error {
	_, err := c.expect250(ctx, "NOOP")
	return err
}

// Reset sends RSET.
func (c *Client) Reset(ctx context.Context) error {
	_, err := c.expect250(ctx, "RSET")
	return err
}

// Quit says QUIT and closes the connection. A server that closes instead of
// answering is not an error.
func (c *Client) Quit(ctx context.Context) error {
	defer c.conn.Close()
	_, err := c.conn.Command(ctx, "QUIT", "")
	if errors.Is(err, ErrClosed) {
		return nil
	}
	return err
}

// Close closes the connection without saying QUIT.
func (c *Client) Close() error { return c.conn.Close() }

// Err returns the error that made the session unusable, or nil.
func (c *Client) Err() error { return c.conn.Err() }

// SendMail connects, sends one message and quits. See [Dial] and
// [Client.Send]; give send options with [WithSendOptions].
func SendMail(ctx context.Context, address string, msg *Message, opts ...Option) (*Result, error) {
	c, err := Dial(ctx, address, opts...)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	res, err := c.Send(ctx, msg)
	if err != nil {
		return res, err
	}
	// The message's fate is settled: a failure to say goodbye changes nothing.
	c.Quit(ctx)
	return res, nil
}
