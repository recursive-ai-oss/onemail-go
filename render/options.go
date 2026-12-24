package render

import (
	"errors"
	"fmt"
	"math"
	"time"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/pdf"
)

// Errors of a render. Each is matched with errors.Is.
var (
	// ErrOptions reports an option that cannot be used, such as margins that
	// leave no room. Nothing has been read or written.
	ErrOptions = errors.New("render: invalid option")
	// ErrPageLimit reports a PDF that needs more pages than
	// [Limits.MaxPDFPages], or a PNG render of more than 100,000 pages.
	ErrPageLimit = errors.New("render: page limit")
	// ErrSizeLimit reports a document of more than [Limits.MaxElements]
	// elements and lines, or whose style sheets would take too long to match;
	// see [Limits.MaxElements].
	ErrSizeLimit = errors.New("render: document too large")
	// ErrTimeLimit reports a render that took longer than
	// [Limits.MaxDuration].
	ErrTimeLimit = errors.New("render: time limit")
	// ErrEngine reports that the layout engine could not produce the output,
	// for example a PDF that would not meet the profile asked for.
	ErrEngine = errors.New("render: layout engine")
)

// PageSetup is a page size and its margins (top, right, bottom, left) in CSS
// pixels, 96 to the inch. Each edge is from 4 to 14,400 px, margins are not
// negative and must leave some room for content.
type PageSetup = pdf.PageSetup

// The common paper sizes with margins of 48 px. A4 is the default.
var (
	A4     = PageSetup{Width: 793.7, Height: 1122.5, Margin: [4]float64{48, 48, 48, 48}}
	Letter = PageSetup{Width: 816, Height: 1056, Margin: [4]float64{48, 48, 48, 48}}
)

// Profile is a set of conformance claims a PDF makes. Profiles combine.
type Profile = pdf.Profile

// The profiles.
const (
	// PDFUA1 claims PDF/UA-1 (ISO 14289-1).
	PDFUA1 = pdf.PDFUA1
	// PDFA2a claims PDF/A-2a (ISO 19005-2, level A).
	PDFA2a = pdf.PDFA2a
)

// MaxScale is the largest [WithScale].
const MaxScale = 8

// maxPagePixels bounds the image of one PNG page.
const maxPagePixels = 40_000_000

// Limits bound a render. A zero field keeps its default; a negative one
// removes the limit.
type Limits struct {
	// MaxPDFPages is the most pages of a PDF; a longer one fails with
	// [ErrPageLimit]. Default 2,000; the engine never makes more than
	// 100,000.
	MaxPDFPages int
	// MaxPNGPages is the most PNG pages written; the rest are left out and
	// reported. Default 100.
	MaxPNGPages int
	// MaxElements is the elements and the lines of the document to lay out,
	// together; a larger one fails with [ErrSizeLimit] before any layout.
	// Each costs some kilobytes of memory, so a small message can ask for
	// gigabytes. It also bounds styling: the selectors of the style sheets
	// times the elements may be at most 100 times it, since each may be tried
	// against each. Default 50,000, about a thousand pages of plain lines.
	MaxElements int
	// MaxDuration is the longest a render may take before it fails with
	// [ErrTimeLimit]. It is checked between steps of the work, so a render
	// can run a little over. Default 2 minutes.
	MaxDuration time.Duration
	// MaxImagePixels is the most pixels, over all frames, of one image; a
	// larger one is not drawn. Default 40,000,000.
	MaxImagePixels int64
	// MaxTotalImagePixels is the most pixels of all the different images of
	// a message together; images past it are not drawn. Default 100,000,000.
	MaxTotalImagePixels int64
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits { return Limits{}.withDefaults() }

func (l Limits) withDefaults() Limits {
	def := func(v *int64, d int64) {
		switch {
		case *v == 0:
			*v = d
		case *v < 0:
			*v = math.MaxInt64
		}
	}
	pdfPages, pngPages, dur := int64(l.MaxPDFPages), int64(l.MaxPNGPages), int64(l.MaxDuration)
	elements := int64(l.MaxElements)
	def(&elements, 50_000)
	l.MaxElements = int(min(elements, math.MaxInt32))
	def(&pdfPages, 2000)
	def(&pngPages, 100)
	def(&dur, int64(2*time.Minute))
	def(&l.MaxImagePixels, 40_000_000)
	def(&l.MaxTotalImagePixels, 100_000_000)
	l.MaxPDFPages = int(min(pdfPages, pdf.DefaultMaxPages))
	l.MaxPNGPages = int(min(pngPages, math.MaxInt32))
	l.MaxDuration = time.Duration(dur)
	return l
}

type options struct {
	page        PageSetup
	language    string
	untagged    bool
	profile     Profile
	scale       float64
	first, last int
	limits      Limits
	display     []display.Option
	resources   func(string) ([]byte, bool)
	fonts       *onerender.Fonts
}

// Option changes how a message is rendered.
type Option func(*options)

// WithPage sets the page size and margins. The default is [A4].
func WithPage(p PageSetup) Option { return func(o *options) { o.page = p } }

// WithLanguage sets the language of the document and of the PDF, a BCP 47 tag.
// The default is "en".
func WithLanguage(tag string) Option { return func(o *options) { o.language = tag } }

// Untagged leaves the structure tree out of a PDF. A PDF is tagged by default;
// a profile needs the tags, so the two together are refused.
func Untagged() Option { return func(o *options) { o.untagged = true } }

// WithProfile makes the PDF claim conformance. A message without a subject is
// then titled "(no subject)", as PDF/UA needs a title.
func WithProfile(p Profile) Option { return func(o *options) { o.profile = p } }

// WithScale sets the device pixels per CSS pixel of PNG pages, above 0 and at
// most [MaxScale]; 2 gives 192 dpi. The default is 1. A page over 40 million
// pixels is refused.
func WithScale(s float64) Option { return func(o *options) { o.scale = s } }

// WithPageRange chooses the PNG pages written, counted from 1. A last page of
// 0 means the end, and a first page of 0 the first. A range that runs past the
// end stops there and is reported; one wholly past the end writes nothing. It
// does not affect a PDF.
func WithPageRange(first, last int) Option {
	return func(o *options) { o.first, o.last = first, last }
}

// WithLimits sets the limits of the render. The sanitiser has its own, set
// with display.WithLimits through [WithDisplay].
func WithLimits(l Limits) Option { return func(o *options) { o.limits = l } }

// WithDisplay passes options to [display.Render], which makes what is drawn:
// display.PreferText, display.WithoutHeader, display.WithoutAttachmentList,
// display.WithCard, display.AllowRemoteContent, display.WithLimits and the
// rest. It may be given more than once.
func WithDisplay(opts ...display.Option) Option {
	return func(o *options) { o.display = append(o.display, opts...) }
}

// WithResources supplies remote resources: f is given an absolute address that
// the message names and the display policy allowed, and returns its bytes. It
// is the only way such content reaches the output; the package fetches
// nothing. f is called once for an address in a render, and what it returns
// must not change until the render ends. A panic in f counts as not found. An
// image it returns must be a raster image within the pixel [Limits].
func WithResources(f func(url string) ([]byte, bool)) Option {
	return func(o *options) { o.resources = f }
}

// WithFonts draws with exactly these fonts. The set must not be changed while
// a render uses it.
func WithFonts(f *onerender.Fonts) Option { return func(o *options) { o.fonts = f } }

func newOptions(opts []Option) (options, error) {
	o := options{page: A4, language: "en", scale: 1}
	for _, f := range opts {
		f(&o)
	}
	o.limits = o.limits.withDefaults()
	bad := func(format string, a ...any) (options, error) {
		return o, fmt.Errorf("%w: "+format, append([]any{ErrOptions}, a...)...)
	}
	// The zero PageSetup means A4 to the engine; here it is a mistake.
	if o.page == (PageSetup{}) {
		return bad("empty page setup")
	}
	if err := o.page.Validate(); err != nil {
		return bad("%v", err)
	}
	if !(o.scale > 0 && o.scale <= MaxScale) {
		return bad("scale %v is not above 0 and at most %d", o.scale, MaxScale)
	}
	if o.first < 0 || o.last < 0 || o.last != 0 && o.last < o.first {
		return bad("page range %d to %d", o.first, o.last)
	}
	if o.untagged && o.profile != 0 {
		return bad("a conformance profile needs a tagged PDF")
	}
	if o.profile&^(PDFUA1|PDFA2a) != 0 {
		return bad("unknown profile")
	}
	return o, nil
}

// The defects of a render, in the family [Family].
const (
	// DefectDisplayTruncated: a sanitiser limit left part of the body out.
	DefectDisplayTruncated item.Code = "display-truncated"
	// DefectUnresolvedReference: a reference to a part of the message matched
	// none, or the part was too large to draw; see [Result.Unresolved].
	DefectUnresolvedReference item.Code = "unresolved-reference"
	// DefectResourceNotServed: the layout asked for an address and got
	// nothing; see [Result.Unserved].
	DefectResourceNotServed item.Code = "resource-not-served"
	// DefectImageLimited: an image was over the pixel limits and was not
	// drawn.
	DefectImageLimited item.Code = "image-limited"
	// DefectPagesLimited: PNG pages were left out because of
	// [Limits.MaxPNGPages].
	DefectPagesLimited item.Code = "pages-limited"
	// DefectPageRangeClamped: the page range ran past the last page.
	DefectPageRangeClamped item.Code = "page-range-clamped"
)

// Family is the defect family of this package.
const Family item.Family = "render"

// Result reports on a render.
type Result struct {
	// Pages is the number of pages the message has, whatever was written.
	Pages int
	// Written is the number of pages written.
	Written int
	// Defects lists what was left out, each code once, without positions.
	Defects []item.Defect
	// Unresolved lists the references to parts of the message that nothing
	// answered.
	Unresolved []string
	// Unserved lists the addresses the layout asked for and got nothing, at
	// most 1,000.
	Unserved []string
	// Diagnostics is the engine's account of what it left out or
	// approximated, such as unsupported CSS or characters no font has.
	Diagnostics []onerender.Diagnostic
}

func (r *Result) defect(c item.Code) {
	for _, d := range r.Defects {
		if d.Code == c {
			return
		}
	}
	r.Defects = append(r.Defects, item.Defect{Family: Family, Code: c, Offset: -1})
}
