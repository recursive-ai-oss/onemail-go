package compose

import (
	"io"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Family is the family of the defects this package reports.
const Family item.Family = "compose"

// What composing had to leave out or repair. A [Result] lists each code once.
const (
	// The original has no Message-ID, so there is no In-Reply-To.
	DefectParentHasNoMessageID item.Code = "parent-has-no-message-id"
	// An identifier that cannot be written, of a message or of an attachment's
	// content, was dropped.
	DefectInvalidMessageIDDropped item.Code = "invalid-message-id-dropped"
	// References was cut to [Limits.MaxReferences].
	DefectReferencesTruncated item.Code = "references-truncated"
	// A recipient has an Exchange address only; see [Result.Unaddressable].
	DefectUnaddressableRecipient item.Code = "unaddressable-recipient"
	// A recipient's address is not one that can be sent to.
	DefectInvalidAddressDropped item.Code = "invalid-address-dropped"
	// The list was cut at [Limits.MaxRecipients].
	DefectTooManyRecipients item.Code = "too-many-recipients"
	// A reply found nobody to address.
	DefectNoReplyTarget item.Code = "no-reply-target"
	// The original's conversation index could not be read; a thread was started.
	DefectConversationIndexInvalid item.Code = "conversation-index-invalid"
	// The conversation index has no room for another level.
	DefectConversationIndexFull item.Code = "conversation-index-full"
	// The clock is before the conversation index's start time.
	DefectConversationIndexTimeClamped item.Code = "conversation-index-time-clamped"
	// The quote was cut at [Limits.MaxQuoteCharacters].
	DefectQuoteTruncated item.Code = "quote-truncated"
	// The wanted body form, or any quotable one, is not there.
	DefectBodyNotAvailable item.Code = "body-not-available"
	// An attachment or attached message was left out: it is missing, cut
	// short, unreadable, or over what may be carried.
	DefectAttachmentSkipped item.Code = "attachment-skipped"
	// The original, or a message attached to it, was read short of a limit:
	// recipients, text or attachments of it may be missing from the result.
	// Also: not every recipient that a reply to all goes to, or that a
	// forward lists or carries, could be read, through damage or a limit.
	DefectOriginalIncomplete item.Code = "original-incomplete"
	// A message was rebuilt from the shared view and may have lost detail.
	DefectParentSynthesized item.Code = "parent-synthesized"
)

// Limits bounds what is taken from the original. A zero field keeps the
// default and a negative one removes the limit.
type Limits struct {
	// MaxReferences bounds the References field: the first identifier and the
	// latest ones are kept. Default 20; a smaller value than 2 means 2.
	MaxReferences int
	// MaxRecipients bounds To and Cc together. Default 500.
	MaxRecipients int
	// MaxQuoteCharacters bounds each quoted body, in characters. Default 1,048,576.
	MaxQuoteCharacters int
	// MaxCarriedBytes bounds the attachments and attached messages taken from
	// the original, together. Default 64 MiB.
	MaxCarriedBytes int64
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxReferences: 20, MaxRecipients: 500, MaxQuoteCharacters: 1 << 20, MaxCarriedBytes: 64 << 20}
}

const unlimited = int(^uint(0) >> 1)

func (l Limits) resolved() Limits {
	d := DefaultLimits()
	for _, f := range []struct {
		v   *int
		def int
	}{{&l.MaxReferences, d.MaxReferences}, {&l.MaxRecipients, d.MaxRecipients}, {&l.MaxQuoteCharacters, d.MaxQuoteCharacters}} {
		switch {
		case *f.v == 0:
			*f.v = f.def
		case *f.v < 0:
			*f.v = unlimited
		}
	}
	l.MaxReferences = max(l.MaxReferences, 2)
	switch {
	case l.MaxCarriedBytes == 0:
		l.MaxCarriedBytes = d.MaxCarriedBytes
	case l.MaxCarriedBytes < 0:
		l.MaxCarriedBytes = 1<<63 - 1
	}
	return l
}

// BodyFormat says which forms of the original's body are quoted.
type BodyFormat uint8

const (
	// BothForms quotes plain text and HTML, whichever the original has.
	BothForms BodyFormat = iota
	// TextOnly quotes the plain text body only.
	TextOnly
	// HTMLOnly quotes the HTML body only.
	HTMLOnly
)

// IndexMode says when a conversation index and topic are written.
type IndexMode uint8

const (
	// IndexAuto writes them for an Outlook item or a message that has an index.
	IndexAuto IndexMode = iota
	// IndexAlways writes them for every original.
	IndexAlways
	// IndexNever writes none.
	IndexNever
)

type config struct {
	own                         []string
	from                        *item.Address
	date                        time.Time
	random                      io.Reader
	messageID, messageIDDomain  string
	text, html                  string
	attribution, banner         *string
	replyPrefix, forwardPrefix  string
	noQuote, attach, asAttached bool
	utf8                        bool
	format                      BodyFormat
	index                       IndexMode
	limits                      Limits
	export                      Exporter
}

// Option changes how a reply or forward is made.
type Option func(*config)

// WithOwnAddresses names the user's addresses, which reply-all leaves out.
// Addresses are compared without regard to case.
func WithOwnAddresses(addresses ...string) Option {
	return func(c *config) { c.own = append(c.own, addresses...) }
}

// WithFrom sets the author. Without it the message has no From field.
func WithFrom(from item.Address) Option { return func(c *config) { c.from = &from } }

// WithDate sets the time of the message and of its conversation index level,
// in place of the current time.
func WithDate(t time.Time) Option { return func(c *config) { c.date = t } }

// WithRandom sets the source of the conversation index's random bytes, of a
// generated Message-ID and of the multipart boundaries. The default is
// crypto/rand. A reproducible source gives a reproducible message, and with it
// the boundaries stop being secret from whoever knows the source.
func WithRandom(r io.Reader) Option { return func(c *config) { c.random = r } }

// WithMessageID sets the new message's identifier, without angle brackets.
// Without this and [WithMessageIDDomain] none is written, and the sending
// server adds one.
func WithMessageID(id string) Option { return func(c *config) { c.messageID = id } }

// WithMessageIDDomain generates an identifier in this domain.
func WithMessageIDDomain(domain string) Option { return func(c *config) { c.messageIDDomain = domain } }

// WithText sets the author's plain text, written above the quote.
func WithText(text string) Option { return func(c *config) { c.text = text } }

// WithHTML sets the author's HTML, written above the quote as given. Without
// [WithText] it is also the source of the plain part.
func WithHTML(html string) Option { return func(c *config) { c.html = html } }

// WithAttribution replaces the line above a reply's quote, "On <date>, <name>
// <address> wrote:". An empty string writes none.
func WithAttribution(line string) Option { return func(c *config) { c.attribution = &line } }

// WithForwardBanner replaces the words "Forwarded message" in the first line of
// an inline forward's header block, "---------- Forwarded message ----------".
func WithForwardBanner(line string) Option { return func(c *config) { c.banner = &line } }

// WithReplyPrefix replaces "Re: ".
func WithReplyPrefix(prefix string) Option { return func(c *config) { c.replyPrefix = prefix } }

// WithForwardPrefix replaces "Fwd: ".
func WithForwardPrefix(prefix string) Option { return func(c *config) { c.forwardPrefix = prefix } }

// WithoutQuote leaves the original's body out of a reply or forward.
func WithoutQuote() Option { return func(c *config) { c.noQuote = true } }

// WithBodyFormat chooses the body forms quoted. The default is [BothForms].
func WithBodyFormat(f BodyFormat) Option { return func(c *config) { c.format = f } }

// WithAttachments carries the original's attachments in a reply too. An inline
// forward always carries them, and images the quoted HTML shows are always
// carried.
func WithAttachments() Option { return func(c *config) { c.attach = true } }

// AsAttachment makes [Forward] attach the whole original as message/rfc822
// instead of quoting it. A MIME original is attached byte for byte.
func AsAttachment() Option { return func(c *config) { c.asAttached = true } }

// WithConversationIndex says when Thread-Topic and Thread-Index are written.
// The default is [IndexAuto].
func WithConversationIndex(m IndexMode) Option { return func(c *config) { c.index = m } }

// WithUTF8Headers writes names, the subject and file names as raw UTF-8
// (RFC 6532), for a transport with SMTPUTF8, instead of encoding them.
func WithUTF8Headers() Option { return func(c *config) { c.utf8 = true } }

// WithLimits sets the limits.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// Exporter gives the MIME form of an item that is not a MIME message, and what
// that form does not carry.
type Exporter func(item.Item) (*eml.Message, item.LossReport, error)

// WithExporter supplies the MIME form of an original, or of a message attached
// to it, that is not a MIME message, where one is attached to the new message.
// Its losses are listed in [Result.Report]. Without it, or when it returns no
// message and no error, an Outlook item is converted by [convert.ToMIME] and
// any other is rebuilt from the shared view and reported with
// [DefectParentSynthesized]. An error stops composing.
func WithExporter(export Exporter) Option {
	return func(c *config) { c.export = export }
}
