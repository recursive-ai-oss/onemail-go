package krb5

import (
	"context"
	"net"
	"time"
)

// Limits bounds what the parsers and the client accept. A zero field keeps the
// default and a negative one removes the limit.
type Limits struct {
	// MaxFileSize is the largest configuration, keytab or credential cache
	// read, in bytes. Default 16 MiB.
	MaxFileSize int
	// MaxEntries is the most keys, tickets or configuration lines read from
	// one file. Default 65536.
	MaxEntries int
	// MaxReplySize is the largest reply accepted from a key distribution
	// centre. Default 1 MiB.
	MaxReplySize int
	// MaxIterations is the largest PBKDF2 iteration count a key distribution
	// centre may ask for. Default 1048576.
	MaxIterations int
	// MinIterations is the smallest count accepted from a key distribution
	// centre, whose first answer is not authenticated: a forged low count
	// would make the password easy to guess. Default 4096.
	MinIterations int
	// MaxReferrals is the most realms crossed to reach a service. Default 5,
	// as RFC 6806 section 8 suggests.
	MaxReferrals int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	set := func(v *int, d int) {
		switch {
		case *v == 0:
			*v = d
		case *v < 0:
			*v = 1<<31 - 1
		}
	}
	set(&l.MaxFileSize, 16<<20)
	set(&l.MaxEntries, 1<<16)
	set(&l.MaxReplySize, 1<<20)
	set(&l.MaxIterations, 1<<20)
	if l.MinIterations < 0 {
		l.MinIterations = 1
	} else if l.MinIterations == 0 {
		l.MinIterations = 4096
	}
	set(&l.MaxReferrals, 5)
	return l
}

// Resolver finds the key distribution centres of a realm in DNS. A
// *net.Resolver is one.
type Resolver interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
}

type options struct {
	config     *Config
	kdcs       map[string][]string
	resolver   Resolver
	dial       func(ctx context.Context, network, address string) (net.Conn, error)
	timeout    time.Duration
	kdcTimeout time.Duration
	now        func() time.Time
	limits     Limits
}

// Option configures a [Client] or a parser.
type Option func(*options)

func newOptions(opts []Option) options {
	o := options{timeout: 30 * time.Second, kdcTimeout: 5 * time.Second, now: time.Now}
	for _, f := range opts {
		f(&o)
	}
	o.limits = o.limits.withDefaults()
	if o.dial == nil {
		o.dial = (&net.Dialer{}).DialContext
	}
	return o
}

// WithConfig sets the realms, usually from a krb5.conf file.
func WithConfig(c *Config) Option { return func(o *options) { o.config = c } }

// WithKDC names the key distribution centres of a realm, as "host" or
// "host:port", in the order to try them. They replace the configuration's for
// that realm.
func WithKDC(realm string, addresses ...string) Option {
	return func(o *options) {
		if o.kdcs == nil {
			o.kdcs = map[string][]string{}
		}
		o.kdcs[realm] = append([]string(nil), addresses...)
	}
}

// WithResolver allows DNS SRV lookup for realms with no configured key
// distribution centre. Without it, DNS is never asked for one. The
// configuration's dns_lookup_kdc = false still turns it off.
func WithResolver(r Resolver) Option { return func(o *options) { o.resolver = r } }

// WithDialer sets how connections to key distribution centres are made. The
// network is "udp" or "tcp".
func WithDialer(dial func(ctx context.Context, network, address string) (net.Conn, error)) Option {
	return func(o *options) { o.dial = dial }
}

// WithTimeout bounds all the exchanges needed to obtain one ticket. The
// default is 30 seconds; zero or less keeps it.
func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.timeout = d
		}
	}
}

// WithKDCTimeout bounds one attempt at one key distribution centre before the
// next is tried. The default is 5 seconds; zero or less keeps it.
func WithKDCTimeout(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.kdcTimeout = d
		}
	}
}

// WithClock replaces time.Now.
func WithClock(now func() time.Time) Option { return func(o *options) { o.now = now } }

// WithLimits changes the limits.
func WithLimits(l Limits) Option { return func(o *options) { o.limits = l } }
