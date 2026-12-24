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
	// most read by default. It is never more than 500. A message also holds at
	// most 10,000 at all depths together and none that is attached to itself;
	// either is refused as too deep.
	MaxDepth int
	// MaxValues is the number of values of one property. Each takes about 200
	// bytes of the file however short it is. Default 16,384.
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
		MaxValues:      1 << 14,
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
// reported as [CodePropertyAdjusted] or [CodeStringConverted].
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

// The codes of what writing reports. Those from [CodeTooManyProperties] to
// [CodeUnsupportedCodePage] refuse the file; the others say what was changed
// or left out.
const (
	CodeTooManyProperties   item.Code = "too-many-properties"
	CodeTooManyRecipients   item.Code = "too-many-recipients"
	CodeTooManyAttachments  item.Code = "too-many-attachments"
	CodeTooManyNamed        item.Code = "too-many-named-properties"
	CodeTooManyValues       item.Code = "too-many-values"
	CodeTooManyEntries      item.Code = "too-many-entries"
	CodeValueTooLarge       item.Code = "value-too-large"
	CodeTotalTooLarge       item.Code = "total-too-large"
	CodeEmbeddingTooDeep    item.Code = "embedding-too-deep"
	CodeUnsupportedCodePage item.Code = "unsupported-code-page"

	// CodeDuplicateProperty: a property is there twice; the later is written.
	// CodeAttachmentIncomplete: part of an attachment's data was lost to
	// damage (see [item.Incomplete]) and what is left of it is written, or the
	// attachment is marked [mapi.Attachment.Missing].
	CodeAttachmentIncomplete item.Code = "attachment-incomplete"
	CodeDuplicateProperty    item.Code = "duplicate-property"
	// CodeEmptyStringDropped: an empty string is left out.
	CodeEmptyStringDropped item.Code = "empty-string-dropped"
	// CodeStringConverted: a string is written in the other string type.
	CodeStringConverted item.Code = "string-converted"
	// CodeStringNotRepresentable: a character the code page lacks became "?".
	CodeStringNotRepresentable item.Code = "string-not-representable"
	// CodePropertyAdjusted: a property was added or changed for Outlook.
	CodePropertyAdjusted item.Code = "property-adjusted"
	// CodeNamedUnmapped: a property in the named range without a name is left
	// out.
	CodeNamedUnmapped item.Code = "named-property-unmapped"
	// CodeFixedValueResized: a value of fixed width had another length.
	CodeFixedValueResized item.Code = "fixed-value-resized"
	// CodeOddStringLength: a UTF-16 string of an odd number of bytes.
	CodeOddStringLength item.Code = "odd-string-length"
	// CodeAttachmentDataDropped: an attachment holds a message or a storage,
	// so its binary data is left out.
	CodeAttachmentDataDropped item.Code = "attachment-data-dropped"
	// CodeStorageEntryDropped: an entry of an attached storage has a name a
	// compound file cannot hold, or one already taken.
	CodeStorageEntryDropped item.Code = "storage-entry-dropped"
)

// loss is a finding of the writer in the form of the report: location is the
// object concerned, such as "recipient 0" or "attachment 1/recipient 0", or ""
// for the message itself. The writer's rewrites that lose no content are
// [item.LossInternal].
func loss(code item.Code, location, property string) item.Loss {
	kind := item.LossDropped
	switch code {
	// Nothing of content: an empty string says no more than a missing one.
	case CodePropertyAdjusted, CodeStringConverted, CodeEmptyStringDropped:
		kind = item.LossInternal
	case CodeDuplicateProperty, CodeStringNotRepresentable, CodeUnsupportedCodePage,
		CodeFixedValueResized, CodeOddStringLength, CodeAttachmentIncomplete:
		kind = item.LossApproximated
	}
	reason := string(code)
	if location != "" {
		reason += " at " + location
	}
	if property != "" {
		reason += " (" + property + ")"
	}
	return item.Loss{Family: item.FamilyMAPI, Name: property, Kind: kind, Code: code, Reason: reason, Path: location}
}

// WriteError reports a model that cannot be written. Nothing was written.
type WriteError struct {
	// Losses are all the findings, those that refuse the file among them.
	Losses item.LossReport

	cause item.Loss
}

// Error names the first finding that refuses the file.
func (e *WriteError) Error() string { return "msg: cannot write: " + e.cause.Reason }

// Unwrap returns [item.ErrLimit] when a limit refused the file.
func (e *WriteError) Unwrap() error {
	if e.cause.Code == CodeUnsupportedCodePage {
		return nil
	}
	return item.ErrLimit
}

func refuses(code item.Code) bool {
	switch code {
	case CodeTooManyProperties, CodeTooManyRecipients, CodeTooManyAttachments, CodeTooManyNamed,
		CodeTooManyValues, CodeTooManyEntries, CodeValueTooLarge, CodeTotalTooLarge,
		CodeEmbeddingTooDeep, CodeUnsupportedCodePage:
		return true
	}
	return false
}
