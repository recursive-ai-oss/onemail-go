package imap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/sasl"
)

// Client is a session with a server: it tracks whether it is authenticated,
// what the selected mailbox holds, and offers typed commands. A command that
// needs a capability the server does not announce fails with a
// *CapabilityError before anything is sent, and NO or BAD fails with a
// *CommandError.
//
// A Client runs one command at a time and is not safe for concurrent use; while
// a Fetch or Idle enumeration is open other commands fail with ErrBusy. Close
// may be called at any time. A call that fails because its context ended leaves
// the connection unusable, except Idle.
type Client struct {
	c             *Conn
	authenticated bool
	mailbox       *Mailbox
	busy          bool
	connected     bool
	fetching      bool // FETCH responses are results, not news
	resync        bool // changes belong to the mailbox's resync report
	capture       *[]Event
}

// Dial connects to a server, given as "host" or "host:port",
// reads the greeting, upgrades with STARTTLS as [WithSecurity] says and signs
// in if [WithCredentials] or [WithMechanisms] is given. A
// PREAUTH greeting gives an authenticated client.
func Dial(ctx context.Context, address string, opts ...Option) (*Client, error) {
	conn, err := DialConn(ctx, address, opts...)
	if err != nil {
		return nil, err
	}
	return start(ctx, conn)
}

// NewClient is [Dial] on a connection that is already open. host is the
// server's name, which its certificate is checked against.
func NewClient(ctx context.Context, nc net.Conn, host string, opts ...Option) (*Client, error) {
	conn, err := NewConn(ctx, nc, host, opts...)
	if err != nil {
		return nil, err
	}
	return start(ctx, conn)
}

func start(ctx context.Context, conn *Conn) (*Client, error) {
	if conn.greeting == nil {
		conn.Close()
		return nil, argumentError("a client needs the greeting")
	}
	c := &Client{c: conn}
	conn.observe = c.observe
	if err := c.connect(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	c.connected = true
	return c, nil
}

func (c *Client) connect(ctx context.Context) error {
	cfg := c.c.cfg
	preauth := c.c.greeting.Status == "PREAUTH"
	if cfg.security == StartTLS && preauth && !c.c.Secure() {
		// STARTTLS is not allowed once authenticated.
		return clearError("the server greeted with PREAUTH on an unencrypted connection")
	}
	if err := c.askCapabilities(ctx); err != nil {
		return err
	}
	if !c.c.Secure() && !preauth && (cfg.security == StartTLS || cfg.security == StartTLSIfOffered) {
		switch {
		case c.c.HasCapability("STARTTLS"):
			res, err := c.c.StartTLS(ctx)
			if err != nil {
				return err
			}
			if !res.OK() {
				return fmt.Errorf("%w: %w", ErrTLSRequired, &CommandError{"STARTTLS", res.Completion})
			}
			if err := c.askCapabilities(ctx); err != nil {
				return err
			}
		case cfg.security == StartTLS:
			return clearError("server offers no encryption")
		}
	}
	if cfg.clientID != nil && c.c.HasCapability("ID") {
		if _, err := c.ID(ctx, cfg.clientID); err != nil {
			return err
		}
	}
	switch {
	case preauth:
		return c.authenticatedNow(ctx)
	case len(cfg.mechanisms) > 0:
		return c.Authenticate(ctx, cfg.mechanisms...)
	case cfg.credentials != nil:
		return c.signIn(ctx, *cfg.credentials)
	}
	return nil
}

// signIn authenticates with what the server offers and the caller holds.
func (c *Client) signIn(ctx context.Context, cred sasl.Credentials) error {
	target := sasl.Target{Service: "imap", Host: c.c.host, Port: c.c.port, AllowInsecure: c.c.cfg.allowInsecure}
	if state, ok := c.c.TLSState(); ok {
		target.TLS = &state
		if state.ServerName != "" {
			target.Host = state.ServerName
		}
	}
	mechanisms, err := sasl.Select(c.Mechanisms(), cred, target)
	if err == nil {
		return c.Authenticate(ctx, mechanisms...)
	}
	// LOGIN cannot act as another identity.
	if cred.Password == "" || cred.AuthzID != "" && cred.AuthzID != cred.Username {
		return err
	}
	return c.Login(ctx, cred.Username, cred.Password)
}

// askCapabilities sends CAPABILITY when the server has not said what it offers.
func (c *Client) askCapabilities(ctx context.Context) error {
	if len(c.c.caps) > 0 {
		return nil
	}
	_, err := c.run(ctx, NewCommand("CAPABILITY"), nil)
	return err
}

func (c *Client) authenticatedNow(ctx context.Context) error {
	c.authenticated, c.mailbox = true, nil
	if err := c.askCapabilities(ctx); err != nil {
		return err
	}
	if c.c.cfg.compress && !c.c.Compressed() && c.c.HasCapability("COMPRESS=DEFLATE") {
		if err := c.Compress(ctx); err != nil {
			return err
		}
	}
	if c.c.cfg.utf8 && c.c.HasCapability("UTF8=ACCEPT") && c.c.HasCapability("ENABLE") {
		if _, err := c.Enable(ctx, "UTF8=ACCEPT"); err != nil {
			return err
		}
	}
	return nil
}

// Conn returns the protocol layer, for commands the client has no method for.
// The client still hears every response read through it.
func (c *Client) Conn() *Conn { return c.c }

// Close closes the connection without LOGOUT.
func (c *Client) Close() error { return c.c.Close() }

// Authenticated reports whether the session is authenticated.
func (c *Client) Authenticated() bool { return c.authenticated }

// Enabled returns the extensions the server has confirmed with ENABLE.
func (c *Client) Enabled() []string { return slices.Clone(c.c.enabled) }

// Capabilities is Conn.Capabilities.
func (c *Client) Capabilities() []string { return c.c.Capabilities() }

// HasCapability is Conn.HasCapability.
func (c *Client) HasCapability(name string) bool { return c.c.HasCapability(name) }

// AppendLimit returns the largest message the server accepts, if it announced
// one with APPENDLIMIT= (RFC 7889).
func (c *Client) AppendLimit() (uint64, bool) {
	for _, name := range c.c.caps {
		if v, ok := strings.CutPrefix(name, "APPENDLIMIT="); ok {
			n, err := strconv.ParseUint(v, 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

func (c *Client) need(capability string) error {
	if c.c.HasCapability(capability) {
		return nil
	}
	return &CapabilityError{capability}
}

// run sends a command and requires OK. The completion is returned with a
// *CommandError too.
func (c *Client) run(ctx context.Context, cmd *Command, each func(*Response)) (*Response, error) {
	if c.busy {
		return nil, ErrBusy
	}
	res, err := c.c.ExecuteFunc(ctx, cmd, each)
	if err != nil {
		return nil, err
	}
	if res.Status != "OK" {
		return res, &CommandError{cmd.name, res}
	}
	return res, nil
}

func (c *Client) simple(ctx context.Context, cmd *Command) error {
	_, err := c.run(ctx, cmd, nil)
	return err
}

func (c *Client) done(name string, res *Result, err error) error {
	switch {
	case errors.Is(err, sasl.ErrCredentials):
		return fmt.Errorf("%w: %w", ErrArgument, err)
	case err != nil:
		return err
	case !res.OK():
		return &CommandError{name, res.Completion}
	}
	return nil
}

// Login authenticates with a password: AUTHENTICATE PLAIN when the server
// offers it, else LOGIN. The password is never sent without TLS unless
// AllowInsecureAuth was given.
func (c *Client) Login(ctx context.Context, user, password string) error {
	if c.busy {
		return ErrBusy
	}
	if c.c.HasCapability("AUTH=PLAIN") {
		return c.Authenticate(ctx, sasl.Plain("", user, password))
	}
	res, err := c.c.Login(ctx, user, password)
	if err := c.done("LOGIN", res, err); err != nil {
		return err
	}
	return c.authenticatedNow(ctx)
}

// Mechanisms returns the SASL mechanisms the server offers, for sasl.Select.
func (c *Client) Mechanisms() []string {
	var out []string
	for _, name := range c.c.caps {
		if m, ok := strings.CutPrefix(name, "AUTH="); ok {
			out = append(out, m)
		}
	}
	return out
}

// Authenticate runs a SASL exchange. Given several mechanisms, in order of
// preference, it uses the first the server announces.
func (c *Client) Authenticate(ctx context.Context, mechanisms ...sasl.Mechanism) error {
	if c.busy {
		return ErrBusy
	}
	if len(mechanisms) > 1 {
		i := slices.IndexFunc(mechanisms, func(m sasl.Mechanism) bool {
			return c.c.HasCapability("AUTH=" + m.Info().Name)
		})
		if i < 0 {
			return sasl.ErrNoMechanism
		}
		mechanisms = mechanisms[i:]
	}
	if len(mechanisms) == 0 {
		return sasl.ErrNoMechanism
	}
	res, err := c.c.Authenticate(ctx, mechanisms[0])
	err = c.done("AUTHENTICATE", res, err)
	var refused *CommandError
	if errors.As(err, &refused) {
		if other, ok := sasl.Rebind(mechanisms[0]); ok {
			res, err = c.c.Authenticate(ctx, other)
			err = c.done("AUTHENTICATE", res, err)
		}
	}
	if err != nil {
		return err
	}
	return c.authenticatedNow(ctx)
}

// Noop sends NOOP, which lets the server report changes.
func (c *Client) Noop(ctx context.Context) error { return c.simple(ctx, NewCommand("NOOP")) }

// Check sends CHECK (IMAP4rev1).
func (c *Client) Check(ctx context.Context) error { return c.simple(ctx, NewCommand("CHECK")) }

// Logout sends LOGOUT and closes the connection.
func (c *Client) Logout(ctx context.Context) error {
	err := c.simple(ctx, NewCommand("LOGOUT"))
	if errors.Is(err, ErrBusy) {
		return err
	}
	c.c.Close()
	return err
}

// Compress sends COMPRESS DEFLATE (RFC 4978).
func (c *Client) Compress(ctx context.Context) error {
	if c.busy {
		return ErrBusy
	}
	if err := c.need("COMPRESS=DEFLATE"); err != nil {
		return err
	}
	res, err := c.c.Compress(ctx)
	return c.done("COMPRESS", res, err)
}

// Enable turns extensions on (RFC 5161) and returns everything the server has
// confirmed so far, in upper case.
func (c *Client) Enable(ctx context.Context, names ...string) ([]string, error) {
	if err := c.need("ENABLE"); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, argumentError("nothing to enable")
	}
	cmd := NewCommand("ENABLE")
	for _, n := range names {
		if !isAtom(n) {
			return nil, argumentError("not a capability name")
		}
		cmd.Atom(n)
	}
	if err := c.simple(ctx, cmd); err != nil {
		return nil, err
	}
	return c.Enabled(), nil
}

// ID exchanges implementation details (RFC 2971): it sends fields, which may be
// nil, and returns the server's, with names in lower case.
func (c *Client) ID(ctx context.Context, fields map[string]string) (map[string]string, error) {
	if err := c.need("ID"); err != nil {
		return nil, err
	}
	cmd := NewCommand("ID")
	if len(fields) == 0 {
		cmd.Atom("NIL")
	} else {
		cmd.Open()
		for _, k := range sortedKeys(fields) {
			cmd.Quoted(k).Quoted(fields[k])
		}
		cmd.Close()
	}
	server := map[string]string{}
	_, err := c.run(ctx, cmd, func(r *Response) {
		if r.data("ID") && len(r.Data) > 0 {
			l := r.Data[0].List
			for i := 0; i+1 < len(l); i += 2 {
				if !l[i+1].IsNil() {
					server[lower(l[i].Text())] = l[i+1].Text()
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return server, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Namespaces are the answer to NAMESPACE (RFC 2342).
type Namespaces struct {
	Personal, OtherUsers, Shared []Namespace
}

// Namespaces asks where the user's, other users' and shared mailboxes are.
func (c *Client) Namespaces(ctx context.Context) (Namespaces, error) {
	var out Namespaces
	if err := c.need("NAMESPACE"); err != nil {
		return out, err
	}
	_, err := c.run(ctx, NewCommand("NAMESPACE"), func(r *Response) {
		if p, o, s, ok := r.Namespaces(); ok {
			out = Namespaces{p, o, s}
		}
	})
	return out, err
}
