package rtf

import (
	"encoding/base64"
	"html"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type renderer struct {
	c    *converter
	html strings.Builder
	text strings.Builder

	// the document's usual font and size, set on the div
	font string
	size int

	full bool // the text reached its limit
}

func (c *converter) render() Converted {
	c.markLists()
	r := &renderer{c: c}
	r.dominant()
	r.html.WriteString(`<div class="rtf-body" style="white-space:pre-wrap`)
	if r.font != "" {
		r.html.WriteString(";font-family:'" + r.font + "'")
	}
	if r.size > 0 {
		r.html.WriteString(";font-size:" + points(r.size))
	}
	r.html.WriteString(`">`)
	var paragraphs []*paragraph
	for _, b := range c.blocks {
		if b.rows == nil {
			paragraphs = append(paragraphs, b.p)
			continue
		}
		r.paragraphs(paragraphs, false)
		paragraphs = paragraphs[:0]
		r.table(b.rows)
	}
	r.paragraphs(paragraphs, false)
	r.html.WriteString("</div>")
	text := strings.TrimSuffix(r.text.String(), "\r\n")
	if limit := c.opts.limits.MaxTextBytes; len(text) > limit {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		text = strings.TrimSuffix(text[:limit], "\r")
		c.stop()
	}
	return Converted{HTML: r.html.String(), Text: text}
}

// markLists numbers the list items and finds the headings.
func (c *converter) markLists() {
	type key struct {
		list, id int
	}
	type counter struct {
		n    [maxLevels]int
		used [maxLevels]bool
	}
	counters := map[key]*counter{}
	defs := map[int]*listDef{}
	for i := range c.lists {
		defs[c.lists[i].id] = &c.lists[i]
	}
	mark := func(p *paragraph) {
		f := p.format
		p.heading = c.styles[f.style]
		var level listLevel
		var k key
		depth := 0
		switch {
		case f.list > 0:
			depth = max(0, min(f.level, maxLevels-1))
			level = listLevel{kind: 'b', start: 1}
			id, ok := c.overrides[f.list]
			def := defs[id]
			if !ok || def == nil || len(def.levels) == 0 {
				c.defects.add(DefectUndefinedReference, -1)
			} else {
				if depth >= len(def.levels) {
					depth = len(def.levels) - 1
					c.defects.add(DefectAmbiguousListLevel, -1)
				}
				level = def.levels[depth]
			}
			k = key{list: f.list}
		case f.oldList != nil:
			depth = f.oldList.level
			level = listLevel{kind: f.oldList.kind, start: f.oldList.start}
			k = key{id: 1}
		default:
			return
		}
		if level.kind == 'n' || len(p.in) == 0 {
			return
		}
		n := counters[k]
		if n == nil {
			n = &counter{}
			counters[k] = n
		}
		if !n.used[depth] {
			n.used[depth], n.n[depth] = true, level.start
		} else {
			n.n[depth]++
		}
		for i := depth + 1; i < maxLevels; i++ {
			n.used[i] = false
		}
		p.marker, p.depth, p.number = level.kind, depth, n.n[depth]
	}
	for _, b := range c.blocks {
		if b.p != nil {
			mark(b.p)
		}
		for _, row := range b.rows {
			for _, cell := range row {
				for _, p := range cell {
					mark(p)
				}
			}
		}
	}
}

// dominant finds the font and size most of the text is in.
func (r *renderer) dominant() {
	fonts, sizes := map[string]int{}, map[int]int{}
	var bestFont, bestSize int
	count := func(p *paragraph) {
		for _, in := range p.in {
			if in.kind != inText {
				continue
			}
			name, size := r.fontName(in.f.font), halfPoints(in.f.size)
			fonts[name] += len(in.text)
			if fonts[name] > bestFont {
				r.font, bestFont = name, fonts[name]
			}
			sizes[size] += len(in.text)
			if sizes[size] > bestSize {
				r.size, bestSize = size, sizes[size]
			}
		}
	}
	for _, b := range r.c.blocks {
		if b.p != nil {
			count(b.p)
		}
		for _, row := range b.rows {
			for _, cell := range row {
				for _, p := range cell {
					count(p)
				}
			}
		}
	}
}

// fontName returns the name of a font, cut to what is safe in a style
// attribute.
func (r *renderer) fontName(n int) string {
	f := r.c.fonts.font(n)
	if f == nil {
		return ""
	}
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == ' ' || c == '-' || c == '_' {
			return c
		}
		return -1
	}, strings.ToValidUTF8(string(f.name), "")))
}

func halfPoints(size int) int {
	if size == 0 {
		return 24 // RTF 1.9.1: \fs defaults to 24 half points
	}
	return size
}

func points(half int) string {
	s := strconv.Itoa(half / 2)
	if half%2 != 0 {
		s += ".5"
	}
	return s + "pt"
}

func (r *renderer) say(s string) {
	if !r.full {
		r.text.WriteString(s)
		// One byte past the limit is enough to know it was passed.
		r.full = r.text.Len() > r.c.opts.limits.MaxTextBytes+2
	}
}

var alignments = map[byte]string{'c': "center", 'r': "right", 'j': "justify"}

// paragraphs writes a run of paragraphs, with the lists among them. inCell
// keeps them on one line of the plain text.
func (r *renderer) paragraphs(ps []*paragraph, inCell bool) {
	type list struct {
		depth   int
		ordered bool
	}
	var open []list
	closeList := func() {
		if open[len(open)-1].ordered {
			r.html.WriteString("</li></ol>")
		} else {
			r.html.WriteString("</li></ul>")
		}
		open = open[:len(open)-1]
	}
	for i, p := range ps {
		if inCell && i > 0 {
			r.say(" ")
		}
		if p.marker != 0 {
			ordered := p.marker != 'b'
			for len(open) > 0 && (open[len(open)-1].depth > p.depth || open[len(open)-1].depth == p.depth && open[len(open)-1].ordered != ordered) {
				closeList()
			}
			if len(open) == 0 || open[len(open)-1].depth < p.depth {
				switch {
				case !ordered:
					r.html.WriteString("<ul>")
				case p.marker == '1':
					r.html.WriteString(`<ol start="` + strconv.Itoa(p.number) + `">`)
				default:
					r.html.WriteString(`<ol type="` + string(rune(p.marker)) + `" start="` + strconv.Itoa(p.number) + `">`)
				}
				open = append(open, list{p.depth, ordered})
			} else {
				r.html.WriteString("</li>")
			}
			r.say(strings.Repeat("  ", p.depth) + markerText(p.marker, p.number))
			r.element("li", p)
			r.inlines(p.in)
		} else {
			for len(open) > 0 {
				closeList()
			}
			tag := "p"
			if p.heading > 0 {
				tag = "h" + strconv.Itoa(p.heading)
			}
			// A cell of one plain paragraph holds its content directly.
			bare := inCell && len(ps) == 1 && tag == "p" && p.format.align == 0 && !p.format.rtl
			if !bare {
				r.element(tag, p)
			}
			if len(p.in) == 0 && !inCell {
				r.html.WriteString("<br>")
			}
			r.inlines(p.in)
			if !bare {
				r.html.WriteString("</" + tag + ">")
			}
		}
		if !inCell {
			r.say("\r\n")
		}
	}
	for len(open) > 0 {
		closeList()
	}
}

func markerText(kind byte, n int) string {
	var s string
	switch kind {
	case 'b':
		return "\u2022 "
	case 'a', 'A':
		if n > 0 {
			s = strings.Repeat(string(rune('a'+(n-1)%26)), min((n-1)/26+1, 4))
		}
	case 'i', 'I':
		if n > 0 && n < 4000 {
			for _, d := range []struct {
				v int
				s string
			}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
				for n >= d.v {
					s, n = s+d.s, n-d.v
				}
			}
		}
	}
	if s == "" {
		s = strconv.Itoa(n)
	} else if kind == 'A' || kind == 'I' {
		s = strings.ToUpper(s)
	}
	return s + ". "
}

func (r *renderer) element(tag string, p *paragraph) {
	r.html.WriteString("<" + tag)
	if p.format.rtl {
		r.html.WriteString(` dir="rtl"`)
	}
	if a := alignments[p.format.align]; a != "" {
		r.html.WriteString(` style="text-align:` + a + `"`)
	}
	r.html.WriteString(">")
}

func (r *renderer) table(rows []tableRow) {
	r.html.WriteString("<table>")
	for _, row := range rows {
		r.html.WriteString("<tr>")
		for i, cell := range row {
			if i > 0 {
				r.say("\t")
			}
			r.html.WriteString("<td>")
			r.paragraphs(cell, true)
			r.html.WriteString("</td>")
		}
		r.html.WriteString("</tr>")
		r.say("\r\n")
	}
	r.html.WriteString("</table>")
}

// inlines writes the content of a paragraph, one link element around each run
// of the same link.
func (r *renderer) inlines(ins []inline) {
	for i := 0; i < len(ins); {
		link := ins[i].link
		j := i
		for j < len(ins) && ins[j].link == link {
			j++
		}
		if link > 0 {
			r.html.WriteString(`<a href="` + html.EscapeString(r.c.links[link-1]) + `">`)
		}
		for _, in := range ins[i:j] {
			r.inline(in)
		}
		if link > 0 {
			r.html.WriteString("</a>")
			r.address(r.c.links[link-1], ins[i:j])
		}
		i = j
	}
}

// address writes the target of a link into the plain text, unless the link's
// text already says it.
func (r *renderer) address(url string, ins []inline) {
	var words []byte
	for _, in := range ins {
		if len(words) <= len(url) {
			words = append(words, in.text...)
		}
	}
	if s := strings.TrimSpace(string(words)); s != url && "mailto:"+s != url && url[0] != '#' {
		r.say(" <" + url + ">")
	}
}

func (r *renderer) inline(in inline) {
	switch in.kind {
	case inBreak:
		r.html.WriteString("<br>")
		r.say("\r\n")
	case inAttachment:
		r.html.WriteString(`<span data-rtf-attachment="` + strconv.Itoa(in.n) + `"></span>`)
	case inImage:
		r.image(in.n)
	case inText:
		r.say(string(in.text))
		r.run(in.f, string(in.text))
	}
}

func (r *renderer) image(n int) {
	img := &r.c.images[n]
	if !img.Displayable {
		r.html.WriteString(`<span data-rtf-image="` + strconv.Itoa(n) + `"></span>`)
		return
	}
	r.html.WriteString(`<img src="`)
	if r.c.opts.contentIDs {
		r.html.WriteString("cid:" + img.ContentID)
	} else {
		r.html.WriteString("data:" + img.ContentType + ";base64,")
		enc := base64.NewEncoder(base64.StdEncoding, &r.html)
		enc.Write(img.Data)
		enc.Close()
	}
	r.html.WriteString(`" alt="` + html.EscapeString(img.Description) + `"`)
	if img.Width > 0 {
		r.html.WriteString(` width="` + strconv.Itoa(img.Width) + `"`)
	}
	if img.Height > 0 {
		r.html.WriteString(` height="` + strconv.Itoa(img.Height) + `"`)
	}
	r.html.WriteString(">")
}

// run writes text in its format, saying only what differs from the document's
// usual font.
func (r *renderer) run(f charFormat, text string) {
	var style []string
	if name := r.fontName(f.font); name != "" && name != r.font {
		style = append(style, "font-family:'"+name+"'")
	}
	if size := halfPoints(f.size); size != r.size {
		style = append(style, "font-size:"+points(size))
	}
	if f.color > 0 {
		style = append(style, "color:"+hexColor(r.c.colors[f.color]))
	}
	if f.background > 0 {
		style = append(style, "background-color:"+hexColor(r.c.colors[f.background]))
	}
	if f.caps {
		style = append(style, "text-transform:uppercase")
	}
	if f.scaps {
		style = append(style, "font-variant:small-caps")
	}
	var tags []string
	for _, t := range []struct {
		on  bool
		tag string
	}{{f.bold, "b"}, {f.italic, "i"}, {f.underline, "u"}, {f.strike, "s"}, {f.script > 0, "sup"}, {f.script < 0, "sub"}} {
		if t.on {
			tags = append(tags, t.tag)
			r.html.WriteString("<" + t.tag + ">")
		}
	}
	if style != nil {
		r.html.WriteString(`<span style="` + strings.Join(style, ";") + `">`)
	}
	r.html.WriteString(html.EscapeString(text))
	if style != nil {
		r.html.WriteString("</span>")
	}
	for i := len(tags) - 1; i >= 0; i-- {
		r.html.WriteString("</" + tags[i] + ">")
	}
}

func hexColor(rgb uint32) string {
	s := strconv.FormatUint(uint64(rgb|1<<24), 16)
	return "#" + s[1:]
}
