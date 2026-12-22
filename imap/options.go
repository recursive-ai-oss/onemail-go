package imap

import (
	"context"
	"crypto/tls"
	"maps"
	"net"
	"time"

	"recursiveai.org/go/onemail/internal/wire"
)

// StartTLSMode says whether a connection that is not yet encrypted is upgraded
// with STARTTLS.
type StartTLSMode uint8

const (
	// StartTLSOpportunistic upgrades when the server offers STARTTLS. It is
	// the default. Passwords are still never sent unencrypted.
	StartTLSOpportunistic StartTLSMode = iota
	// StartTLSRequired fails when the connection cannot be encrypted,
	// a PREAUTH greeting included.
	StartTLSRequired
	// StartTLSDisabled never upgrades.
	StartTLSDisabled
)

type config struct {
	wire          wire.Config
	limits        Limits
	startTLS      StartTLSMode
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
	c.limits = c.limits.withDefaults()
	c.wire.Limits.Line = c.limits.MaxLine
	c.wire.Limits.Literal = c.limits.MaxLiteral
	return c
}

// WithTLSConfig configures TLS; it is cloned. When ServerName is empty the host
// dialled is verified. By default certificates are checked against the
// system's roots and TLS 1.2 is the lowest version.
func WithTLSConfig(c *tls.Config) Option { return func(o *config) { o.wire.TLS = c } }

// WithImplicitTLS starts TLS before the first byte, as on port 993.
func WithImplicitTLS() Option { return func(o *config) { o.wire.ImplicitTLS = true } }

// WithStartTLS sets when STARTTLS is used. It applies to Dial and NewClient.
func WithStartTLS(mode StartTLSMode) Option { return func(o *config) { o.startTLS = mode } }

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
