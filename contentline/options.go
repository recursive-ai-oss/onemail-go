package contentline

// Limits bound what reading does with hostile input. A zero field keeps the
// default; a negative one removes the limit. Nothing is lost when a limit
// applies: an unchanged document still writes back identical.
type Limits struct {
	// MaxLineBytes is the longest unfolded line; the rest of a longer one is
	// left out of its value. Default 16 MiB.
	MaxLineBytes int
	// MaxDepth is the deepest component nesting; deeper BEGIN and END lines
	// are ordinary properties. Default 32.
	MaxDepth int
	// MaxComponents is the most components; further BEGIN and END lines are
	// ordinary properties. Default 1,000,000.
	MaxComponents int
	// MaxProperties is the most lines stored one by one; the rest of the input
	// is kept as one malformed line. Default 2,000,000.
	MaxProperties int
	// MaxTotalBytes is the most input read into lines; the rest, from a line
	// end, is kept as one malformed line. Default 512 MiB.
	MaxTotalBytes int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxLineBytes:  16 << 20,
		MaxDepth:      32,
		MaxComponents: 1_000_000,
		MaxProperties: 2_000_000,
		MaxTotalBytes: 512 << 20,
	}
}

func resolveLimit(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return int(^uint(0) >> 1)
	}
	return v
}

type config struct {
	limits Limits
	noQP   bool
	noB64  bool
}

// Option changes how input is read.
type Option func(*config)

// WithLimits sets the limits of reading.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithoutQuotedPrintableSoftBreaks reads a "=" at the end of a
// quoted-printable line as text instead of joining the next line to it.
func WithoutQuotedPrintableSoftBreaks() Option { return func(c *config) { c.noQP = true } }

// WithoutBase64Continuation stops unindented base64 lines, which vCard 2.1
// writers produce, from being joined to the property that holds them.
func WithoutBase64Continuation() Option { return func(c *config) { c.noB64 = true } }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d := DefaultLimits()
	l := &c.limits
	l.MaxLineBytes = resolveLimit(l.MaxLineBytes, d.MaxLineBytes)
	l.MaxDepth = resolveLimit(l.MaxDepth, d.MaxDepth)
	l.MaxComponents = resolveLimit(l.MaxComponents, d.MaxComponents)
	l.MaxProperties = resolveLimit(l.MaxProperties, d.MaxProperties)
	l.MaxTotalBytes = resolveLimit(l.MaxTotalBytes, d.MaxTotalBytes)
	return c
}
