package tnef

import "math"

// Limits bound what reading and writing may use. A zero field keeps the
// default; a negative one removes the limit. Each value is the largest
// accepted. Reaching a limit while reading is not an error: what is over it is
// left unread and a defect records that.
type Limits struct {
	// MaxAttributeBytes is the data of one attribute. Reading a stream stops
	// at a longer one. Default 1 GiB.
	MaxAttributeBytes int64
	// MaxAttributes is the number of attributes of a stream. Default
	// 1,000,000.
	MaxAttributes int
	// MaxAttachments is the number of attachments of a message. Default 65,536.
	MaxAttachments int
	// MaxRecipients is the number of recipients of a message. Default 65,536.
	MaxRecipients int
	// MaxProperties is the number of properties of one property list. Default
	// 1,000,000.
	MaxProperties int
	// MaxValues is the number of values of a multi-valued property. Default
	// 1,000,000.
	MaxValues int
	// MaxMessages is the number of messages one stream is written with, the
	// outermost included. Default 10,000.
	MaxMessages int
	// MaxDepth is the number of messages embedded one in another, for reading
	// and writing. Default 16. Every level checksums what it holds again, so
	// removing this limit makes hostile input cost quadratic time.
	MaxDepth int
	// MaxRTFBytes is the decompressed size compressed RTF may announce before
	// it is reported. Only its header is read. Default 256 MiB.
	MaxRTFBytes int64
	// MaxEagerBytes is the longest property value of an [io.ReaderAt] that is
	// held in memory; longer ones are read from the source when asked for.
	// Input given as a byte slice is never copied. Default 64 KiB.
	MaxEagerBytes int64
	// MaxDefects is the number of defects kept. Default 10,000.
	MaxDefects int
	// MaxRepeatedBytes is the number of bytes of values that writing may
	// write again because one message object is attached more than once.
	// Default 16 MiB.
	MaxRepeatedBytes int64
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxAttributeBytes: 1 << 30,
		MaxAttributes:     1_000_000,
		MaxAttachments:    65_536,
		MaxRecipients:     65_536,
		MaxProperties:     1_000_000,
		MaxValues:         1_000_000,
		MaxMessages:       10_000,
		MaxDepth:          16,
		MaxRTFBytes:       256 << 20,
		MaxEagerBytes:     64 << 10,
		MaxDefects:        10_000,
		MaxRepeatedBytes:  16 << 20,
	}
}

// Option configures reading or writing. Each says which it affects.
type Option func(*config)

type config struct {
	limits       Limits
	codePage     int
	noChecksums  bool
	key          uint16
	noRecipients bool
}

// WithLimits sets resource limits.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithCodePage states the Windows code page of the 8-bit strings of a stream
// being read, ahead of attOemCodepage. Use it for the charset of the MIME part
// that carries the stream, unless that is US-ASCII (MS-OXTNEF section
// 2.3.3.2). It does not reach embedded messages, which state their own.
func WithCodePage(n int) Option { return func(c *config) { c.codePage = n } }

// WithoutChecksums reads without verifying checksums: every attribute counts
// as valid and its data is not read until wanted.
func WithoutChecksums() Option { return func(c *config) { c.noChecksums = true } }

// WithLegacyKey sets the legacy key written after the signature. Readers give
// it no meaning. Default 1.
func WithLegacyKey(key uint16) Option { return func(c *config) { c.key = key } }

// WithoutRecipients writes no recipient table for the outer message, for a
// stream carried in mail whose header names them (MS-OXTNEF section
// 2.1.3.5.2.2). Embedded messages keep theirs.
func WithoutRecipients() Option { return func(c *config) { c.noRecipients = true } }

func newConfig(opts []Option) config {
	c := config{key: 1}
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultLimits(), &c.limits
	l.MaxAttributeBytes = bound(l.MaxAttributeBytes, d.MaxAttributeBytes, math.MaxInt64)
	l.MaxAttributes = bound(l.MaxAttributes, d.MaxAttributes, math.MaxInt)
	l.MaxAttachments = bound(l.MaxAttachments, d.MaxAttachments, math.MaxInt)
	l.MaxRecipients = bound(l.MaxRecipients, d.MaxRecipients, math.MaxInt)
	l.MaxProperties = bound(l.MaxProperties, d.MaxProperties, math.MaxInt)
	l.MaxValues = bound(l.MaxValues, d.MaxValues, math.MaxInt)
	l.MaxMessages = bound(l.MaxMessages, d.MaxMessages, math.MaxInt)
	l.MaxDepth = bound(l.MaxDepth, d.MaxDepth, math.MaxInt)
	l.MaxRTFBytes = bound(l.MaxRTFBytes, d.MaxRTFBytes, math.MaxInt64)
	l.MaxEagerBytes = bound(l.MaxEagerBytes, d.MaxEagerBytes, math.MaxInt64)
	l.MaxDefects = bound(l.MaxDefects, d.MaxDefects, math.MaxInt)
	l.MaxRepeatedBytes = bound(l.MaxRepeatedBytes, d.MaxRepeatedBytes, math.MaxInt64)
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
