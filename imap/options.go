package imap

import (
	"context"
	"crypto/tls"
	"io"
	"maps"
	"net"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
	"recursiveai.org/go/onemail/sasl"
)

// Security says how a connection is protected.
type Security uint8

const (
	// StartTLS requires STARTTLS (RFC 9051) and is the default: a connection
	// that cannot be encrypted fails, a PREAUTH greeting included. Port 143.
	StartTLS Security = iota
	// TLS encrypts from the first byte (RFC 8314). Port 993.
	TLS
	// StartTLSIfOffered uses STARTTLS when the server announces it and goes on
	// unencrypted when not. Whoever controls the network can switch it off, by
	// removing the announcement or greeting with PREAUTH, and read the
	// session: use it on trusted networks only. Port 143.
	StartTLSIfOffered
	// NoTLS never encrypts. Port 143.
	NoTLS
)

type config struct {
	wire          wire.Config
	limits        Limits
	security      Security
	credentials   *sasl.Credentials
	mechanisms    []sasl.Mechanism
	allowInsecure bool
	compress      bool
	utf8          bool
	clientID      map[string]string
	events        func(Event)
	noGreeting    bool
}

// Option configures a connection.
type Option func(*config)

func newConfig(opts []Option) *config {
	c := &config{}
	for _, o := range opts {
		o(c)
	}
	c.wire.ImplicitTLS = c.security == TLS
	c.limits = c.limits.withDefaults()
	c.wire.Limits.Line = c.limits.MaxLine
	c.wire.Limits.Literal = c.limits.MaxLiteral
	return c
}

// WithTLSConfig configures TLS; it is cloned. When ServerName is empty the host
// dialled is verified. By default certificates are checked against the
// system's roots and TLS 1.2 is the lowest version.
func WithTLSConfig(c *tls.Config) Option { return func(o *config) { o.wire.TLS = c } }

// WithSecurity sets how the connection is protected. The default is
// [StartTLS]. [DialConn] and [NewConn] do not send STARTTLS by themselves.
func WithSecurity(s Security) Option { return func(o *config) { o.security = s } }

// WithCredentials makes a Client authenticate after connecting, with the
// mechanisms [sasl.Select] picks from those the server offers, and with LOGIN
// when it offers none that fits and there is a password. LOGIN is not used to
// act as another identity (Credentials.AuthzID): connecting then fails.
func WithCredentials(cred sasl.Credentials) Option {
	return func(o *config) { o.credentials = &cred }
}

// WithMechanisms makes a Client authenticate after connecting with the first
// of these mechanisms that the server announces, instead of choosing by itself.
// A mechanism holds the state of one exchange: do not give the same ones to
// connections made at the same time.
func WithMechanisms(m ...sasl.Mechanism) Option { return func(o *config) { o.mechanisms = m } }

// TextTrace returns a function for [WithTrace] that writes a session to w a
// line at a time, "C: " before what was sent and "S: " before what was
// received. A line is cut after maxLine bytes; zero or less means 1,000.
func TextTrace(w io.Writer, maxLine int) func(sent bool, data []byte) {
	return wire.TextTrace(w, maxLine)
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

// WithDialer sets how the connection is opened.
func WithDialer(dial func(ctx context.Context, network, address string) (net.Conn, error)) Option {
	return func(o *config) { o.wire.Dial = dial }
}

// WithConnectTimeout bounds dialling and the TLS handshake. Default 30
// seconds; negative means none.
func WithConnectTimeout(d time.Duration) Option { return func(o *config) { o.wire.ConnectTimeout = d } }

// WithReadTimeout bounds each wait for the server. Default 2 minutes; negative
// means none. Idle waits as long as it needs to.
func WithReadTimeout(d time.Duration) Option { return func(o *config) { o.wire.ReadTimeout = d } }

// WithWriteTimeout bounds each write. Default 2 minutes; negative means none.
func WithWriteTimeout(d time.Duration) Option { return func(o *config) { o.wire.WriteTimeout = d } }

// WithTrace receives the bytes of the session, in plain text even inside TLS,
// with passwords replaced by asterisks. data is valid only during the call,
// which may come from two goroutines.
func WithTrace(trace func(sent bool, data []byte)) Option {
	return func(o *config) { o.wire.Trace = trace }
}

// WithLimits bounds what the server can make the client hold.
func WithLimits(l Limits) Option { return func(o *config) { o.limits = l } }

// AllowInsecureAuth lets passwords go over an unencrypted connection.
func AllowInsecureAuth() Option { return func(o *config) { o.allowInsecure = true } }

// WithCompression compresses the session (RFC 4978) once authenticated, when
// the server offers it.
func WithCompression() Option { return func(o *config) { o.compress = true } }

// WithUTF8 enables UTF8=ACCEPT (RFC 6855) once authenticated, when the server
// offers it.
func WithUTF8() Option { return func(o *config) { o.utf8 = true } }

// WithClientID sends these fields with ID (RFC 2971) after the greeting, when
// the server offers it.
func WithClientID(fields map[string]string) Option {
	fields = maps.Clone(fields)
	return func(o *config) { o.clientID = fields }
}

// WithoutGreeting makes DialConn and NewConn return without reading anything,
// for a stream whose greeting has been read already or that is not yet
// speaking IMAP. It does not apply to Dial and NewClient.
func WithoutGreeting() Option { return func(c *config) { c.noGreeting = true } }

// WithEventHandler calls f for every change a Client hears of, on the
// goroutine that reads it. f must not call the client.
func WithEventHandler(f func(Event)) Option { return func(o *config) { o.events = f } }
