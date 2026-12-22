package maildir

import (
	"math"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Limits bound what reading a mailbox may use. A zero field keeps the default; a
// negative one removes the limit.
type Limits struct {
	// MaxControlFileBytes is the size of a keyword or UID list file. A larger
	// one is left unread, with [DefectMalformedControlFile]. Default 16 MiB.
	MaxControlFileBytes int64
	// MaxDefects is the number of defects a [Store] keeps. Default 10,000.
	MaxDefects int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxControlFileBytes: 16 << 20, MaxDefects: 10_000}
}

// Option configures a [Store].
type Option func(*config)

type config struct {
	limits    Limits
	separator byte
	unique    func() string
	now       func() time.Time
	host      string
}

// WithLimits sets resource limits.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithSeparator sets the character written between the unique part of a name and
// its flags: ':' or ';'. Another value is ignored. The default is ';' on Windows
// and ':' elsewhere. Both are always read.
func WithSeparator(separator byte) Option {
	return func(c *config) {
		if separator == ':' || separator == ';' {
			c.separator = separator
		}
	}
}

// WithUniqueNames supplies the unique part of delivered messages, for
// reproducible names. A name that is taken is asked for again, up to 100 times.
// The default is the specification's time, microseconds, process, counter and
// host.
func WithUniqueNames(next func() string) Option { return func(c *config) { c.unique = next } }

// WithClock sets the clock of default unique names. The default is [time.Now].
func WithClock(now func() time.Time) Option { return func(c *config) { c.now = now } }

// WithHostName sets the host of default unique names. The default is the
// machine's name.
func WithHostName(host string) Option { return func(c *config) { c.host = host } }

// deliveries numbers the default unique names of this process.
var deliveries atomic.Uint64

// hostEscapes keeps the host from ending a name's unique part or leaving its
// directory.
var hostEscapes = strings.NewReplacer("/", `\057`, ":", `\072`, ";", `\073`, `\`, `\134`, "\x00", "")

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	switch {
	case l.MaxControlFileBytes == 0:
		l.MaxControlFileBytes = d.MaxControlFileBytes
	case l.MaxControlFileBytes < 0:
		l.MaxControlFileBytes = math.MaxInt64 - 1
	}
	switch {
	case l.MaxDefects == 0:
		l.MaxDefects = d.MaxDefects
	case l.MaxDefects < 0:
		l.MaxDefects = math.MaxInt
	}
	if c.separator == 0 {
		c.separator = defaultSeparator()
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.unique == nil {
		host := c.host
		if host == "" {
			host, _ = os.Hostname()
		}
		if host == "" {
			host = "localhost"
		}
		host = hostEscapes.Replace(host)
		now := c.now
		c.unique = func() string {
			t := now()
			return strconv.FormatInt(t.Unix(), 10) + ".M" + strconv.Itoa(t.Nanosecond()/1000) +
				"P" + strconv.Itoa(os.Getpid()) + "Q" + strconv.FormatUint(deliveries.Add(1), 10) + "." + host
		}
	}
	return c
}
