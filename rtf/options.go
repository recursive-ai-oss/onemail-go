package rtf

import (
	"math"
)

// Limits bounds the work done on hostile input. A zero field keeps the default
// and a negative one removes the limit. Each value is the largest accepted.
type Limits struct {
	// MaxDecompressedBytes is the most bytes [Decompress] produces. Default
	// 256 MiB.
	MaxDecompressedBytes int
	// MaxExpansionRatio is the largest accepted ratio of the size a
	// compressed stream states to the size it has. Default 20; honest data
	// stays under 9.
	MaxExpansionRatio float64
	// MaxGroupDepth is the deepest group nesting read. Default 1000.
	MaxGroupDepth int
	// MaxTextBytes is the most document text [ToHTML] keeps, and the longest
	// plain text it returns. Default 64 MiB.
	MaxTextBytes int
	// MaxNodes is the most paragraphs, text runs, cells and pictures [ToHTML]
	// builds. Default 1,000,000.
	MaxNodes int
	// MaxPictureBytes is the largest picture [ToHTML] keeps. Default 16 MiB.
	MaxPictureBytes int
	// MaxTotalPictureBytes is the most picture bytes [ToHTML] keeps from one
	// document. Default 64 MiB.
	MaxTotalPictureBytes int
	// MaxDefects is the most defects listed. Default 256.
	MaxDefects int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits { return newOptions(nil).limits }

// Option configures a function of this package. An option a function has no
// use for is ignored.
type Option func(*options)

type options struct {
	limits     Limits
	codePages  func(int) (func([]byte) string, bool)
	contentIDs bool
}

// WithLimits sets the resource limits.
func WithLimits(l Limits) Option { return func(o *options) { o.limits = l } }

// WithCodePages replaces the decoders of Windows code pages (1252, 932,
// 10000 and so on) used for the text of a document. lookup returns false for a
// page it does not know; the document's own code page is then used and
// reported. By default the decoders of the charset package are used.
func WithCodePages(lookup func(codePage int) (decode func([]byte) string, ok bool)) Option {
	return func(o *options) { o.codePages = lookup }
}

// WithContentIDs makes [ToHTML] refer to pictures as "cid:" plus
// Image.ContentID, for a caller that attaches them to a message. By default
// the HTML holds them as data URIs.
func WithContentIDs() Option { return func(o *options) { o.contentIDs = true } }

func newOptions(opts []Option) options {
	var o options
	for _, f := range opts {
		f(&o)
	}
	l := &o.limits
	setLimit(&l.MaxDecompressedBytes, 256<<20)
	switch {
	case l.MaxExpansionRatio == 0 || math.IsNaN(l.MaxExpansionRatio):
		l.MaxExpansionRatio = 20
	case l.MaxExpansionRatio < 0:
		l.MaxExpansionRatio = math.Inf(1)
	}
	setLimit(&l.MaxGroupDepth, 1000)
	setLimit(&l.MaxTextBytes, 64<<20)
	setLimit(&l.MaxNodes, 1_000_000)
	setLimit(&l.MaxPictureBytes, 16<<20)
	setLimit(&l.MaxTotalPictureBytes, 64<<20)
	setLimit(&l.MaxDefects, 256)
	return o
}

func setLimit(v *int, def int) {
	switch {
	case *v == 0:
		*v = def
	case *v < 0:
		*v = math.MaxInt
	}
}
