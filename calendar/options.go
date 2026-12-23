package calendar

import (
	"sync"
	"time"
)

// ExpandLimits bound an expansion. A zero field keeps the default; a negative
// one removes the limit.
type ExpandLimits struct {
	// MaxOccurrences is the most occurrences yielded. Default 100,000.
	MaxOccurrences int
	// MaxIterationsWithoutHit is the most periods of one rule in a row that may
	// hold no instance, after which the rule ends: rules that never match, such
	// as BYMONTH=2;BYMONTHDAY=30, end here or at the year 9999. Default
	// 1,000,000.
	MaxIterationsWithoutHit int
	// MaxInstancesScanned is the most instances and empty periods examined
	// without yielding, over the whole expansion. Default 5,000,000.
	MaxInstancesScanned int
}

// DefaultExpandLimits returns the limits used when none are given.
func DefaultExpandLimits() ExpandLimits { return ExpandLimits{100_000, 1_000_000, 5_000_000} }

func resolve(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return int(^uint(0) >> 1)
	}
	return v
}

type config struct {
	limits       ExpandLimits
	shared       *ExpandBudget
	window       bool
	from, to     time.Time
	startingIn   bool
	skip         bool
	noDatabase   bool
	noWindowsIDs bool
}

// Option changes how recurrences are expanded and zones resolved.
type Option func(*config)

// Between keeps the occurrences that overlap the half-open span from start to
// end: those that begin before end and finish after start, a zero-length one
// having to begin inside. Dates and floating times have no instant and are
// compared by their wall-clock reading as if it were UTC.
func Between(start, end time.Time) Option {
	return func(c *config) { c.window, c.from, c.to = true, start, end }
}

// StartingIn makes [Between] keep only the occurrences that begin in the span.
func StartingIn() Option { return func(c *config) { c.startingIn = true } }

// SkipMissingTimes drops a rule instance whose wall-clock time does not exist,
// because clocks jump over it, without counting it against COUNT. By default
// it is read with the offset from before the jump (RFC 5545 section 3.3.5).
func SkipMissingTimes() Option { return func(c *config) { c.skip = true } }

// ExpandBudget bounds the work of several expansions together, such as those
// of a caller that expands a file object by object. It is safe for concurrent
// use. Expansions that share one depend on the order they are made in. The
// zero value is a spent budget; [NewExpandBudget] makes one to spend.
type ExpandBudget struct {
	mu    sync.Mutex
	left  int
	zones zonePool
}

// NewExpandBudget returns a budget of that many instances looked at, as
// [ExpandLimits.MaxInstancesScanned] counts them; 0 is the default of that
// limit and a negative number removes it. Each expansion that shares it also
// has 1,000 of its own, so that a plain series still comes out once the budget
// is spent. The expansions also share what their VTIMEZONEs may compute, which
// has a fixed bound.
func NewExpandBudget(instances int) *ExpandBudget {
	b := &ExpandBudget{left: resolve(instances, DefaultExpandLimits().MaxInstancesScanned)}
	b.zones.listed.Store(zoneListPool)
	b.zones.sought.Store(zoneSeekPool)
	return b
}

// ownInstances is what each expansion has beside a shared budget.
const ownInstances = 1000

// WithExpandBudget has the expansion count against b as well as against its
// own limits. A resolver made with it, by [Calendar.Zones] or [NewZones], draws
// on the same bound for VTIMEZONEs. A nil b is no budget.
func WithExpandBudget(b *ExpandBudget) Option { return func(c *config) { c.shared = b } }

// WithExpandLimits sets the limits of expansion.
func WithExpandLimits(l ExpandLimits) Option { return func(c *config) { c.limits = l } }

// WithoutZoneDatabase resolves zone names only from the file's VTIMEZONEs and
// the names of UTC, so that results do not depend on the host.
func WithoutZoneDatabase() Option { return func(c *config) { c.noDatabase = true } }

// WithoutWindowsNames does not map Windows zone names, such as "Eastern
// Standard Time", to IANA zones.
func WithoutWindowsNames() Option { return func(c *config) { c.noWindowsIDs = true } }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d := DefaultExpandLimits()
	c.limits.MaxOccurrences = resolve(c.limits.MaxOccurrences, d.MaxOccurrences)
	c.limits.MaxIterationsWithoutHit = resolve(c.limits.MaxIterationsWithoutHit, d.MaxIterationsWithoutHit)
	c.limits.MaxInstancesScanned = resolve(c.limits.MaxInstancesScanned, d.MaxInstancesScanned)
	return c
}
