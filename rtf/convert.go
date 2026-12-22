package rtf

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// Converted is the outcome of [ToHTML].
type Converted struct {
	// HTML is a fragment: one <div class="rtf-body"> element. It is built
	// from the document's text and a fixed set of elements, so it holds no
	// script, event handler or data: link, and loads nothing but the
	// document's own pictures.
	HTML string
	// Text is the same content as plain text, with lines ending in CR LF, list
	// items marked, table cells separated by tabs and links written as
	// "text <url>".
	Text string
	// Images are the pictures in document order.
	Images []Image
	// Attachments counts the places the document marks for attachments
	// (\objattph). The HTML has an empty span with data-rtf-attachment at
	// each, numbered from 0.
	Attachments int
	// CodePage is the document's own code page, 1252 when it states none.
	CodePage int
	Defects  []item.Defect
}

type charFormat struct {
	bold, italic, underline, strike bool
	hidden, deleted, caps, scaps    bool
	script                          int8 // 1 superscript, -1 subscript
	font                            int  // font number, -1 for the default
	size                            int  // half points, 0 for the default
	color, background               int  // colour table index, 0 for automatic
}

type paraFormat struct {
	align   byte // 0, 'c', 'r' or 'j'
	rtl     bool
	intbl   bool
	itap    int
	style   int
	list    int // \ls, 0 for none
	level   int // \ilvl
	oldList *oldList
}

// oldList is the \pn description of a list, from before list tables.
type oldList struct {
	level, start int
	kind         byte // as listLevel.kind
}

type inlineKind uint8

const (
	inText inlineKind = iota
	inBreak
	inImage
	inAttachment
)

type inline struct {
	kind inlineKind
	f    charFormat
	link int // 1-based index into the links, 0 for none
	text []byte
	n    int // the image or attachment
}

type paragraph struct {
	format paraFormat
	in     []inline
	// set for list items
	marker  byte // as listLevel.kind, 0 for none
	depth   int
	number  int
	heading int
}

type tableRow [][]*paragraph // cells

// block is a paragraph or, when rows is set, a table.
type block struct {
	p    *paragraph
	rows []tableRow
}

type listLevel struct {
	kind  byte // 'b' bullet, 'n' none, or an HTML list type: '1' 'I' 'i' 'A' 'a'
	start int
}

type listDef struct {
	id     int
	levels []listLevel
}

type field struct {
	instruction []byte
	link        int
	resolved    bool
}

type shape struct {
	instance    bool
	name        []byte
	description []byte
}

type opening uint8

const (
	opensNothing opening = iota
	opensPicture
	opensObject
	opensShape
)

type convertState struct {
	dest  destination
	base  destination // where the content of an object, shape or \ud goes
	f     charFormat
	p     paraFormat
	uc    int
	link  int
	field int // 1-based
	opens opening
	mark  int // nodes built before an object
	style int
	upr   bool // skipping the ANSI form of an \upr group
}

const (
	maxInstruction = 8 << 10
	maxNameLength  = 128
	maxColors      = 4096
	maxLevels      = 9
)

type converter struct {
	opts    options
	defects defects
	fonts   documentFonts
	a       assembler

	st    convertState
	stack []convertState

	colors    []uint32 // 0xRRGGBB, or noColor
	rgb       uint32
	styles    map[int]int // style number to heading level
	styleName []byte
	lists     []listDef
	overrides map[int]int // \ls to list id
	pendingID int

	fields []field
	links  []string
	shapes []shape
	pict   *picture

	images       []Image
	pictureBytes int
	attachments  int

	blocks     []block
	cur        *paragraph
	cell       []*paragraph
	row        tableRow
	rows       []tableRow
	rowDefined bool

	nodes, textBytes int
	full             bool
	symbol           bool // the symbol font defect has been reported
	nestedSeen       bool
	at               int
}

const noColor = 1 << 24

// ToHTML converts a document written as RTF to HTML and plain text. It keeps
// paragraphs, headings, lists, tables, links, pictures, fonts and colours;
// headers, footers, footnotes, hidden and deleted text are left out. Documents
// that wrap HTML or text are better read with [Deencapsulate].
//
// The result is the same for the same input and options. The error is
// [ErrFormat] when data is not RTF; damage and limits only add to Defects.
func ToHTML(data []byte, opts ...Option) (Converted, error) {
	o := newOptions(opts)
	c := &converter{opts: o, defects: defects{max: o.limits.MaxDefects}}
	if _, isRTF := detect(data); !isRTF {
		c.defects.add(DefectNotRTF, 0)
		return Converted{CodePage: 1252, Defects: c.defects.list}, ErrFormat
	}
	c.st = convertState{uc: 1, f: charFormat{font: -1}}
	c.a = assembler{emit: c.emit, fonts: &c.fonts, lookup: o.codePages, defects: &c.defects}
	tz := newTokenizer(data, &o)
	c.walk(&tz)
	c.defects.merge(tz.Defects())
	r := c.render()
	r.Images, r.Attachments, r.CodePage = c.images, c.attachments, c.fonts.defaultCodePage()
	r.Defects = c.defects.list
	return r, nil
}

func (c *converter) walk(tz *Tokenizer) {
	skip := 0
	opened, star, eatSpace := false, false, false
	for !c.full {
		tok, ok := tz.Next()
		if !ok {
			break
		}
		c.at = tok.Start
		switch tok.Kind {
		case GroupStart:
			c.stack = append(c.stack, c.st)
			c.st.opens = opensNothing
			skip, opened, star = 0, true, false
			continue
		case GroupEnd:
			skip, opened, star = 0, false, false
			if len(c.stack) == 0 {
				continue
			}
			c.close()
			if len(c.stack) == 0 {
				c.finish()
				return // anything after the document's group is ignored
			}
			continue
		}
		if opened && tok.Kind == ControlSymbol && tok.Name[0] == '*' {
			opened, star = false, true
			continue
		}
		opened = false
		if star {
			star = false
			if tok.Kind == ControlWord {
				c.starred(&tok)
				continue
			}
		}
		if skip > 0 {
			if tok.Kind != Text {
				if tok.Kind != Binary { // \binN and its data are one
					skip-- // RTF 1.9.1: a control word or symbol counts as one character
				}
				continue
			}
			n := min(skip, len(tok.Data))
			skip -= n
			if tok.Data = tok.Data[n:]; len(tok.Data) == 0 {
				continue
			}
		}
		// \objattph owns the one space that follows it.
		if eatSpace {
			eatSpace = false
			if tok.Kind == Text && tok.Data[0] == ' ' {
				if tok.Data = tok.Data[1:]; len(tok.Data) == 0 {
					continue
				}
			}
		}
		switch tok.Kind {
		case ControlWord:
			switch {
			case string(tok.Name) == "u" && tok.HasParam:
				if c.takesText() {
					c.a.unit(uint16(tok.Param), c.key(), c.at)
				}
				skip = c.st.uc
			case string(tok.Name) == "objattph":
				if c.st.dest == destBody {
					c.attachment()
					eatSpace = true
				}
			default:
				c.word(&tok)
			}
		case ControlSymbol:
			c.symbolToken(tok.Name[0])
		case HexEscape:
			if c.st.dest == destColorTable || c.st.dest == destPicture {
				continue
			}
			c.content([]byte{tok.Value})
		case Text:
			c.textToken(tok.Data)
		case Binary:
			if c.st.dest == destPicture && c.pict != nil {
				c.pict.add(tok.Data, c.pictureRoom())
			}
		}
	}
	for len(c.stack) > 0 {
		c.close()
	}
	c.finish()
}

func (c *converter) key() runKey { return runKey{c.st.f, c.st.link, c.st.dest} }

// takesText reports whether text in the current destination goes anywhere.
func (c *converter) takesText() bool {
	switch c.st.dest {
	case destBody, destFontTable, destStyles, destInstruction, destShapeName, destShapeValue:
		return true
	}
	return false
}

func (c *converter) textToken(b []byte) {
	switch c.st.dest {
	case destColorTable:
		for _, ch := range b {
			if ch == ';' && len(c.colors) < maxColors {
				c.colors = append(c.colors, c.rgb)
				c.rgb = noColor
			}
		}
	case destPicture:
		if c.pict != nil {
			c.pict.hex(b, c.pictureRoom())
		}
	default:
		c.content(b)
	}
}

func (c *converter) content(b []byte) {
	if !c.takesText() {
		return
	}
	if c.st.dest == destFontTable {
		if f := c.fonts.defining; f != nil {
			name, _, _ := bytes.Cut(b, []byte{';'})
			f.name = append(f.name, name[:min(len(name), maxNameLength-len(f.name))]...)
		}
		return
	}
	// The converter reads documents written by word processors, where
	// \fcharset0 means the document's ANSI code page rather than 1252.
	n := c.st.f.font
	if f := c.fonts.font(n); c.st.dest == destBody && f != nil && symbolFont(f) {
		if !c.symbol {
			c.symbol = true
			c.defects.add(DefectAmbiguousSymbolFont, c.at)
		}
		var s strings.Builder
		for _, ch := range b {
			switch {
			case ch == 0xb7:
				s.WriteRune('\u2022')
			case ch > 0x20:
				s.WriteRune(0xf000 + rune(ch))
			default:
				s.WriteByte(ch)
			}
			if s.Len() > c.opts.limits.MaxTextBytes {
				break
			}
		}
		c.a.str(s.String(), c.key(), c.at)
		return
	}
	c.a.bytes(b, c.fonts.codePage(n, 0), c.key(), c.at)
}

func symbolFont(f *fontInfo) bool {
	if f.charset == 2 {
		return true
	}
	name := bytes.TrimSpace(f.name)
	return f.charset < 0 && (bytes.EqualFold(name, []byte("Symbol")) || bytes.EqualFold(name, []byte("Wingdings")))
}

func (c *converter) symbolToken(s byte) {
	if !c.takesText() {
		return
	}
	var out string
	switch s {
	case '{', '}', '\\':
		out = string(rune(s))
	case '~':
		out = "\u00a0"
	case '_':
		out = "\u2011"
	case '-':
		out = "\u00ad"
	case '\r', '\n':
		if c.st.dest == destBody {
			c.endParagraph()
		}
		return
	default:
		return
	}
	c.a.str(out, c.key(), c.at)
}

// emit receives decoded text.
func (c *converter) emit(s string, k runKey) {
	switch k.dest {
	case destBody:
		if !k.f.hidden && !k.f.deleted {
			c.addText(s, k)
		}
	case destInstruction:
		if n := c.st.field; n > 0 && len(c.fields[n-1].instruction)+len(s) <= maxInstruction {
			c.fields[n-1].instruction = append(c.fields[n-1].instruction, s...)
		}
	case destStyles:
		name, _, end := strings.Cut(s, ";")
		if len(c.styleName)+len(name) <= maxNameLength {
			c.styleName = append(c.styleName, name...)
		}
		if end {
			c.endStyle()
		}
	case destShapeName:
		if n := len(c.shapes); n > 0 && len(c.shapes[n-1].name)+len(s) <= maxNameLength {
			c.shapes[n-1].name = append(c.shapes[n-1].name, s...)
		}
	case destShapeValue:
		if n := len(c.shapes); n > 0 && isWordDescription(c.shapes[n-1].name) {
			sh := &c.shapes[n-1]
			if len(sh.description)+len(s) <= maxInstruction {
				sh.description = append(sh.description, printable(s)...)
			}
			if c.pict != nil {
				c.pict.description = sh.description
			}
		}
	}
}

// printable drops the characters that have no place in text or HTML.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, s)
}

func (c *converter) endStyle() {
	name := strings.ToLower(strings.TrimSpace(string(c.styleName)))
	if rest, ok := strings.CutPrefix(name, "heading "); ok && len(rest) == 1 && rest[0] >= '1' && rest[0] <= '6' {
		if c.styles == nil {
			c.styles = map[int]int{}
		}
		c.styles[c.st.style] = int(rest[0] - '0')
	}
	c.styleName = c.styleName[:0]
}

// charge counts n bytes against the text limit.
func (c *converter) charge(n int) {
	if n > c.opts.limits.MaxTextBytes-c.textBytes {
		c.stop()
		return
	}
	c.textBytes += n
}

// node counts one built item and reports whether there is room for it.
func (c *converter) node() bool {
	if c.full || c.nodes >= c.opts.limits.MaxNodes {
		c.stop()
		return false
	}
	c.nodes++
	return true
}

func (c *converter) stop() {
	if !c.full {
		c.full = true
		c.defects.add(DefectContentLimitExceeded, c.at)
	}
}

func (c *converter) paragraph() *paragraph {
	if c.cur == nil {
		if !c.node() {
			return nil
		}
		c.cur = &paragraph{format: c.st.p}
	}
	return c.cur
}

func (c *converter) addInline(in inline) {
	if (in.kind == inBreak || in.kind == inImage) && (in.f.hidden || in.f.deleted) {
		return
	}
	p := c.paragraph()
	if p == nil || !c.node() {
		return
	}
	// A link's address and a picture's description can be long and are
	// written each time, so they count towards the text limit.
	if in.link > 0 && (len(p.in) == 0 || p.in[len(p.in)-1].link != in.link) {
		c.charge(len(c.links[in.link-1]))
	}
	if in.kind == inImage {
		c.charge(len(c.images[in.n].Description))
	}
	p.in = append(p.in, in)
	p.format = c.st.p
}

func (c *converter) addText(s string, k runKey) {
	s = printable(s)
	if s == "" || c.full {
		return
	}
	if room := c.opts.limits.MaxTextBytes - c.textBytes; len(s) > room {
		for room > 0 && !utf8.RuneStart(s[room]) {
			room--
		}
		s = s[:room]
		defer c.stop()
	}
	if s == "" {
		return
	}
	c.textBytes += len(s)
	if p := c.cur; p != nil && len(p.in) > 0 {
		if last := &p.in[len(p.in)-1]; last.kind == inText && last.f == k.f && last.link == k.link {
			last.text = append(last.text, s...)
			p.format = c.st.p
			return
		}
	}
	c.addInline(inline{kind: inText, f: k.f, link: k.link, text: []byte(s)})
}

func (c *converter) attachment() {
	c.a.flush(c.at)
	c.addInline(inline{kind: inAttachment, f: c.st.f, link: c.st.link, n: c.attachments})
	c.attachments++
}

func (c *converter) endParagraph() {
	c.a.flush(c.at)
	p := c.paragraph()
	if p == nil {
		return
	}
	p.format = c.st.p
	c.cur = nil
	if p.format.intbl || p.format.itap > 0 {
		c.cell = append(c.cell, p)
		return
	}
	c.endTable()
	c.blocks = append(c.blocks, block{p: p})
}

func (c *converter) endCell() {
	if c.cur != nil {
		c.cell = append(c.cell, c.cur)
		c.cur = nil
	}
	if c.node() {
		c.row = append(c.row, c.cell)
		c.cell = nil
	}
}

func (c *converter) endRow() {
	if len(c.cell) > 0 {
		c.row = append(c.row, c.cell)
		c.cell = nil
	}
	if len(c.row) > 0 {
		c.rows = append(c.rows, c.row)
		c.row = nil
	}
	c.rowDefined = false
}

func (c *converter) endTable() {
	c.endRow()
	if len(c.rows) > 0 {
		c.blocks = append(c.blocks, block{rows: c.rows})
		c.rows = nil
	}
}

// finish closes what is still open at the end of the document.
func (c *converter) finish() {
	c.a.flush(c.at)
	if p := c.cur; p != nil {
		c.cur = nil
		if p.format.intbl || p.format.itap > 0 {
			c.cell = append(c.cell, p)
		} else {
			c.endTable()
			c.blocks = append(c.blocks, block{p: p})
		}
	}
	c.endTable()
	for n := len(c.blocks); n > 0 && c.blocks[n-1].p != nil && len(c.blocks[n-1].p.in) == 0; n-- {
		c.blocks = c.blocks[:n-1]
	}
}

// close ends the innermost group.
func (c *converter) close() {
	if c.st.dest != destBody {
		// Text of another destination is complete only now.
		c.a.flush(c.at)
	}
	if c.st.dest == destStyles && len(c.styleName) > 0 {
		c.endStyle()
	}
	ended := c.st
	c.st, c.stack = c.stack[len(c.stack)-1], c.stack[:len(c.stack)-1]
	switch ended.opens {
	case opensPicture:
		c.endPicture()
	case opensObject:
		c.a.flush(c.at)
		if ended.base == destBody && c.nodes == ended.mark {
			c.attachment()
		}
	case opensShape:
		if n := len(c.shapes); n > 0 {
			c.shapes = c.shapes[:n-1]
		}
	}
}

func (c *converter) pictureRoom() int {
	return min(c.opts.limits.MaxPictureBytes, c.opts.limits.MaxTotalPictureBytes-c.pictureBytes)
}

func (c *converter) endPicture() {
	p := c.pict
	c.pict = nil
	if p == nil {
		return
	}
	img, ok := p.finish(&c.defects)
	if !ok {
		return
	}
	img.ContentID = contentID(len(c.images))
	c.a.flush(c.at)
	n := len(c.images)
	c.pictureBytes += len(img.Data)
	c.images = append(c.images, img)
	c.addInline(inline{kind: inImage, f: c.st.f, link: c.st.link, n: n})
}
