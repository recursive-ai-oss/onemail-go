package convert

import (
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/tnef"
)

// Limits bound what a conversion will do. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted. What is
// over a limit is left out and reported with [CodeLimitExceeded].
type Limits struct {
	// MaxRecipients is the number of recipients of one message. Default 65,536.
	MaxRecipients int
	// MaxAttachments is the number of attachments of one message. Default
	// 65,536.
	MaxAttachments int
	// MaxTimeZoneRules, MaxInstanceDates and MaxExceptions bound the Outlook
	// time zone and recurrence structures, as [mapi.BlobLimits] does. Defaults
	// 1,024, 100,000 and 4,096.
	MaxTimeZoneRules int
	MaxInstanceDates int
	MaxExceptions    int
	// MaxRepeatedBytes bounds the text and attendees of a series that are
	// written again in its changed instances, and the values of an attached
	// message that [ToMIME] writes again because one message object is
	// attached more than once. Default 16 MiB.
	MaxRepeatedBytes int
	// MaxEmbeddedDepth is how deeply attached messages are converted, the
	// outermost being depth 0. Default 16.
	MaxEmbeddedDepth int
	// MaxPartDepth is how deeply nested multiparts are read. Default 64.
	MaxPartDepth int
	// MaxMessages is the number of messages one conversion reads, the
	// outermost included. Default 10,000.
	MaxMessages int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxRecipients:    65_536,
		MaxAttachments:   65_536,
		MaxTimeZoneRules: 1_024,
		MaxInstanceDates: 100_000,
		MaxExceptions:    4_096,
		MaxRepeatedBytes: 16 << 20,
		MaxEmbeddedDepth: 16,
		MaxPartDepth:     64,
		MaxMessages:      10_000,
	}
}

// Option configures a conversion. Each says which it affects; the others ignore
// it.
type Option func(*config)

type config struct {
	// wholeAttachments leaves out attachments that cannot be read whole.
	wholeAttachments bool
	limits           Limits
	productID        string
	noExtensions     bool

	keepTNEF    bool
	tnefOptions []tnef.Option
	partHandler func(*eml.Entity, *mapi.Message) (bool, error)

	tnefMessage, noTransport, bcc bool
	// template makes a message file an Outlook template.
	template   bool
	boundaries func() string

	vcardVersion           contact.Version
	noPhoto, groupsAsLists bool

	store storeConfig
}

// WithVCardVersion sets the version of the card [ToVCard] writes:
// [contact.Version30], the default and that of MS-OXVCARD, or
// [contact.Version40].
func WithVCardVersion(v contact.Version) Option { return func(c *config) { c.vcardVersion = v } }

// WithoutPhoto makes [ToVCard] leave the contact photo out, which the report
// then lists.
func WithoutPhoto() Option { return func(c *config) { c.noPhoto = true } }

// WithGroupsAsLists makes [FromVCard] turn a card of KIND:group into a
// distribution list of its mail members instead of a contact.
func WithGroupsAsLists() Option { return func(c *config) { c.groupsAsLists = true } }

// WithLimits sets the limits of a conversion.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithProductID sets the PRODID of iCalendar written by [ToICalendar]. The
// default is [calendar.ProductID].
func WithProductID(id string) Option { return func(c *config) { c.productID = id } }

// WithoutMicrosoftExtensions makes [ToICalendar] leave out the
// X-MICROSOFT-CDO properties that carry what RFC 5545 cannot say.
func WithoutMicrosoftExtensions() Option { return func(c *config) { c.noExtensions = true } }

// WithTNEFKept makes [FromMIME] leave a TNEF part as an ordinary attachment
// instead of unpacking it.
func WithTNEFKept() Option { return func(c *config) { c.keepTNEF = true } }

// WithoutIncompleteAttachments leaves out an attachment whose data is known to
// be only partly there, as damage leaves some (see [item.Incomplete]) or a
// content that turns out to be unreadable, in [ToMIME] and the conversion of a
// store. By default what is left of it is carried. Either way
// it is reported with [CodeAttachmentIncomplete] or
// [CodeAttachmentWithoutData].
func WithoutIncompleteAttachments() Option {
	return func(c *config) { c.wholeAttachments = true }
}

// WithTNEFOptions gives the TNEF reader of [FromMIME] and the TNEF writer of
// [ToMIME] their options, such as limits.
func WithTNEFOptions(opts ...tnef.Option) Option {
	return func(c *config) { c.tnefOptions = opts }
}

// WithPartHandler lets the caller take over parts of a message in [FromMIME].
// handle is offered every leaf part, in order, before it is classified. To deal
// with a part it adds what it wants to the item, which already holds what the
// header says, and returns true. An error stops the conversion.
func WithPartHandler(handle func(part *eml.Entity, m *mapi.Message) (bool, error)) Option {
	return func(c *config) { c.partHandler = handle }
}

// WithTNEFMessage makes [ToMIME] write the form Outlook sends to other Outlook
// users (MS-OXCMAIL section 2.1.3.7): the plain text body and a winmail.dat
// part holding the whole item.
func WithTNEFMessage() Option { return func(c *config) { c.tnefMessage = true } }

// WithoutTransportHeaders makes [ToMIME] build the header block from the
// properties alone, ignoring PidTagTransportMessageHeaders.
func WithoutTransportHeaders() Option { return func(c *config) { c.noTransport = true } }

// WithBcc makes [ToMIME] write a Bcc field naming the blind recipients.
func WithBcc() Option { return func(c *config) { c.bcc = true } }

// WithBoundaries makes [ToMIME] take its multipart boundaries from next, one
// call each, outermost first.
func WithBoundaries(next func() string) Option { return func(c *config) { c.boundaries = next } }

func newConfig(opts []Option) *config {
	c := &config{}
	for _, o := range opts {
		o(c)
	}
	d := DefaultLimits()
	for _, f := range []struct {
		v        *int
		fallback int
	}{
		{&c.limits.MaxRecipients, d.MaxRecipients},
		{&c.limits.MaxAttachments, d.MaxAttachments},
		{&c.limits.MaxTimeZoneRules, d.MaxTimeZoneRules},
		{&c.limits.MaxInstanceDates, d.MaxInstanceDates},
		{&c.limits.MaxExceptions, d.MaxExceptions},
		{&c.limits.MaxRepeatedBytes, d.MaxRepeatedBytes},
		{&c.limits.MaxEmbeddedDepth, d.MaxEmbeddedDepth},
		{&c.limits.MaxPartDepth, d.MaxPartDepth},
		{&c.limits.MaxMessages, d.MaxMessages},
	} {
		switch {
		case *f.v == 0:
			*f.v = f.fallback
		case *f.v < 0:
			*f.v = int(^uint(0) >> 1)
		}
	}
	if c.vcardVersion != contact.Version40 {
		c.vcardVersion = contact.Version30
	}
	if c.productID == "" {
		c.productID = calendar.ProductID
	}
	return c
}

func (c *config) blob(o *mapi.Object) []mapi.BlobOption {
	return []mapi.BlobOption{
		mapi.WithBlobLimits(mapi.BlobLimits{
			TimeZoneRules: c.limits.MaxTimeZoneRules,
			InstanceDates: c.limits.MaxInstanceDates,
			Exceptions:    c.limits.MaxExceptions,
		}),
		mapi.WithBlobEncoding(o.Encoding()),
	}
}
