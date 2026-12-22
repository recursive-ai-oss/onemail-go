package msg

import "math"

// Limits bound what reading a file may use. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted.
//
// Reaching a limit is not an error: what is over it is left out, and a defect
// records that. The other properties, recipients and attachments are kept.
type Limits struct {
	// MaxProperties is the number of properties of one message, recipient or
	// attachment. Default 1,048,576.
	MaxProperties int
	// MaxRecipients is the number of recipients of one message. Default 65,536,
	// well past the 2,048 MS-OXMSG names, which real files exceed.
	MaxRecipients int
	// MaxAttachments is the number of attachments of one message. Default
	// 65,536.
	MaxAttachments int
	// MaxDepth is the number of levels of embedded messages below the top one.
	// A deeper one is kept as a storage. Default 32.
	MaxDepth int
	// MaxValues is the number of values of one multi-valued property. Default
	// 1,048,576.
	MaxValues int
	// MaxValueBytes is the length of one value. A longer one reads as empty.
	// Default 1 GiB.
	MaxValueBytes int64
	// MaxDefects is the number of defects [File.Defects] keeps. Further ones
	// are counted and replaced by a single
	// [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 10,000,
	// which is also the most the message's own Defects method returns.
	MaxDefects int
	// MaxRecoveryBytes bounds what [WithRecovery] searches for a lost
	// directory. Default 1 GiB.
	MaxRecoveryBytes int64
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxProperties:    1 << 20,
		MaxRecipients:    1 << 16,
		MaxAttachments:   1 << 16,
		MaxDepth:         32,
		MaxValues:        1 << 20,
		MaxValueBytes:    1 << 30,
		MaxDefects:       10_000,
		MaxRecoveryBytes: 1 << 30,
	}
}

// Option configures how files are read.
type Option func(*config)

type config struct {
	limits   Limits
	recovery bool
}

// WithLimits sets resource limits.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithRecovery reads what it can of a damaged file, which is otherwise
// refused. A sound file reads exactly as without it.
// [Limits.MaxRecoveryBytes] bounds what is searched for a lost directory.
// Damage inside a stream's bytes is not detected. A search that passes the bound
// gives a message of what was found by then, which may be nothing, with the
// defect [DefectRecoverySearchCut].
//
// The message of a damaged file has an [item.Recovery] in its provenance, with
// status partial: what is missing cannot always be told, so none is taken to
// be whole. It states no ranges.
func WithRecovery() Option {
	return func(c *config) { c.recovery = true }
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	l.MaxProperties = bound(l.MaxProperties, d.MaxProperties, math.MaxInt32)
	l.MaxRecipients = bound(l.MaxRecipients, d.MaxRecipients, math.MaxInt32)
	l.MaxAttachments = bound(l.MaxAttachments, d.MaxAttachments, math.MaxInt32)
	l.MaxDepth = bound(l.MaxDepth, d.MaxDepth, math.MaxInt32)
	l.MaxValues = bound(l.MaxValues, d.MaxValues, math.MaxInt32)
	l.MaxValueBytes = bound(l.MaxValueBytes, d.MaxValueBytes, math.MaxInt64)
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt32)
	l.MaxRecoveryBytes = bound(l.MaxRecoveryBytes, d.MaxRecoveryBytes, -1)
	return c
}

// bound resolves one limit: zero is the default, negative is none.
func bound[T int | int64](v, def, none T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return none
	}
	return v
}
