package msg

import (
	"math"

	"recursiveai.org/go/onemail/item"
)

// Strings says how a written file holds its strings.
type Strings uint8

// The modes.
const (
	// StringsUnicode writes every string as UTF-16 (PtypString).
	StringsUnicode Strings = iota
	// StringsANSI writes every string in a Windows code page (PtypString8) and
	// sets PidTagMessageCodepage. A character the page lacks is written as "?".
	StringsANSI
	// StringsAsGiven writes each string in the type and bytes it has.
	StringsAsGiven
)

// WriteLimits bound what may be written. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted. A model
// over a limit is refused before anything is written.
type WriteLimits struct {
	// MaxProperties is the number of properties of one object. Default 65,536.
	MaxProperties int
	// MaxRecipients and MaxAttachments are per message. Default 2,048, the
	// number MS-OXMSG allows.
	MaxRecipients  int
	MaxAttachments int
	// MaxDepth is the number of levels of embedded messages. Default 32, the
	// most read by default. It is never more than 500.
	MaxDepth int
	// MaxValues is the number of values of one property. Default 1,048,576.
	MaxValues int
	// MaxValueBytes is the length of one value. Default 1 GiB.
	MaxValueBytes int64
	// MaxTotalBytes is the length of all values together. Default 1 GiB.
	MaxTotalBytes int64
	// MaxNamed is the number of distinct named properties. Default, and at
	// most, 32,767.
	MaxNamed int
}

// DefaultWriteLimits returns the limits used when none are given. A file
// written within them is read whole with [DefaultLimits].
func DefaultWriteLimits() WriteLimits {
	return WriteLimits{
		MaxProperties:  1 << 16,
		MaxRecipients:  2048,
		MaxAttachments: 2048,
		MaxDepth:       32,
		MaxValues:      1 << 20,
		MaxValueBytes:  1 << 30,
		MaxTotalBytes:  1 << 30,
		MaxNamed:       maxNamed,
	}
}

// WriteOption configures how a file is written.
type WriteOption func(*writeConfig)

type writeConfig struct {
	limits             WriteLimits
	strings            Strings
	codePage           int
	template           bool
	keepEmpty, asSaved bool
}

// WithWriteLimits sets the limits of writing.
func WithWriteLimits(l WriteLimits) WriteOption { return func(c *writeConfig) { c.limits = l } }

// WithStrings sets how strings are written. The default is [StringsUnicode].
func WithStrings(s Strings) WriteOption { return func(c *writeConfig) { c.strings = s } }

// WithCodePage sets the Windows code page of [StringsANSI]. The default is
// 1252.
func WithCodePage(n int) WriteOption { return func(c *writeConfig) { c.codePage = n } }

// AsTemplate writes an Outlook template (.oft): the template class, and the
// unsent flag, so that Outlook opens it as a new item.
func AsTemplate() WriteOption { return func(c *writeConfig) { c.template = true } }

// WithEmptyStrings writes empty strings. By default they are left out, as a
// string property holds at least one character (MS-OXMSG section 2.4.2.2).
func WithEmptyStrings() WriteOption { return func(c *writeConfig) { c.keepEmpty = true } }

// WithoutRequiredProperties writes the model as it is. By default what Outlook
// needs to open and save the file is added where it is missing: the message
// class, the store support mask, recipient types and row IDs, attachment
// numbers and methods; a subject marker is split into its properties; and
// 8-bit strings beside Unicode ones are written as Unicode. Each change is
// reported as [FindingPropertyAdjusted] or [FindingStringConverted].
func WithoutRequiredProperties() WriteOption { return func(c *writeConfig) { c.asSaved = true } }

func newWriteConfig(opts []WriteOption) writeConfig {
	c := writeConfig{codePage: 1252}
	for _, o := range opts {
		o(&c)
	}
	d, l := DefaultWriteLimits(), &c.limits
	l.MaxProperties = bound(l.MaxProperties, d.MaxProperties, math.MaxInt32)
	l.MaxRecipients = bound(l.MaxRecipients, d.MaxRecipients, math.MaxInt32)
	l.MaxAttachments = bound(l.MaxAttachments, d.MaxAttachments, math.MaxInt32)
	l.MaxDepth = min(bound(l.MaxDepth, d.MaxDepth, maxWriteDepth), maxWriteDepth)
	l.MaxValues = bound(l.MaxValues, d.MaxValues, math.MaxInt32)
	l.MaxValueBytes = min(bound(l.MaxValueBytes, d.MaxValueBytes, math.MaxInt64), math.MaxUint32-2)
	l.MaxTotalBytes = bound(l.MaxTotalBytes, d.MaxTotalBytes, math.MaxInt64)
	l.MaxNamed = min(bound(l.MaxNamed, d.MaxNamed, maxNamed), maxNamed)
	return c
}

// A level is two storages, and the reader takes maxNameDepth of them.
const maxWriteDepth = 500

// The findings of writing. Those from [FindingTooManyProperties] to
// [FindingUnsupportedCodePage] refuse the file; the others say what was changed
// or left out.
const (
	FindingTooManyProperties   item.Code = "too-many-properties"
	FindingTooManyRecipients   item.Code = "too-many-recipients"
	FindingTooManyAttachments  item.Code = "too-many-attachments"
	FindingTooManyNamed        item.Code = "too-many-named-properties"
	FindingTooManyValues       item.Code = "too-many-values"
	FindingTooManyEntries      item.Code = "too-many-entries"
	FindingValueTooLarge       item.Code = "value-too-large"
	FindingTotalTooLarge       item.Code = "total-too-large"
	FindingEmbeddingTooDeep    item.Code = "embedding-too-deep"
	FindingUnsupportedCodePage item.Code = "unsupported-code-page"

	// FindingDuplicateProperty: a property is there twice; the later is written.
	FindingDuplicateProperty item.Code = "duplicate-property"
	// FindingEmptyStringDropped: an empty string is left out.
	FindingEmptyStringDropped item.Code = "empty-string-dropped"
	// FindingStringConverted: a string is written in the other string type.
	FindingStringConverted item.Code = "string-converted"
	// FindingStringNotRepresentable: a character the code page lacks became "?".
	FindingStringNotRepresentable item.Code = "string-not-representable"
	// FindingPropertyAdjusted: a property was added or changed for Outlook.
	FindingPropertyAdjusted item.Code = "property-adjusted"
	// FindingNamedUnmapped: a property in the named range without a name is left
	// out.
	FindingNamedUnmapped item.Code = "named-property-unmapped"
	// FindingFixedValueResized: a value of fixed width had another length.
	FindingFixedValueResized item.Code = "fixed-value-resized"
	// FindingOddStringLength: a UTF-16 string of an odd number of bytes.
	FindingOddStringLength item.Code = "odd-string-length"
	// FindingAttachmentDataDropped: an attachment holds a message or a storage,
	// so its binary data is left out.
	FindingAttachmentDataDropped item.Code = "attachment-data-dropped"
	// FindingStorageEntryDropped: an entry of an attached storage has a name a
	// compound file cannot hold, or one already taken.
	FindingStorageEntryDropped item.Code = "storage-entry-dropped"
)

// Finding is something writing changed, left out or refused.
type Finding struct {
	Code item.Code
	// Location is the object concerned, such as "recipient 0" or
	// "attachment 1/recipient 0"; "" is the message itself.
	Location string
	// Property is the property concerned, or "".
	Property string
}

// String returns the code with its location and property.
func (f Finding) String() string {
	s := string(f.Code)
	if f.Location != "" {
		s += " at " + f.Location
	}
	if f.Property != "" {
		s += " (" + f.Property + ")"
	}
	return s
}

// WriteError reports a model that cannot be written. Nothing was written.
type WriteError struct {
	// Findings are all the findings, those that refuse the file among them.
	Findings []Finding

	cause Finding
}

// Error names the first finding that refuses the file.
func (e *WriteError) Error() string { return "msg: cannot write: " + e.cause.String() }

// Unwrap returns [item.ErrLimit] when a limit refused the file.
func (e *WriteError) Unwrap() error {
	if e.cause.Code == FindingUnsupportedCodePage {
		return nil
	}
	return item.ErrLimit
}

func refuses(code item.Code) bool {
	switch code {
	case FindingTooManyProperties, FindingTooManyRecipients, FindingTooManyAttachments, FindingTooManyNamed,
		FindingTooManyValues, FindingTooManyEntries, FindingValueTooLarge, FindingTotalTooLarge,
		FindingEmbeddingTooDeep, FindingUnsupportedCodePage:
		return true
	}
	return false
}
