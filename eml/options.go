package eml

import "recursiveai.org/go/onemail/item"

// Limits bounds what reading a message may cost. Each is the largest value
// accepted. A zero field keeps the default; a negative one removes the limit.
//
// Reaching a limit is not an error. It is reported as a defect and the input
// beyond it is kept, unparsed, as body text, so nothing is lost.
type Limits struct {
	// MaxDepth is how deeply entities may nest; the message itself is depth 0.
	// A deeper multipart or message is read as a leaf. Default 64.
	MaxDepth int
	// MaxEntities is the number of entities in a message, the message itself
	// included. Default 10,000.
	MaxEntities int
	// MaxHeaderBlockBytes is the size of one entity's header block.
	// Default 1 MiB.
	MaxHeaderBlockBytes int
	// MaxHeaderFieldBytes is the size of one header field with its folded
	// lines. Default 256 KiB.
	MaxHeaderFieldBytes int
	// MaxHeadersPerEntity is the number of fields in one header block.
	// Default 10,000.
	MaxHeadersPerEntity int
	// MaxBoundaryLength is the length of a multipart boundary. A multipart
	// with a longer one is read as a leaf. Default 255.
	MaxBoundaryLength int
	// MaxDefects is the number of defects a Message keeps. Further ones are
	// replaced by a single defect-limit-exceeded. A Reader keeps none, so it
	// does not apply there. Default 10,000.
	MaxDefects int
	// MaxTotalBytes is how much input is read. Input beyond it is not read and
	// the message reports itself truncated. Default 2 GiB minus one byte.
	MaxTotalBytes int64
	// MaxReportBytes is how much of the body of a machine-readable report part
	// is read. Default 16 MiB.
	MaxReportBytes int64
	// MaxReportFields is the number of fields read from such a body.
	// Default 100,000.
	MaxReportFields int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxDepth:            64,
		MaxEntities:         10_000,
		MaxHeaderBlockBytes: 1 << 20,
		MaxHeaderFieldBytes: 256 << 10,
		MaxHeadersPerEntity: 10_000,
		MaxBoundaryLength:   255,
		MaxDefects:          10_000,
		MaxTotalBytes:       1<<31 - 1,
		MaxReportBytes:      16 << 20,
		MaxReportFields:     100_000,
	}
}

// Option configures [Parse], [ParseReaderAt] and [NewReader].
type Option func(*config)

type config struct {
	limits      Limits
	noEmbedded  bool
	provenance  item.Provenance
	dates       map[item.DateSource]item.Date
	defects     []item.Defect
	singleBlock bool
	unpacker    Unpacker
}

// WithLimits sets resource limits.
func WithLimits(l Limits) Option {
	return func(c *config) { c.limits = l }
}

// WithoutEmbeddedMessages reads a message/* part as a leaf instead of parsing
// the message inside it.
func WithoutEmbeddedMessages() Option {
	return func(c *config) { c.noEmbedded = true }
}

// WithProvenance records where the message came from, for a caller that reads
// it out of a container. The default is format "eml", offset 0, the input's
// length and index -1. It has no effect on a [Reader].
func WithProvenance(p item.Provenance) Option {
	return func(c *config) { c.provenance = p }
}

// WithDate records a date the container holds for the message, such as when it
// was delivered, so that [Message.Date] returns it. It has no effect on a
// [Reader], and none for [item.DateHeader], which comes from the message.
func WithDate(source item.DateSource, d item.Date) Option {
	return func(c *config) {
		if c.dates == nil {
			c.dates = make(map[item.DateSource]item.Date)
		}
		c.dates[source] = d
	}
}

// WithDefects records defects that a container found in the message's bytes,
// such as a text cut short, so that [Message.Defects] lists them first. Without
// them a damaged message would look complete. It has no effect on a [Reader].
func WithDefects(defects ...item.Defect) Option {
	return func(c *config) { c.defects = append(c.defects, defects...) }
}
