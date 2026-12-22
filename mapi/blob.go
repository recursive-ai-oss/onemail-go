package mapi

import (
	"encoding/binary"
	"time"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// The defects of the calendar structures and views (MS-OXOCAL, MS-OXOTASK).
// Offset is the byte position in the structure, or -1 for the item as a whole.
const (
	// DefectTruncated: the structure ends before a field it needs.
	DefectTruncated item.Code = "truncated"
	// DefectUnexpectedVersion: a version field holds a value MS-OXOCAL does not
	// define; the structure is read as the defined one.
	DefectUnexpectedVersion item.Code = "unexpected-version"
	// DefectCountOutOfRange: a count is larger than the bytes left or than the
	// limit; the list is cut.
	DefectCountOutOfRange item.Code = "count-out-of-range"
	// DefectValueOutOfRange: a field holds a value outside its defined set.
	DefectValueOutOfRange item.Code = "value-out-of-range"
	// DefectTrailingBytes: bytes remain after the last field.
	DefectTrailingBytes item.Code = "trailing-bytes"
	// DefectUnsupportedCalendar: the recurrence uses a lunar calendar, which is
	// not expanded.
	DefectUnsupportedCalendar item.Code = "unsupported-calendar"
	// DefectEndMismatch: the stated end does not agree with the pattern.
	DefectEndMismatch item.Code = "end-mismatch"
	// DefectExceptionWithoutAttachment: a modified instance has no embedded
	// message.
	DefectExceptionWithoutAttachment item.Code = "exception-without-attachment"
	// DefectAttachmentWithoutException: an exception message matches no
	// modified instance.
	DefectAttachmentWithoutException item.Code = "attachment-without-exception"
	// DefectAmbiguousFirstInstance: the series starts on a day the pattern does
	// not allow; the first allowed day is the first instance.
	DefectAmbiguousFirstInstance item.Code = "ambiguous-first-instance"
	// DefectAmbiguousShortMonth: day 29 or 30 of a month falls on the last day
	// of shorter months in Outlook and is skipped by an iCalendar rule.
	DefectAmbiguousShortMonth item.Code = "ambiguous-short-month"
	// DefectMissingTime: the item has no usable start or end.
	DefectMissingTime item.Code = "missing-time"
)

// BlobLimits bounds what the readers of binary structures accept. A zero field
// keeps the default and a negative one removes the limit; no list is ever
// longer than its bytes allow.
type BlobLimits struct {
	// TimeZoneRules is the number of rules of one time zone definition.
	// Default 1024, the most MS-OXOCAL section 2.2.1.41 allows.
	TimeZoneRules int
	// InstanceDates is the number of deleted, and of modified, instance dates
	// of one recurrence. Default 100,000.
	InstanceDates int
	// Exceptions is the number of exceptions of one recurrence. Default 4096.
	Exceptions int
}

// BlobOption configures the readers and writers of binary structures.
type BlobOption func(*blobConfig)

type blobConfig struct {
	limits BlobLimits
	enc    charset.Encoding
}

// WithBlobLimits sets resource limits.
func WithBlobLimits(l BlobLimits) BlobOption {
	return func(c *blobConfig) { c.limits = l }
}

// WithBlobEncoding sets the code page of the 8-bit strings inside a structure.
// The default is Windows-1252.
func WithBlobEncoding(e charset.Encoding) BlobOption {
	return func(c *blobConfig) { c.enc = e }
}

func newBlobConfig(opts []BlobOption) blobConfig {
	c := blobConfig{}
	c.enc, _ = charset.CodePage(defaultCodePage)
	for _, o := range opts {
		o(&c)
	}
	c.limits.TimeZoneRules = limit(c.limits.TimeZoneRules, 1024)
	c.limits.InstanceDates = limit(c.limits.InstanceDates, 100_000)
	c.limits.Exceptions = limit(c.limits.Exceptions, 4096)
	return c
}

func limit(v, fallback int) int {
	switch {
	case v == 0:
		return fallback
	case v < 0:
		return int(^uint(0) >> 1)
	}
	return v
}

// blobReader reads little-endian fields. After the first field that does not
// fit, every read gives zero and failed is set.
type blobReader struct {
	data    []byte
	at      int
	failed  bool
	defects []item.Defect
}

func (r *blobReader) report(code item.Code, offset int) {
	r.defects = append(r.defects, item.Defect{Family: Family, Code: code, Offset: int64(offset)})
}

func (r *blobReader) left() int { return len(r.data) - r.at }

func (r *blobReader) take(n int) []byte {
	if r.failed || n < 0 || n > r.left() {
		if !r.failed {
			r.report(DefectTruncated, r.at)
			r.failed = true
		}
		return nil
	}
	b := r.data[r.at : r.at+n]
	r.at += n
	return b
}

func (r *blobReader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *blobReader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

// count checks a count of elements of at least size bytes against the limit,
// and returns how many there can be and whether that is fewer than stated. A
// count over the limit is reported as such; one that only exceeds the bytes
// left is a structure that was cut short.
func (r *blobReader) count(n uint64, size, max, offset int) (int, bool) {
	if n > uint64(max) {
		r.report(DefectCountOutOfRange, offset)
		return min(max, r.left()/size), true
	}
	if fits := uint64(r.left() / size); n > fits {
		r.report(DefectTruncated, offset)
		return int(fits), true
	}
	return int(n), false
}

// block reads a length-prefixed reserved block.
func (r *blobReader) block() []byte {
	at := r.at
	n := r.u32()
	if !r.failed && uint64(n) > uint64(r.left()) {
		r.report(DefectCountOutOfRange, at)
		r.failed = true
		return nil
	}
	return r.take(int(n))
}

// trailing reports bytes left after a structure was read whole.
func (r *blobReader) trailing() {
	if !r.failed && r.left() > 0 {
		r.report(DefectTrailingBytes, r.at)
	}
}

func appendBlock(b, block []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(b, uint32(len(block))), block...)
}

// Minutes is a time as the calendar structures store it: minutes since 1
// January 1601, in the time zone the structure's context gives.
type Minutes uint32

// NeverEnds is the end date of a series without an end (MS-OXOCAL section
// 2.2.1.44.1).
const NeverEnds Minutes = 0x5AE980DF

// MinutesOf returns the wall clock time of t, whatever its zone, in minutes. It
// is 0 before 1601 and drops seconds.
func MinutesOf(t time.Time) Minutes {
	wall := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
	m := (wall.Unix() + epoch) / 60
	if m < 0 || m > int64(^uint32(0)) {
		return 0
	}
	return Minutes(m)
}

// Time returns the wall clock time, in UTC for want of a zone.
func (m Minutes) Time() time.Time { return time.Unix(int64(m)*60-epoch, 0).UTC() }
