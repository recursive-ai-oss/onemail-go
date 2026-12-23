package pop3

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
	"recursiveai.org/go/onemail/sasl"
)

// Security says how a connection is protected.
type Security uint8

const (
	// StartTLS requires STLS (RFC 2595) and is the default. Port 110.
	StartTLS Security = iota
	// TLS encrypts from the first byte (RFC 8314). Port 995.
	TLS
	// StartTLSIfOffered uses STLS when the server announces it and goes on
	// unencrypted when not. Whoever controls the network can switch it off, by
	// removing the announcement, and read the session: use it on trusted
	// networks only. Port 110.
	StartTLSIfOffered
	// NoTLS never encrypts. Port 110.
	NoTLS
)

// Limits bounds what a server can make the client read. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// MaxLine is the longest line, without its line end. Default 1 MiB.
	MaxLine int
	// MaxResponse is the largest multi-line response held in memory: a listing,
	// or a message read by [Client.Message], [Client.Messages] or
	// [Client.Top]. Streamed bodies are not held and are not bounded. Default
	// 64 MiB.
	MaxResponse int
	// MaxReplyLines is the most lines of a CAPA or LANG listing. Default 1,000.
	MaxReplyLines int
	// MaxEntries is the most messages in a LIST or UIDL listing. Default
	// 1,000,000.
	MaxEntries int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxLine: 1 << 20, MaxResponse: DefaultMaxResponse, MaxReplyLines: 1000, MaxEntries: 1_000_000}
}

// What applies when no option or [Limits] field says otherwise.
const (
	// DefaultConnectTimeout bounds connecting; see [WithConnectTimeout].
	DefaultConnectTimeout = wire.DefaultConnectTimeout // 30 seconds
	// DefaultReadTimeout bounds each wait; see [WithReadTimeout].
	DefaultReadTimeout = wire.DefaultReadTimeout // 2 minutes
	// DefaultWriteTimeout bounds each write; see [WithWriteTimeout].
	DefaultWriteTimeout = wire.DefaultWriteTimeout // 2 minutes
	// DefaultMaxResponse is [Limits.MaxResponse].
	DefaultMaxResponse = wire.DefaultMaxResponse // 64 MiB
)

// DefaultPipelineWindow is the most commands in flight unless
// [WithPipelineWindow] says otherwise.
const DefaultPipelineWindow = 16

// maxPipelineWindow keeps the commands in flight far below a socket buffer, so
// that both sides can never block writing at once (RFC 2449 section 6.6).
const maxPipelineWindow = 1024

type config struct {
	wire          wire.Config
	security      Security
	credentials   *sasl.Credentials
	mechanisms    []sasl.Mechanism
	allowInsecure bool
	utf8          bool
	window        int
}

// Option configures a Conn or a Client. Options about authentication, UTF8 and
// pipelining do not affect a Conn's own commands, except
// [AllowInsecureAuth].
type Option func(*config)

func newConfig(opts []Option) *config {
	c := &config{window: DefaultPipelineWindow}
	for _, o := range opts {
		o(c)
	}
	c.wire.ImplicitTLS = c.security == TLS
	return c
}

// WithSecurity sets how the connection is protected. The default is
// [StartTLS].
func WithSecurity(s Security) Option { return func(c *config) { c.security = s } }

// WithTLSConfig sets the TLS configuration, which is cloned. With an empty
// ServerName the host connected to is checked against the certificate. The
// default verifies against the system's roots and accepts TLS 1.2 and later.
func WithTLSConfig(t *tls.Config) Option { return func(c *config) { c.wire.TLS = t } }

// WithDialer sets the function that opens connections, such as a proxy's. The
// default is a net.Dialer.
func WithDialer(dial func(ctx context.Context, network, address string) (net.Conn, error)) Option {
	return func(c *config) { c.wire.Dial = dial }
}

// WithConnectTimeout bounds connecting and the TLS handshake. The default is
// 30 seconds; a negative value removes the bound.
func WithConnectTimeout(d time.Duration) Option {
	return func(c *config) { c.wire.ConnectTimeout = d }
}

// WithReadTimeout bounds each wait for the server. The default is 2 minutes; a
// negative value removes the bound.
func WithReadTimeout(d time.Duration) Option { return func(c *config) { c.wire.ReadTimeout = d } }

// WithWriteTimeout bounds each write of up to 64 KiB. The default is 2
// minutes; a negative value removes the bound.
func WithWriteTimeout(d time.Duration) Option { return func(c *config) { c.wire.WriteTimeout = d } }

// WithTrace passes every byte sent and received to f, in plain text even inside
// TLS. The bytes of passwords, digests, tokens and authentication responses are
// replaced by asterisks. data is valid only during the call. See [TextTrace].
func WithTrace(f func(sent bool, data []byte)) Option {
	return func(c *config) { c.wire.Trace = f }
}

// TextTrace returns a function for [WithTrace] that writes a session to w a
// line at a time, "C: " before what was sent and "S: " before what was
// received. A line is cut after maxLine bytes; zero or less means 1,000.
func TextTrace(w io.Writer, maxLine int) func(sent bool, data []byte) {
	return wire.TextTrace(w, maxLine)
}

// WithLimits sets the reading limits.
func WithLimits(l Limits) Option {
	return func(c *config) {
		c.wire.Limits = wire.Limits{Line: l.MaxLine, Response: l.MaxResponse, ReplyLines: l.MaxReplyLines, Items: l.MaxEntries}
	}
}

// WithCredentials makes a Client authenticate after connecting, with the
// mechanisms [sasl.Select] picks from those the server offers, and with USER
// and PASS when it offers none that fits and there is a password. They are not
// used to act as another identity (Credentials.AuthzID): connecting then fails.
func WithCredentials(cred sasl.Credentials) Option {
	return func(c *config) { c.credentials = &cred }
}

// WithMechanisms makes a Client authenticate with the given mechanisms, tried
// in this order, instead of choosing by itself. The next one is tried only when
// one may not run without TLS: a server's refusal ends the attempt. A
// mechanism holds the state of one exchange: do not give the same ones to
// connections made at the same time.
func WithMechanisms(m ...sasl.Mechanism) Option { return func(c *config) { c.mechanisms = m } }

// AllowInsecureAuth lets passwords, digests and tokens go over an
// unencrypted connection.
func AllowInsecureAuth() Option { return func(c *config) { c.allowInsecure = true } }

// WithUTF8 makes a Client send UTF8 (RFC 6856) before authenticating, when the
// server announces it, so that messages with internationalized headers are
// given as they are.
func WithUTF8() Option { return func(c *config) { c.utf8 = true } }

// WithPipelineWindow sets the most commands a Client has in flight when the
// server announces PIPELINING. The default is [DefaultPipelineWindow]; values
// below 1 are ignored and values above 1,024 are taken as 1,024.
func WithPipelineWindow(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.window = min(n, maxPipelineWindow)
		}
	}
}

// WithoutPipelining sends one command at a time even when the server announces
// PIPELINING (RFC 2449 section 6.6).
func WithoutPipelining() Option { return func(c *config) { c.window = 1 } }
