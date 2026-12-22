package dkim

import "time"

// Limits bounds what verification may cost. A zero field keeps the default; a
// negative one removes the limit.
type Limits struct {
	// MaxHeaderFields is the number of header fields of a message. A message
	// with more is not verified. Default 10,000.
	MaxHeaderFields int
	// MaxSignatures is the number of DKIM signatures examined; later ones are
	// reported as ReasonTooManySignatures. Default 10.
	MaxSignatures int
	// MaxSignedHeaders is the number of names in one h= tag. Default 100.
	MaxSignedHeaders int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits { return newConfig(nil).limits }

type config struct {
	resolver          Resolver
	now               func() time.Time
	skew              time.Duration
	minBits           int
	limits            Limits
	allowBodyLength   bool
	allowSHA1         bool
	allowUnsignedFrom bool
	noOldestPass      bool
	noValidation      bool
}

// Option changes how signatures and ARC chains are verified.
type Option func(*config)

func newConfig(opts []Option) *config {
	c := &config{now: time.Now, skew: 5 * time.Minute, minBits: 1024}
	for _, o := range opts {
		o(c)
	}
	set := func(v *int, def int) {
		if *v == 0 {
			*v = def
		}
	}
	set(&c.limits.MaxHeaderFields, 10000)
	set(&c.limits.MaxSignatures, 10)
	set(&c.limits.MaxSignedHeaders, 100)
	if c.resolver == nil {
		c.resolver = defaultClient
	}
	return c
}

// WithResolver sets where key records are looked up. The default is a DNSClient
// using the system's name servers. A *net.Resolver also serves.
func WithResolver(r Resolver) Option { return func(c *config) { c.resolver = r } }

// WithClock sets the time signatures are judged at. The default is time.Now.
func WithClock(now func() time.Time) Option { return func(c *config) { c.now = now } }

// WithClockSkew sets how far in the future t= may be before the signature is
// flagged. Default 5 minutes. It does not extend x=.
func WithClockSkew(d time.Duration) Option { return func(c *config) { c.skew = d } }

// WithMinRSABits sets the smallest RSA key accepted. Default 1024. RFC 8301
// section 3.2 asks signers for 2048.
func WithMinRSABits(n int) Option { return func(c *config) { c.minBits = n } }

// WithLimits sets the cost limits.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// AllowBodyLengthLimit lets a signature pass when its l= leaves body content
// unsigned. By default it fails: anyone can append to such a message
// (RFC 6376 section 8.2).
func AllowBodyLengthLimit() Option { return func(c *config) { c.allowBodyLength = true } }

// AllowRSASHA1 accepts rsa-sha1 DKIM signatures, which RFC 8301 section 3.1
// forbids. ARC never accepts them.
func AllowRSASHA1() Option { return func(c *config) { c.allowSHA1 = true } }

// AllowUnsignedFrom lets a DKIM signature pass when the message has a From field
// the signature does not cover, which a mail reader may be the one to show
// (RFC 6376 section 8.15).
func AllowUnsignedFrom() Option { return func(c *config) { c.allowUnsignedFrom = true } }

// WithoutOldestPass skips verifying the older ARC message signatures, which only
// serves to find Chain.OldestPass.
func WithoutOldestPass() Option { return func(c *config) { c.noOldestPass = true } }

// WithoutValidation keeps a Sealer from validating the chain itself; a message
// that has a chain then needs its status given.
func WithoutValidation() Option { return func(c *config) { c.noValidation = true } }
