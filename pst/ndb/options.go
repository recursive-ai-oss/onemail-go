package ndb

import "math"

// Limits bound what reading a file may use. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted.
//
// Reaching a limit is not an error: what is over it is left out and a defect
// records that.
type Limits struct {
	// MaxDefects is the number of defects a [File] keeps. Further ones are
	// replaced by a single
	// [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 100,000.
	MaxDefects int
	// MaxDataTreeBlocks is the number of data blocks of one data tree. Default
	// 4,194,304.
	MaxDataTreeBlocks int
	// MaxSubnodes is the number of entries of one subnode tree. Default
	// 1,048,576.
	MaxSubnodes int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxDefects: 100_000, MaxDataTreeBlocks: 4 << 20, MaxSubnodes: 1 << 20}
}

// Option configures how a file is read.
type Option func(*Limits)

// WithLimits sets resource limits.
func WithLimits(l Limits) Option {
	return func(c *Limits) { *c = l }
}

func newLimits(opts []Option) Limits {
	var l Limits
	for _, o := range opts {
		o(&l)
	}
	d := DefaultLimits()
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects)
	l.MaxDataTreeBlocks = bound(l.MaxDataTreeBlocks, d.MaxDataTreeBlocks)
	l.MaxSubnodes = bound(l.MaxSubnodes, d.MaxSubnodes)
	return l
}

// bound resolves one limit: zero is the default, negative is none.
func bound(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return math.MaxInt
	}
	return v
}
