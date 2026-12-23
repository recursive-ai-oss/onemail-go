package display

import (
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Limits bounds the work on one input. A zero field keeps the default and a
// negative one removes the limit.
type Limits struct {
	// MaxInput is the most bytes of HTML or text read; the rest is ignored.
	// Default 8,000,000.
	MaxInput int
	// MaxDepth is the deepest nesting of elements kept below the body; deeper
	// subtrees are removed. Default 256.
	MaxDepth int
	// MaxNodes is the most elements and text runs written; output stops
	// there. Default 500,000.
	MaxNodes int
	// MaxCSS is the most bytes of style sheets and style attributes read
	// together; a sheet or attribute that does not fit is left out. Default
	// 1,000,000.
	MaxCSS int
	// MaxReported is the most entries in each list of a [Result]. Default
	// 1,000.
	MaxReported int
	// MaxOutput is the most bytes of HTML written, and the most bytes of
	// attribute values read. Default 64 MiB.
	MaxOutput int
	// MaxInlineImage is the largest image put into the HTML as a data URL.
	// Default 5,000,000 bytes.
	MaxInlineImage int
	// MaxInlineTotal is the most image bytes put into the HTML in all, each
	// occurrence counted. Images that no longer fit are left out. Default
	// 25,000,000 bytes.
	MaxInlineTotal int
}

// DefaultLimits returns the limits [Sanitize] and [Render] use when none are
// given.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	set := func(v *int, def int) {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = int(^uint(0) >> 2)
		}
	}
	set(&l.MaxInput, 8_000_000)
	set(&l.MaxDepth, 256)
	set(&l.MaxNodes, 500_000)
	set(&l.MaxCSS, 1_000_000)
	set(&l.MaxReported, 1000)
	set(&l.MaxOutput, 64<<20)
	set(&l.MaxInlineImage, 5_000_000)
	set(&l.MaxInlineTotal, 25_000_000)
	return l
}

type options struct {
	limits      Limits
	allowRemote bool
	policy      func(Request) Decision
	resolve     func(Reference) (string, bool)
	webOnly     bool
	schemes     map[string]bool
	sameWindow  bool

	// Message view only.
	noHeader      bool
	noAttachments bool
	preferText    bool
	attachmentURL func(item.Attachment) string
	card          func(item.Item) string
	banner        func(item.Item) string
}

// Option sets how [Sanitize] and [Render] work. Options that concern only the
// message view are ignored by Sanitize.
type Option func(*options)

func newOptions(opts []Option) options {
	var o options
	for _, f := range opts {
		f(&o)
	}
	o.limits = o.limits.withDefaults()
	return o
}

// WithLimits replaces the limits.
func WithLimits(l Limits) Option { return func(o *options) { o.limits = l } }

// AllowRemoteContent keeps images and backgrounds that are loaded from http
// and https URLs. By default they are blocked, so that opening a message tells
// its sender nothing. A [WithPolicy] function overrides this. Fonts are never
// loaded: a @font-face rule would hold for the whole page, so it is removed.
func AllowRemoteContent() Option { return func(o *options) { o.allowRemote = true } }

// WithPolicy has f decide each http and https URL the output could carry,
// links included. It is called once for each occurrence, in document order.
// The zero [Decision] blocks, and so does a panic in f. Without a policy links
// are kept and everything else follows [AllowRemoteContent].
func WithPolicy(f func(Request) Decision) Option { return func(o *options) { o.policy = f } }

// WithResolver gives the URL to use for a "cid:" reference, a relative
// reference or the address of a resource the message carries itself. It is
// asked for images and backgrounds, never for links. What it returns is
// checked like a rewritten URL. [Render] supplies a resolver over the
// message's parts, and tries this one first.
func WithResolver(f func(Reference) (string, bool)) Option {
	return func(o *options) { o.resolve = f }
}

// WebURLsOnly limits the URLs that a policy, resolver or attachment function
// may return to http, https, mailto, tel and base64 raster data URLs. By
// default relative URLs and fragments are accepted too, and application schemes
// only when [AllowSchemes] names them. WebURLsOnly refuses all three.
func WebURLsOnly() Option { return func(o *options) { o.webOnly = true } }

// AllowSchemes lets a policy, resolver or attachment function return URLs of
// the named application schemes, such as "myapp" for "myapp:attachment/1"; by
// default none is accepted. Names are compared without case and may end in ":".
// Script, data, file, blob and system handler schemes stay refused when named,
// and [WebURLsOnly] overrides this option. Links and references written in the
// message itself are not affected.
func AllowSchemes(names ...string) Option {
	return func(o *options) {
		if o.schemes == nil {
			o.schemes = map[string]bool{}
		}
		for _, n := range names {
			o.schemes[asciiLower(strings.TrimSuffix(n, ":"))] = true
		}
	}
}

// LinksInSameWindow leaves out target="_blank", which links carry by default.
func LinksInSameWindow() Option { return func(o *options) { o.sameWindow = true } }

// WithoutHeader leaves the subject, addresses and date out of [Render]'s view.
func WithoutHeader() Option { return func(o *options) { o.noHeader = true } }

// WithoutAttachmentList leaves the list of attachments out of [Render]'s view.
func WithoutAttachmentList() Option { return func(o *options) { o.noAttachments = true } }

// PreferText has [Render] show the plain text body when the message has both.
func PreferText() Option { return func(o *options) { o.preferText = true } }

// WithAttachmentURL has [Render] ask f for the URL of an attachment a body
// refers to, instead of putting its bytes into the HTML as a data URL. An
// empty result drops the reference.
func WithAttachmentURL(f func(item.Attachment) string) Option {
	return func(o *options) { o.attachmentURL = f }
}

// WithCard has [Render] write what f returns above the body, such as a
// calendar card. It is written as given, not sanitised, so f must escape
// everything it takes from the message.
func WithCard(f func(item.Item) string) Option { return func(o *options) { o.card = f } }

// WithStatusBanner has [Render] write what f returns above the header, outside
// the message's box, where the message cannot imitate it. It is written as
// given, not sanitised, so f must escape everything it takes from the message.
func WithStatusBanner(f func(item.Item) string) Option { return func(o *options) { o.banner = f } }
