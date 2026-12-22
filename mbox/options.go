package mbox

import (
	"math"
	"time"
)

// Variant is a way of quoting and delimiting messages.
type Variant uint8

// The variants.
const (
	// VariantUnknown reads any file: an entry ended by a valid Content-Length
	// is taken as stored and any other is unquoted as mboxrd. Writing it
	// writes mboxrd.
	VariantUnknown Variant = iota
	// VariantMboxo quotes "From " as ">From ", which cannot be told from a
	// line that already read so.
	VariantMboxo
	// VariantMboxrd adds one ">" to every line of the form ">*From ", which
	// is reversible.
	VariantMboxrd
	// VariantMboxcl quotes as mboxo and states a Content-Length.
	VariantMboxcl
	// VariantMboxcl2 states a Content-Length and quotes nothing.
	VariantMboxcl2
)

var variantNames = [...]string{"unknown", "mboxo", "mboxrd", "mboxcl", "mboxcl2"}

// String returns the lower-case name, such as "mboxrd".
func (v Variant) String() string {
	if int(v) >= len(variantNames) {
		v = VariantUnknown
	}
	return variantNames[v]
}

// Limits bound what reading a file may use. A zero field keeps the default; a
// negative one removes the limit.
type Limits struct {
	// MaxEnvelopeLineBytes is the length of an envelope line without its line
	// ending. A longer "From " line is message text, or with [WithAnyFromLine]
	// an envelope line with [DefectOverlongEnvelopeLine]. Default 4096.
	MaxEnvelopeLineBytes int
	// MaxHeaderBytes is how much of a message's header is searched for
	// Content-Length and the other fields a [Message] reports. Default 64 KiB.
	MaxHeaderBytes int
	// MaxDefects is the number of defects a [File] keeps. Default 10,000.
	MaxDefects int
	// MaxDetectBytes and MaxDetectMessages bound what [DetectVariant] examines.
	// Defaults 8 MiB and 2,000.
	MaxDetectBytes    int64
	MaxDetectMessages int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxEnvelopeLineBytes: 4096,
		MaxHeaderBytes:       64 << 10,
		MaxDefects:           10_000,
		MaxDetectBytes:       8 << 20,
		MaxDetectMessages:    2000,
	}
}

// Option configures reading, detection or writing; each option says which.
type Option func(*config)

type config struct {
	limits  Limits
	variant Variant

	// reading
	anyFrom    bool
	keepQuoted bool
	buffer     int

	// writing
	crlf   bool
	sender string
	now    func() time.Time
}

// WithVariant says which variant a file is in, or is to be written in. The
// default is [VariantUnknown].
func WithVariant(v Variant) Option { return func(c *config) { c.variant = v } }

// WithLimits sets resource limits for reading and detection.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithAnyFromLine makes every line starting "From " begin a message. By default
// only a line that also has a date and time does; others are text, reported as
// [DefectAmbiguousFromLine]. It affects reading.
func WithAnyFromLine() Option { return func(c *config) { c.anyFrom = true } }

// WithoutUnquoting returns messages as stored, quoting included. It affects
// reading.
func WithoutUnquoting() Option { return func(c *config) { c.keepQuoted = true } }

// WithBufferSize sets how much of a file is read at a time. The default is
// 64 KiB and the least 64 bytes. It affects reading and never the result.
func WithBufferSize(n int) Option { return func(c *config) { c.buffer = n } }

// WithCRLF ends envelope and separator lines with CR LF instead of LF. It
// affects writing; message bytes are written as given.
func WithCRLF() Option { return func(c *config) { c.crlf = true } }

// WithDefaultSender sets the envelope sender of messages written without one.
// The default is "MAILER-DAEMON". It affects writing.
func WithDefaultSender(s string) Option { return func(c *config) { c.sender = s } }

// WithClock sets the clock that dates messages written without a date. The
// default is [time.Now]. It affects writing.
func WithClock(now func() time.Time) Option { return func(c *config) { c.now = now } }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	l.MaxEnvelopeLineBytes = bound(l.MaxEnvelopeLineBytes, d.MaxEnvelopeLineBytes, math.MaxInt32)
	l.MaxHeaderBytes = bound(l.MaxHeaderBytes, d.MaxHeaderBytes, math.MaxInt32)
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt32)
	l.MaxDetectBytes = bound(l.MaxDetectBytes, d.MaxDetectBytes, math.MaxInt64)
	l.MaxDetectMessages = bound(l.MaxDetectMessages, d.MaxDetectMessages, math.MaxInt32)
	switch {
	case c.buffer <= 0:
		c.buffer = 64 << 10
	case c.buffer < 64:
		c.buffer = 64
	}
	if c.sender == "" {
		c.sender = "MAILER-DAEMON"
	}
	if c.now == nil {
		c.now = time.Now
	}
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
