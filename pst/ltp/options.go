package ltp

import "math"

// Limits bound what reading a structure may use. A zero field keeps the
// default; a negative one removes the limit. Each value is the largest
// accepted.
type Limits struct {
	// MaxDefects is the number of defects a [Heap] keeps. Further ones are
	// replaced by a single
	// [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 1,000.
	MaxDefects int
	// MaxBTHDepth is the number of levels of a B-tree on a heap, the records
	// included. A deeper tree is not read. Default 9.
	MaxBTHDepth int
	// MaxValueBytes is the longest value [Value.Bytes] returns whole. Longer
	// ones can still be streamed with [Value.Open]. Default 256 MiB.
	MaxValueBytes int64
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxDefects: 1000, MaxBTHDepth: 9, MaxValueBytes: 256 << 20}
}

// Option configures how a heap is read.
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
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt)
	l.MaxBTHDepth = bound(l.MaxBTHDepth, d.MaxBTHDepth, math.MaxInt)
	l.MaxValueBytes = bound(l.MaxValueBytes, d.MaxValueBytes, math.MaxInt64)
	return l
}

func bound[T int | int64](v, def, none T) T {
	switch {
	case v == 0:
		return def
	case v < 0:
		return none
	}
	return v
}
