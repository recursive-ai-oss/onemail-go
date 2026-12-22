package display

import (
	"math"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

type fromTextOptions struct {
	fragment, noLinks bool
	flowed, delSp     bool
	tabWidth          int
	maxInput          int
	maxOutput         int
	maxQuote          int
}

// FromTextOption sets how [FromText] and [FromParagraphs] work.
type FromTextOption func(*fromTextOptions)

// Fragment leaves out the doctype, head and body that FromText writes by
// default.
func Fragment() FromTextOption { return func(o *fromTextOptions) { o.fragment = true } }

// WithFlowed reads the text as format=flowed first (RFC 3676).
func WithFlowed(delSp bool) FromTextOption {
	return func(o *fromTextOptions) { o.flowed, o.delSp = true, delSp }
}

// NoLinks leaves addresses in the text as text.
func NoLinks() FromTextOption { return func(o *fromTextOptions) { o.noLinks = true } }

// WithTabWidth sets how many spaces a tab is written as: 4 by default, at most 64.
func WithTabWidth(n int) FromTextOption { return func(o *fromTextOptions) { o.tabWidth = n } }

// WithMaxQuoteDepth sets the deepest nesting of quotations written; deeper quoting
// is shown at this depth. The default, and the most, is 32.
func WithMaxQuoteDepth(n int) FromTextOption { return func(o *fromTextOptions) { o.maxQuote = n } }

// WithFromTextLimits sets the most bytes of text read (MaxInput) and of HTML
// written (MaxOutput), not counting the tags that close what is open when the
// limit is reached. The other fields are not used. Zero keeps the defaults of
// 16 MiB and 64 MiB and a negative value removes the limit.
func WithFromTextLimits(l Limits) FromTextOption {
	return func(o *fromTextOptions) { o.maxInput, o.maxOutput = l.MaxInput, l.MaxOutput }
}

// Markup is HTML made from text.
type Markup struct {
	HTML string
	// Truncated reports that a limit left content out.
	Truncated bool
	// Defects says what was left out or altered, each once, without positions.
	Defects []item.Defect
}

// FromText writes plain text as HTML: a blank line ends a paragraph, a line end
// is a <br>, each leading ">" is one level of quotation, leading and repeated
// spaces are kept, and web and mail addresses become links. Control characters
// are removed, and in the text of a link so that it cannot pose as another,
// invisible characters and direction overrides are percent-encoded. The result
// is safe to show: all of the text is escaped.
func FromText(text string, opts ...FromTextOption) Markup {
	w := newHTMLWriter(opts)
	if len(text) > w.o.maxInput {
		n := w.o.maxInput
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
		w.limit(DefectInputTruncated)
	}
	text = strings.ToValidUTF8(text, "\uFFFD")
	if w.o.flowed {
		for _, p := range ParseFlowed(text, w.o.delSp) {
			if w.line(p.QuoteDepth, p.Text); w.full {
				break
			}
		}
	} else {
		for l := range lines(text) {
			if w.line(quoted(l)); w.full {
				break
			}
		}
	}
	return w.finish()
}

// FromParagraphs writes paragraphs, such as those [ParseFlowed] reads, as
// [FromText] writes lines. The input limit and [WithFlowed] do not apply.
func FromParagraphs(paragraphs []Paragraph, opts ...FromTextOption) Markup {
	w := newHTMLWriter(opts)
	for _, p := range paragraphs {
		if w.line(p.QuoteDepth, strings.ToValidUTF8(p.Text, "\uFFFD")); w.full {
			break
		}
	}
	return w.finish()
}

type htmlWriter struct {
	o         fromTextOptions
	b         []byte
	depth     int
	paragraph bool
	full      bool // the output limit is reached
	out       Markup
}

func newHTMLWriter(opts []FromTextOption) *htmlWriter {
	w := &htmlWriter{}
	o := &w.o
	for _, f := range opts {
		f(o)
	}
	for _, l := range []struct {
		v   *int
		def int
	}{{&o.maxInput, 16 << 20}, {&o.maxOutput, 64 << 20}} {
		switch {
		case *l.v == 0:
			*l.v = l.def
		case *l.v < 0:
			*l.v = math.MaxInt
		}
	}
	if o.maxQuote <= 0 || o.maxQuote > maxQuoteDepth {
		o.maxQuote = maxQuoteDepth
	}
	if o.tabWidth <= 0 {
		o.tabWidth = 4
	}
	o.tabWidth = min(o.tabWidth, 64)
	if !o.fragment {
		w.b = append(w.b, `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>`...)
	}
	return w
}

func (w *htmlWriter) limit(code item.Code) {
	w.out.Truncated = true
	addDefect(&w.out.Defects, code)
}

func (w *htmlWriter) finish() Markup {
	w.quote(0)
	w.closeParagraph()
	if !w.o.fragment {
		w.b = append(w.b, "</body></html>"...)
	}
	w.out.HTML = string(w.b)
	return w.out
}

func (w *htmlWriter) closeParagraph() {
	if w.paragraph {
		w.b = append(w.b, "</p>"...)
		w.paragraph = false
	}
}

func (w *htmlWriter) quote(d int) {
	if d != w.depth {
		w.closeParagraph()
	}
	for ; w.depth < d; w.depth++ {
		w.b = append(w.b, `<blockquote type="cite">`...)
	}
	for ; w.depth > d; w.depth-- {
		w.b = append(w.b, "</blockquote>"...)
	}
}

// room reports whether more may be written.
func (w *htmlWriter) room() bool {
	if !w.full && len(w.b) >= w.o.maxOutput {
		w.full = true
		w.limit(DefectOutputTruncated)
	}
	return !w.full
}

func (w *htmlWriter) line(d int, s string) {
	if !w.room() {
		return
	}
	if d > w.o.maxQuote {
		d = w.o.maxQuote
		addDefect(&w.out.Defects, DefectQuoteDepthCapped)
	}
	w.quote(max(d, 0))
	if strings.TrimSpace(s) == "" {
		w.closeParagraph()
		return
	}
	if w.paragraph {
		w.b = append(w.b, "<br>"...)
	} else {
		w.b = append(w.b, "<p>"...)
		w.paragraph = true
	}
	w.rich(s)
}

// text writes escaped text, up to the character that would pass the limit.
func (w *htmlWriter) text(s string) {
	for s != "" && w.room() {
		n := min(len(s), 64)
		for n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		mark := len(w.b)
		if w.b = appendText(w.b, s[:n]); len(w.b) > w.o.maxOutput {
			w.b = w.b[:mark]
			for _, r := range s[:n] {
				mark = len(w.b)
				if w.b = appendText(w.b, string(r)); len(w.b) > w.o.maxOutput {
					w.b = w.b[:mark]
					break
				}
			}
			w.full = true
			w.limit(DefectOutputTruncated)
			return
		}
		s = s[n:]
	}
}

// rich writes a line with its links and its spacing.
func (w *htmlWriter) rich(line string) {
	line = strings.Map(func(r rune) rune {
		if r != '\t' && unwritable(r) {
			addDefect(&w.out.Defects, DefectControlsRemoved)
			return -1
		}
		return r
	}, line)
	space := true // at the start a plain space would not show
	spaced := func(s string) {
		done := 0
		for i := 0; i < len(s) && !w.full; i++ {
			switch s[i] {
			case ' ':
				if space {
					w.text(s[done:i])
					if w.room() {
						w.b = append(w.b, "&nbsp;"...)
					}
					done = i + 1
				}
				space = !space
			case '\t':
				w.text(s[done:i])
				for range w.o.tabWidth {
					if w.room() {
						w.b = append(w.b, "&nbsp;"...)
					}
				}
				done, space = i+1, false
			default:
				space = false
			}
		}
		w.text(s[done:])
	}
	if w.o.noLinks {
		spaced(line)
		return
	}
	for _, seg := range findLinks(line, []string{"http://", "https://", "ftp://", "mailto:"}, true) {
		if !w.room() {
			return
		}
		if !seg.link {
			spaced(seg.text)
			continue
		}
		href := seg.text
		if hasFoldPrefix(href, "www.") {
			href = "http://" + href
		}
		mark := len(w.b)
		w.b = appendAttr(append(w.b, "<a"...), "href", href)
		w.b = append(appendText(append(w.b, '>'), showURL(seg.text)), "</a>"...)
		if len(w.b) > w.o.maxOutput {
			w.b = w.b[:mark]
			w.full = true
			w.limit(DefectOutputTruncated)
		}
		space = false
	}
}
