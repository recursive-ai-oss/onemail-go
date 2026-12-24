package dbx

import "math"

// Limits bound what reading a file may use. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted.
//
// Reaching a limit is not an error: what is over it is left out or cut, and a
// defect records that.
type Limits struct {
	// MaxRecordBytes is the body of one record: what the store holds about a
	// message or folder. A larger record is skipped. Default 1 MiB.
	MaxRecordBytes int
	// MaxTreeDepth is the number of index nodes from the root to a leaf, both
	// included. Deeper nodes are skipped. Default 32.
	MaxTreeDepth int
	// MaxMessageBytes is the length of one message. A longer one is cut.
	// Default 2 GiB.
	MaxMessageBytes int64
	// MaxTotalTextBytes is the text of the messages of one file together,
	// each message counted once however often it is read. Messages of a sound
	// file share none, so together they are smaller than it; a damaged one may
	// name the same text from every message. A message that does not fit is
	// cut. Default 1 MiB, or 4 times the file if that is more.
	MaxTotalTextBytes int64
	// MaxFolders is the number of folders a [Store] lists from Folders.dbx.
	// Default 100,000.
	MaxFolders int
	// MaxDefects is the number of defects a [File] or [Store] keeps. Further
	// ones are replaced by a single [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 10,000.
	MaxDefects int
	// MaxSegments is the number of segments recovery looks at; those past it
	// in the file are not recovered. Default 4,194,304, which is 2 GiB of
	// message text.
	MaxSegments int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxRecordBytes:  1 << 20,
		MaxTreeDepth:    32,
		MaxMessageBytes: 2 << 30,
		MaxFolders:      100_000,
		MaxDefects:      10_000,
		MaxSegments:     1 << 22,
	}
}

// Option configures how files are read.
type Option func(*config)

type config struct{ limits Limits }

// WithLimits sets resource limits.
func WithLimits(l Limits) Option {
	return func(c *config) { c.limits = l }
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	l.MaxRecordBytes = bound(l.MaxRecordBytes, d.MaxRecordBytes, math.MaxInt)
	l.MaxTreeDepth = bound(l.MaxTreeDepth, d.MaxTreeDepth, math.MaxInt)
	// Zero stays: the default depends on the size of the file.
	l.MaxTotalTextBytes = bound(l.MaxTotalTextBytes, 0, math.MaxInt64)
	l.MaxMessageBytes = bound(l.MaxMessageBytes, d.MaxMessageBytes, math.MaxInt64)
	l.MaxFolders = bound(l.MaxFolders, d.MaxFolders, math.MaxInt)
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt)
	l.MaxSegments = bound(l.MaxSegments, d.MaxSegments, math.MaxInt)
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
