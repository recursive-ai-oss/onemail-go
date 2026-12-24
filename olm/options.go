package olm

import "math"

// Limits bound what reading an archive may use. A zero field keeps the default;
// a negative one removes the limit. Each value is the largest accepted.
//
// Reaching a limit is not an error: what is over it is left out or cut, a defect
// records that, and the rest of the archive is still read.
type Limits struct {
	// MaxXMLBytes is the decompressed size of one record file. Default 1 GiB.
	MaxXMLBytes int64
	// MaxXMLDepth is the nesting of elements; the root of a file is 1.
	// Default 64.
	MaxXMLDepth int
	// MaxElements is the number of elements in one record, itself included.
	// Default 1,000,000.
	MaxElements int
	// MaxTextLength is the number of characters in the text of one element or
	// in one attribute. Default 256 Mi.
	MaxTextLength int
	// MaxRecordBytes is the memory one record may take: its names, attributes
	// and text. Default 64 MiB.
	MaxRecordBytes int64
	// MaxExpansionRatio is the decompressed bytes of an entry for each
	// compressed byte, judged past 32 MiB. Default 1000.
	MaxExpansionRatio int64
	// MaxRecords is the number of records read from one record file; those
	// after it are left out. Default 1024 and one for each byte the file takes
	// in the archive.
	MaxRecords int
	// MaxEntries is the number of zip entries read. Default 50,000,000.
	MaxEntries int64
	// MaxDirectoryBytes is the size of the zip directory read. Default 4 GiB.
	MaxDirectoryBytes int64
	// MaxTotalBytes is the declared decompressed size of the entries together,
	// counted in the order of the zip directory. An entry that would pass it is
	// left out. It keeps what reading a small file costs small: many entries
	// that each expand far would otherwise add up. Default 128 MiB, or 64 times
	// the file if that is more.
	MaxTotalBytes int64
	// MaxDecoderBytes is the memory the decompressor of one entry may set up,
	// for the methods whose entries say how much that is (LZMA and PPMd).
	// Outlook uses neither. An entry that asks for more is left out. Default
	// 16 MiB.
	MaxDecoderBytes int64
	// MaxRecoveryBytes bounds the bytes [WithRecovery] passes over or reads
	// again while it searches a damaged file. Default 16 GiB.
	MaxRecoveryBytes int64
	// MaxFolders is the number of folders. Default 100,000.
	MaxFolders int
	// MaxFolderDepth is the number of names in a folder path. Default 64.
	MaxFolderDepth int
	// MaxDefects is the number of defects an [Archive] keeps, and each item.
	// Further ones are replaced by a single
	// [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 10,000.
	MaxDefects int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxXMLBytes:       1 << 30,
		MaxXMLDepth:       64,
		MaxElements:       1_000_000,
		MaxTextLength:     256 << 20,
		MaxRecordBytes:    64 << 20,
		MaxExpansionRatio: 1000,
		MaxEntries:        50_000_000,
		MaxDirectoryBytes: 4 << 30,
		MaxDecoderBytes:   16 << 20,
		MaxRecoveryBytes:  16 << 30,
		MaxFolders:        100_000,
		MaxFolderDepth:    64,
		MaxDefects:        10_000,
	}
}

// Option configures how an archive is read.
type Option func(*config)

type config struct {
	limits     Limits
	noChecksum bool
	recovery   bool
}

// WithLimits sets resource limits.
func WithLimits(l Limits) Option {
	return func(c *config) { c.limits = l }
}

// WithoutChecksum stops the checksums of zip entries from being verified. Their
// sizes still are.
func WithoutChecksum() Option {
	return func(c *config) { c.noChecksum = true }
}

// WithRecovery reads what it can of a damaged archive and says how whole each
// item is (see [item.Recovery], in the item's Provenance). An entry that fails its checksum or ends early
// yields what can be decoded, and an archive whose directory is damaged or
// missing is searched entry by entry, which keeps its list of entries in
// memory. A search that passes [Limits.MaxRecoveryBytes] gives the archive
// with what was found by then, and the defect [DefectRecoverySearchCut].
func WithRecovery() Option {
	return func(c *config) { c.recovery = true }
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	l.MaxXMLBytes = bound(l.MaxXMLBytes, d.MaxXMLBytes, math.MaxInt64-1)
	l.MaxXMLDepth = bound(l.MaxXMLDepth, d.MaxXMLDepth, math.MaxInt)
	l.MaxElements = bound(l.MaxElements, d.MaxElements, math.MaxInt)
	l.MaxTextLength = bound(l.MaxTextLength, d.MaxTextLength, math.MaxInt)
	l.MaxRecordBytes = bound(l.MaxRecordBytes, d.MaxRecordBytes, math.MaxInt64)
	l.MaxExpansionRatio = bound(l.MaxExpansionRatio, d.MaxExpansionRatio, math.MaxInt64)
	// Zero stays: the default depends on the size of the record file.
	l.MaxRecords = bound(l.MaxRecords, 0, math.MaxInt)
	l.MaxEntries = bound(l.MaxEntries, d.MaxEntries, math.MaxInt64)
	l.MaxDirectoryBytes = bound(l.MaxDirectoryBytes, d.MaxDirectoryBytes, math.MaxInt64)
	// Zero stays: the default depends on the size of the file.
	l.MaxTotalBytes = bound(l.MaxTotalBytes, 0, math.MaxInt64)
	l.MaxDecoderBytes = bound(l.MaxDecoderBytes, d.MaxDecoderBytes, -1)
	l.MaxRecoveryBytes = bound(l.MaxRecoveryBytes, d.MaxRecoveryBytes, -1)
	l.MaxFolders = bound(l.MaxFolders, d.MaxFolders, math.MaxInt)
	l.MaxFolderDepth = bound(l.MaxFolderDepth, d.MaxFolderDepth, math.MaxInt)
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt)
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
