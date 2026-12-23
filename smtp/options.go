package smtp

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
	// StartTLS requires STARTTLS (RFC 3207) and is the default. Port 587.
	StartTLS Security = iota
	// TLS encrypts from the first byte (RFC 8314). Port 465.
	TLS
	// StartTLSIfOffered uses STARTTLS when the server announces it and goes on
	// unencrypted when not. Whoever controls the network can switch it off, by
	// removing the announcement: use it on trusted networks only. Port 587.
	StartTLSIfOffered
	// NoTLS never encrypts. Port 25.
	NoTLS
)

// Limits bounds what a server can make the client read. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// MaxLine is the longest reply line, without its line end. Default 1 MiB.
	MaxLine int
	// MaxResponse is the largest reply in bytes. Default 64 MiB.
	MaxResponse int
	// MaxReplyLines is the most lines of one reply. Default 1,000.
	MaxReplyLines int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxLine: 1 << 20, MaxResponse: DefaultMaxResponse, MaxReplyLines: 1000}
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

// DefaultChunkSize is the size of a BDAT chunk unless [WithChunkSize] says
// otherwise.
const DefaultChunkSize = 256 << 10

type config struct {
	wire          wire.Config
	security      Security
	credentials   *sasl.Credentials
	mechanisms    []sasl.Mechanism
	allowInsecure bool
	localName     string
	noPipelining  bool
	noChunking    bool
	noNormalize   bool
	chunkSize     int
	send          []SendOption
}

// Option configures a Conn or a Client. Options about sending and
// authentication do not affect a Conn's own commands, except
// [AllowInsecureAuth].
type Option func(*config)

func newConfig(opts []Option) *config {
	c := &config{localName: "localhost", chunkSize: DefaultChunkSize}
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
// TLS. The bytes of passwords, tokens and authentication responses are replaced
// by asterisks. data is valid only during the call. See [TextTrace].
func WithTrace(f func(sent bool, data []byte)) Option {
	return func(c *config) { c.wire.Trace = f }
}

// TextTrace returns a function for [WithTrace] that writes a session to w a
// line at a time, "C: " before what was sent and "S: " before what was received.
// A line is cut after maxLine bytes; zero or less means 1,000.
func TextTrace(w io.Writer, maxLine int) func(sent bool, data []byte) {
	return wire.TextTrace(w, maxLine)
}

// WithLimits sets the reading limits.
func WithLimits(l Limits) Option {
	return func(c *config) {
		c.wire.Limits = wire.Limits{Line: l.MaxLine, Response: l.MaxResponse, ReplyLines: l.MaxReplyLines}
	}
}

// WithCredentials makes a Client authenticate after connecting, with the
// mechanisms [sasl.Select] picks from those the server offers. Connecting fails
// when none of them can act as the Credentials.AuthzID asked for.
func WithCredentials(cred sasl.Credentials) Option {
	return func(c *config) { c.credentials = &cred }
}

// WithMechanisms makes a Client authenticate with the given mechanisms, tried
// in this order, instead of choosing by itself. The next one is tried only when
// the server says it does not have a mechanism (504) or finds it too weak
// (534). A mechanism holds the state of one exchange: do not give the same ones
// to connections made at the same time.
func WithMechanisms(m ...sasl.Mechanism) Option { return func(c *config) { c.mechanisms = m } }

// AllowInsecureAuth lets passwords and tokens go over an unencrypted
// connection.
func AllowInsecureAuth() Option { return func(c *config) { c.allowInsecure = true } }

// WithLocalName sets the name a Client gives in EHLO. The default is
// "localhost"; give the machine's public name to servers that check it.
func WithLocalName(name string) Option { return func(c *config) { c.localName = name } }

// WithoutPipelining sends one command at a time even when the server announces
// PIPELINING (RFC 2920).
func WithoutPipelining() Option { return func(c *config) { c.noPipelining = true } }

// WithoutChunking sends messages with DATA even when the server announces
// CHUNKING (RFC 3030).
func WithoutChunking() Option { return func(c *config) { c.noChunking = true } }

// WithChunkSize sets the size of BDAT chunks. The default is
// [DefaultChunkSize].
func WithChunkSize(n int) Option {
	return func(c *config) {
		if n > 0 {
			c.chunkSize = min(n, 64<<20)
		}
	}
}

// WithoutLineEndingNormalization sends bare CR and bare LF as they are. A
// server that reads them as line ends can then be made to see commands inside a
// message, so use it only for messages whose origin you trust.
func WithoutLineEndingNormalization() Option { return func(c *config) { c.noNormalize = true } }

// WithSendOptions sets options for every message a Client sends. Options given
// to [Client.Send] come after them.
func WithSendOptions(opts ...SendOption) Option {
	return func(c *config) { c.send = append(c.send, opts...) }
}
