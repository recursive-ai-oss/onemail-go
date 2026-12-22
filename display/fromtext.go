package display

import "strings"

type fromTextOptions struct {
	fragment      bool
	flowed, delSp bool
}

// FromTextOption sets how [FromText] works.
type FromTextOption func(*fromTextOptions)

// Fragment leaves out the doctype, head and body that FromText writes by
// default.
func Fragment() FromTextOption { return func(o *fromTextOptions) { o.fragment = true } }

// FromFlowed reads the text as format=flowed first (RFC 3676).
func FromFlowed(delSp bool) FromTextOption {
	return func(o *fromTextOptions) { o.flowed, o.delSp = true, delSp }
}

// FromText writes plain text as HTML: a blank line ends a paragraph, a line end
// is a <br>, each leading ">" is one level of quotation (at most 32), leading
// and repeated spaces are kept, and web and mail addresses become links.
// Control characters are removed, and in the text of a link so that it cannot
// pose as another, invisible characters and direction overrides are
// percent-encoded. The result is safe to show: all of the text
// is escaped. It has no limits of its own; its size is linear in the text's.
func FromText(text string, opts ...FromTextOption) string {
	var o fromTextOptions
	for _, f := range opts {
		f(&o)
	}
	text = strings.ToValidUTF8(text, "\uFFFD")
	var b []byte
	if !o.fragment {
		b = append(b, `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>`...)
	}
	depth, paragraph := 0, false
	closeParagraph := func() {
		if paragraph {
			b = append(b, "</p>"...)
			paragraph = false
		}
	}
	quote := func(d int) {
		if d != depth {
			closeParagraph()
		}
		for ; depth < d; depth++ {
			b = append(b, `<blockquote type="cite">`...)
		}
		for ; depth > d; depth-- {
			b = append(b, "</blockquote>"...)
		}
	}
	line := func(d int, s string) {
		quote(min(d, maxQuoteDepth))
		if strings.TrimSpace(s) == "" {
			closeParagraph()
			return
		}
		if paragraph {
			b = append(b, "<br>"...)
		} else {
			b = append(b, "<p>"...)
			paragraph = true
		}
		b = appendRich(b, s)
	}
	if o.flowed {
		for _, p := range ParseFlowed(text, o.delSp) {
			line(p.QuoteDepth, p.Text)
		}
	} else {
		for l := range lines(text) {
			d, i := 0, 0
			// ">>", "> >" and "> > " are all two levels.
			for i < len(l) && l[i] == '>' {
				d++
				i++
				if i < len(l) && l[i] == ' ' {
					i++
				}
			}
			line(d, l[i:])
		}
	}
	quote(0)
	closeParagraph()
	if !o.fragment {
		b = append(b, "</body></html>"...)
	}
	return string(b)
}

// appendRich writes a line with its links and its spacing.
func appendRich(b []byte, line string) []byte {
	line = strings.Map(func(r rune) rune {
		if r != '\t' && unwritable(r) {
			return -1
		}
		return r
	}, line)
	space := true // at the start a plain space would not show
	spaced := func(s string) {
		done := 0
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case ' ':
				if space {
					b = append(appendText(b, s[done:i]), "&nbsp;"...)
					done = i + 1
				}
				space = !space
			case '\t':
				b = append(appendText(b, s[done:i]), "&nbsp;&nbsp;&nbsp;&nbsp;"...)
				done, space = i+1, false
			default:
				space = false
			}
		}
		b = appendText(b, s[done:])
	}
	for _, seg := range findLinks(line, []string{"http://", "https://", "ftp://", "mailto:"}, true) {
		if !seg.link {
			spaced(seg.text)
			continue
		}
		href := seg.text
		if hasFoldPrefix(href, "www.") {
			href = "http://" + href
		}
		b = appendAttr(append(b, "<a"...), "href", href)
		b = append(appendText(append(b, '>'), showURL(seg.text)), "</a>"...)
		space = false
	}
	return b
}
