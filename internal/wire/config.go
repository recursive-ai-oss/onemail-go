package wire

import (
	"context"
	"crypto/tls"
	"net"
	"time"
)

// Limits bounds what a server can make a client read. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// Line is the longest line, without its line end. Default 1 MiB.
	Line int
	// Response is the largest response made of several lines, held literals
	// included. The protocol readers enforce it. Default 64 MiB.
	Response int
	// ReplyLines is the most lines of one SMTP reply or one multi-line POP3
	// listing header. Default 1,000.
	ReplyLines int
	// Literal is the largest literal accepted, streamed ones included.
	// Default 4 GiB.
	Literal int64
	// BufferedLiteral is the largest literal held in memory. Default 16 MiB.
	BufferedLiteral int
	// Nesting is the deepest list nesting. Default 64.
	Nesting int
	// Items is the most values in one response. Default 1,000,000.
	Items int
}

const maxInt = int(^uint(0) >> 1)

// WithDefaults returns l with zero fields replaced by the defaults and negative
// ones by the largest value.
func (l Limits) WithDefaults() Limits {
	set := func(v *int, def int) {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = maxInt
		}
	}
	set(&l.Line, 1<<20)
	set(&l.Response, DefaultMaxResponse)
	set(&l.ReplyLines, 1000)
	set(&l.BufferedLiteral, 16<<20)
	set(&l.Nesting, 64)
	set(&l.Items, 1_000_000)
	switch {
	case l.Literal == 0:
		l.Literal = 4 << 30
	case l.Literal < 0:
		l.Literal = 1<<63 - 1
	}
	return l
}

// TraceFunc receives the bytes of a session as they are read and written, in
// plain text even inside TLS or compression. Bytes of secrets are replaced by
// asterisks. data is valid only during the call. It is called from the reading
// and from the writing goroutine.
type TraceFunc func(sent bool, data []byte)

// The time limits of a Config that sets none.
const (
	DefaultConnectTimeout = 30 * time.Second
	DefaultReadTimeout    = 2 * time.Minute
	DefaultWriteTimeout   = 2 * time.Minute
)

// DefaultMaxResponse is the Response limit of Limits that set none.
const DefaultMaxResponse = 64 << 20

// Config is how a connection is made and used.
type Config struct {
	// TLS configures encryption; it is cloned. When ServerName is empty the
	// host connected to is used. Nil means certificates are verified against
	// the system's roots and TLS 1.2 is the lowest version.
	TLS *tls.Config
	// ImplicitTLS starts TLS before the first byte.
	ImplicitTLS bool
	// Dial opens the connection. Nil means a net.Dialer.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// ConnectTimeout bounds dialing with an implicit handshake, and a later
	// handshake. Zero means 30 seconds, negative none.
	ConnectTimeout time.Duration
	// ReadTimeout bounds each wait for bytes. Zero means 2 minutes, negative
	// none.
	ReadTimeout time.Duration
	// WriteTimeout bounds each write of up to 64 KiB. Zero means 2 minutes,
	// negative none.
	WriteTimeout time.Duration
	// Trace receives the session's bytes. Nil means none.
	Trace TraceFunc
	// Limits bounds what is read.
	Limits Limits
}

func timeout(d, def time.Duration) time.Duration {
	switch {
	case d == 0:
		return def
	case d < 0:
		return 0
	}
	return d
}
