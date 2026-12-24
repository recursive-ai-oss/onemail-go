package display

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onehtml/css"
	"recursiveai.org/go/onemail/item"
)

// LinkStyle says how [Text] writes the address of a link.
type LinkStyle uint8

// The styles.
const (
	// LinkWhenDiffers writes "text <address>", unless the text already is the
	// address. It is the default.
	LinkWhenDiffers LinkStyle = iota
	// LinkTextOnly writes the text alone.
	LinkTextOnly
	// LinkFootnotes writes "text [1]" and the addresses after the text.
	LinkFootnotes
)

// ImageStyle says how [Text] writes an image.
type ImageStyle uint8

// The styles. Images without alternative text and images no larger than 2 by 2
// pixels are always left out.
const (
	// ImageBracketed writes "[alt]". It is the default.
	ImageBracketed ImageStyle = iota
	// ImageAlt writes the alternative text alone.
	ImageAlt
	// ImageNone writes nothing.
	ImageNone
)

type textOptions struct {
	width     int
	separator string
	links     LinkStyle
	images    ImageStyle
	maxInput  int
	maxOutput int

	ignoreSheets                    bool
	maxNesting, maxCells, maxSpaces int
}

// TextOption sets how [Text] works.
type TextOption func(*textOptions)

// WithLineWidth wraps lines at spaces so that they are at most n characters, quote
// marks and indents included. Preformatted text and words longer than a line
// are not split. By default lines are not wrapped.
func WithLineWidth(n int) TextOption { return func(o *textOptions) { o.width = n } }

// WithCellSeparator is written between the cells of a table row; " | " by default.
func WithCellSeparator(s string) TextOption { return func(o *textOptions) { o.separator = s } }

// WithLinkStyle sets how links are written.
func WithLinkStyle(s LinkStyle) TextOption { return func(o *textOptions) { o.links = s } }

// WithImageStyle sets how images are written.
func WithImageStyle(s ImageStyle) TextOption { return func(o *textOptions) { o.images = s } }

// WithTextLimits sets the most bytes of HTML read (MaxInput) and of text
// written (MaxOutput). The other fields are not used. Zero keeps the default
// of 16 MiB and a negative value removes the limit.
func WithTextLimits(l Limits) TextOption {
	return func(o *textOptions) { o.maxInput, o.maxOutput = l.MaxInput, l.MaxOutput }
}

// IgnoreStyleSheets leaves the document's style sheets unread, so that only the
// hidden attribute and style attributes hide an element.
func IgnoreStyleSheets() TextOption { return func(o *textOptions) { o.ignoreSheets = true } }

// WithMaxNesting sets how many levels of quotation, and of list indent, add a
// prefix; deeper ones add none. Zero keeps the default of 32 and a negative
// value removes the limit.
func WithMaxNesting(n int) TextOption { return func(o *textOptions) { o.maxNesting = n } }

// WithMaxTableCells sets the most table cells written; later ones are left out.
// Zero keeps the default of 100,000 and a negative value removes the limit.
func WithMaxTableCells(n int) TextOption { return func(o *textOptions) { o.maxCells = n } }

// WithMaxWhitespaceRun sets the longest run of spaces and tabs written. Zero keeps
// the default of 256 and a negative value removes the limit.
func WithMaxWhitespaceRun(n int) TextOption { return func(o *textOptions) { o.maxSpaces = n } }

const (
	maxTextCSS       = 1_000_000 // bytes of different style sheets and attributes read
	maxTextAttrs     = 64 << 20  // bytes of attributes read, copies included
	maxTextPrefixes  = 32        // quote and list levels that add a prefix, by default
	maxTableCells    = 100_000
	maxWhitespaceRun = 256
)

// PlainText is the text of an HTML document.
type PlainText struct {
	// Text has LF line ends and none at the end.
	Text string
	// Truncated reports that a limit left content out.
	Truncated bool
	// Defects says which limits were reached, each once, without positions.
	Defects []item.Defect
}

// Text converts HTML to readable plain text: paragraphs, lists, quotations,
// tables and links, without what a screen would not show. It reads hidden
// elements from the hidden attribute, style attributes and the simple rules of
// the document's style sheets (a type, a class or an ID), not from the whole
// cascade; white-space is read the same way. It accepts any input; the same input and options give the same text.
//
// Work is bounded by bytes as well as by [WithTextLimits]: at most 1,000,000 bytes
// of different styles are read, and at most 64 MiB of attributes (or the output
// limit, when that is larger), the copies a parser makes of unclosed formatting
// elements included. Either limit sets [PlainText.Truncated]. In the address of
// a link, characters that a reader would not see, such as direction overrides,
// are percent-encoded.
func Text(html string, opts ...TextOption) PlainText {
	o := textOptions{separator: " | "}
	for _, f := range opts {
		f(&o)
	}
	limits := Limits{MaxInput: o.maxInput, MaxOutput: o.maxOutput}
	if limits.MaxInput == 0 {
		limits.MaxInput = 16 << 20
	}
	if limits.MaxOutput == 0 {
		limits.MaxOutput = 16 << 20
	}
	limits = limits.withDefaults()
	for v, def := range map[*int]int{&o.maxNesting: maxTextPrefixes, &o.maxCells: maxTableCells, &o.maxSpaces: maxWhitespaceRun} {
		switch {
		case *v == 0:
			*v = def
		case *v < 0:
			*v = math.MaxInt
		}
	}
	w := &textWriter{o: &o, max: limits.MaxOutput, css: maxTextCSS, attrs: max(maxTextAttrs, limits.MaxOutput),
		styles: map[string]textStyle{}, classes: map[[2]string]textStyle{}}
	if len(html) > limits.MaxInput {
		n := limits.MaxInput
		for n > 0 && !utf8.RuneStart(html[n]) {
			n--
		}
		html = html[:n]
		w.limit(DefectInputTruncated)
	}
	doc, cut := parse(strings.ToValidUTF8(html, "\uFFFD"), 256)
	if cut {
		w.limit(DefectHTMLLimit)
	}
	if doc != nil {
		if !o.ignoreSheets {
			w.sheet = w.sheetRules(doc.Root())
		}
		w.walk(doc.Root())
		if len(w.notes) > 0 {
			w.lineBreak(2)
			for i, u := range w.notes {
				if w.out.Len()+w.line.Len() >= w.max {
					w.limit(DefectOutputTruncated)
					break
				}
				w.lineBreak(1)
				w.word("[" + strconv.Itoa(i+1) + "] " + u)
			}
		}
		w.finishLine()
	}
	out := strings.TrimRight(w.out.String(), "\n ")
	// The last word or line written may have passed the limit.
	if len(out) > w.max {
		n := w.max
		for n > 0 && !utf8.RuneStart(out[n]) {
			n--
		}
		out = strings.Clone(strings.TrimRight(out[:n], "\n "))
		w.limit(DefectOutputTruncated)
	}
	return PlainText{out, w.truncated, w.defects}
}

// textWriter lays out text: line breaks and spaces are kept pending until there
// is something to put after them.
type textWriter struct {
	o         *textOptions
	out       strings.Builder
	max       int
	truncated bool
	defects   []item.Defect

	line   strings.Builder // the current line without its prefix
	prefix string          // its prefix
	next   string          // the prefix of the lines it wraps to
	open   bool            // a line has been started
	breaks int             // line ends wanted before the next text
	space  bool            // a space wanted before the next text
	cell   bool            // a cell separator wanted before the next text
	pre    bool            // the current line must not be wrapped

	quotes  int
	indents []string
	marker  string // of a list item, for its first line

	link    *strings.Builder // the text of the link being written
	notes   []string
	cells   int
	sheet   map[string]textStyle
	rowUsed bool

	// What is left of the byte budgets, and what has been worked out once for
	// attribute values that the parser may have copied to many elements.
	css, attrs int
	styles     map[string]textStyle
	classes    map[[2]string]textStyle // by element name and class attribute
}

type textStyle struct {
	hidden     bool
	whiteSpace string
}

// limit records that content was left out.
func (w *textWriter) limit(code item.Code) {
	w.truncated = true
	addDefect(&w.defects, code)
}

func (w *textWriter) prefixNow(marker string) string {
	if w.quotes > w.o.maxNesting || len(w.indents) > w.o.maxNesting {
		addDefect(&w.defects, DefectNestingTooDeep)
	}
	p := strings.Repeat("> ", min(w.quotes, w.o.maxNesting))
	n := min(len(w.indents), w.o.maxNesting)
	for i, s := range w.indents[:n] {
		if marker != "" && i == n-1 {
			s = marker
		}
		p += s
	}
	return p
}

func (w *textWriter) lineBreak(n int) { w.breaks = max(w.breaks, n) }

func (w *textWriter) finishLine() {
	if !w.open {
		return
	}
	text := w.line.String()
	w.line.Reset()
	prefix := w.prefix
	if w.o.width > 0 && !w.pre {
		room := max(w.o.width-utf8.RuneCountInString(prefix), 1)
		for longer(text, room) {
			cut := wrapAt(text, room, false)
			if cut >= len(text) {
				break
			}
			// A prefix wider than the line puts every word on its own.
			if w.out.Len() >= w.max {
				w.open = false
				w.limit(DefectOutputTruncated)
				return
			}
			w.out.WriteString(strings.TrimRight(prefix+text[:cut], " ") + "\n")
			text = text[cut:]
			prefix = w.next
		}
	}
	w.out.WriteString(strings.TrimRight(prefix+text, " ") + "\n")
}

// start makes the line ready for text.
func (w *textWriter) start() bool {
	if w.out.Len()+w.line.Len() >= w.max {
		w.limit(DefectOutputTruncated)
		return false
	}
	if !w.open || w.breaks > 0 {
		if w.open {
			w.finishLine()
			blank := strings.TrimRight(w.prefixNow(""), " ")
			// A blank line between two depths of quotation has the shallower.
			if old := strings.Count(w.prefix, ">"); old < strings.Count(blank, ">") {
				blank = strings.TrimRight(strings.Repeat("> ", old), " ")
			}
			for range min(w.breaks, 3) - 1 {
				w.out.WriteString(blank + "\n")
			}
		}
		w.open, w.breaks, w.space, w.cell, w.pre = true, 0, false, false, false
		// A list marker is not repeated on wrapped lines.
		w.prefix, w.next = w.prefixNow(w.marker), w.prefixNow("")
		w.marker = ""
		return true
	}
	switch {
	case w.cell:
		w.line.WriteString(w.o.separator)
	case w.space && w.line.Len() > 0:
		w.line.WriteByte(' ')
	}
	w.space, w.cell = false, false
	return true
}

// word writes text that holds no collapsible white space.
func (w *textWriter) word(s string) {
	if !w.start() {
		return
	}
	w.line.WriteString(s)
	if w.link != nil && w.link.Len() < maxURL {
		w.link.WriteString(s)
	}
}

func invisible(r rune) bool {
	return r == 0xAD || r >= 0x200B && r <= 0x200F || r >= 0x202A && r <= 0x202E ||
		r >= 0x2060 && r <= 0x2069 || r == 0xFEFF
}

func clean(r rune) rune {
	switch {
	case r == 0xA0:
		return ' '
	case invisible(r), unicode.IsControl(r) && r != '\t':
		return -1
	}
	return r
}

// text writes a text node. keepLines and keepSpaces follow the white-space
// property.
func (w *textWriter) text(s string, keepLines, keepSpaces bool) {
	if keepSpaces {
		first := true
		for l := range strings.SplitSeq(s, "\n") {
			if !first {
				if w.breaks == 0 && !w.open {
					w.start()
				}
				w.newline()
			}
			first = false
			if l = strings.Map(clean, l); l != "" {
				w.word(w.boundSpaces(l))
				w.pre = true
			}
		}
		return
	}
	for s != "" {
		i := strings.IndexAny(s, " \t\r\n\f")
		if i != 0 {
			if i < 0 {
				i = len(s)
			}
			word := strings.Map(clean, s[:i])
			// A non-breaking space at the start of a line shows nothing.
			if !w.open || w.breaks > 0 || w.line.Len() == 0 {
				word = strings.TrimLeft(word, " ")
			}
			if word != "" {
				w.word(w.boundSpaces(word))
			}
			s = s[i:]
			continue
		}
		if keepLines && s[0] == '\n' {
			w.newline()
		} else {
			w.space = true
			if w.link != nil && w.link.Len() > 0 && w.link.Len() < maxURL {
				w.link.WriteByte(' ')
			}
		}
		s = s[1:]
	}
}

// newline ends a line that is kept as written, empty or not.
func (w *textWriter) newline() {
	if w.breaks > 0 || w.open {
		w.breaks = min(w.breaks+1, 3)
	}
	w.space = false
}

func (w *textWriter) boundSpaces(s string) string {
	if len(s) <= w.o.maxSpaces {
		return s
	}
	var b strings.Builder
	run := 0
	for _, r := range s {
		if r == ' ' || r == '\t' {
			if run++; run > w.o.maxSpaces {
				addDefect(&w.defects, DefectWhitespaceBounded)
				continue
			}
		} else {
			run = 0
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	textSkipped = set(`head script noscript style template title input select option textarea object iframe embed
		audio video canvas map area`)
	textParagraphs = set(`p h1 h2 h3 h4 h5 h6 blockquote pre hr figure fieldset address`)
	textBlocks     = set(`div section article li tr header footer nav aside main figcaption caption dt dd center form
		details summary listing xmp plaintext body html menu dir ul ol table thead tbody tfoot dl`)
)

// textFrame is a node to visit, or with leave the end of an element.
type textFrame struct {
	node                  onehtml.Node
	leave                 func()
	keepLines, keepSpaces bool
}

// hiddenDeclarations reports whether declarations hide their element, and the
// white-space they set.
func hiddenDeclarations(style string) (hidden bool, whiteSpace string) {
	if len(style) > maxStyleAttribute {
		return false, ""
	}
	tree, err := css.ParseBlockContents(style, cssOptions()...)
	if err != nil {
		return false, ""
	}
	for d := range tree.Nodes() {
		if d.Kind() != css.NodeDeclaration {
			continue
		}
		v := asciiLower(strings.TrimSpace(d.ValueText()))
		switch asciiLower(d.Name()) {
		case "display":
			hidden = hidden || v == "none"
		case "visibility":
			hidden = hidden || v == "hidden" || v == "collapse"
		case "mso-hide":
			hidden = hidden || v == "all"
		case "white-space":
			whiteSpace = v
		}
	}
	return hidden, whiteSpace
}

// styleOf is hiddenDeclarations for a style attribute, read once for each
// different value and within the CSS budget.
func (w *textWriter) styleOf(style string) textStyle {
	if s, ok := w.styles[style]; ok || len(style) > maxStyleAttribute {
		return s
	}
	var s textStyle
	if len(style) > w.css {
		w.limit(DefectHTMLLimit)
	} else {
		w.css -= len(style)
		s.hidden, s.whiteSpace = hiddenDeclarations(style)
	}
	w.styles[style] = s
	return s
}

// sheetRules collects what style sheets say about hiding and white space for
// selectors of one type, class or ID, those inside "@media screen" included.
func (w *textWriter) sheetRules(root onehtml.Node) map[string]textStyle {
	rules := map[string]textStyle{}
	add := func(rule css.Node) {
		if rule.Kind() != css.NodeQualifiedRule {
			return
		}
		var read textStyle
		for d := range rule.Children() {
			if d.Kind() == css.NodeDeclaration {
				h, ws := hiddenDeclarations(d.Raw())
				read.merge(textStyle{h, ws})
			}
		}
		if read == (textStyle{}) {
			return
		}
		for _, p := range rule.Prelude().Split() {
			if p = p.Trim(); p.Len() <= 3 {
				key := p.String()
				s := rules[key]
				s.merge(read)
				rules[key] = s
			}
		}
	}
	for n := range root.Descendants() {
		if n.Kind() != onehtml.ElementNode || n.Name() != "style" {
			continue
		}
		text, ok := styleSheet(n)
		if !ok {
			continue
		}
		if len(text) > w.css {
			w.limit(DefectHTMLLimit)
			continue
		}
		w.css -= len(text)
		tree, err := css.ParseStylesheet(text, cssOptions()...)
		if err != nil {
			continue
		}
		for rule := range tree.Nodes() {
			if rule.Kind() == css.NodeAtRule && asciiLower(rule.Name()) == "media" && forScreen(rule.Prelude().String()) {
				for inner := range rule.Children() {
					add(inner)
				}
				continue
			}
			add(rule)
		}
	}
	return rules
}

// forScreen reports whether a media query list applies to any screen. Queries
// with conditions are not evaluated, as there is no screen to measure.
func forScreen(queries string) bool {
	for q := range strings.SplitSeq(asciiLower(queries), ",") {
		switch strings.TrimPrefix(strings.TrimSpace(q), "only ") {
		case "screen", "all":
			return true
		}
	}
	return false
}

// merge adds what a later or more specific rule says.
func (s *textStyle) merge(t textStyle) {
	s.hidden = s.hidden || t.hidden
	if t.whiteSpace != "" {
		s.whiteSpace = t.whiteSpace
	}
}

// sheetStyle returns what the style sheets say about an element.
func (w *textWriter) sheetStyle(n onehtml.Node, name string) textStyle {
	if len(w.sheet) == 0 {
		return textStyle{}
	}
	s := w.sheet[name]
	if class, ok := n.Get("class"); ok {
		key := [2]string{name, class}
		found, ok := w.classes[key]
		if !ok {
			i := 0
			for c := range strings.FieldsSeq(class) {
				if i++; i > 32 {
					break
				}
				found.merge(w.sheet["."+c])
				found.merge(w.sheet[name+"."+c])
			}
			w.classes[key] = found
		}
		s.merge(found)
	}
	if id := n.ID(); id != "" {
		s.merge(w.sheet["#"+id])
		s.merge(w.sheet[name+"#"+id])
	}
	return s
}

// read takes an element's attributes from the budget. Each one is charged a
// byte more than it holds, so that many empty ones count too.
func (w *textWriter) read(n onehtml.Node) bool {
	for a := range n.Attrs() {
		if w.attrs -= len(a.Name()) + len(a.Value()) + 1; w.attrs < 0 {
			w.limit(DefectHTMLLimit)
			return false
		}
	}
	return true
}

func (w *textWriter) walk(root onehtml.Node) {
	var stack []textFrame
	push := func(n onehtml.Node, keepLines, keepSpaces bool) {
		for c := n.LastChild(); c.Valid(); c = c.PrevSibling() {
			stack = append(stack, textFrame{node: c, keepLines: keepLines, keepSpaces: keepSpaces})
		}
	}
	push(root, false, false)
	lists := 0
	var numbers []int // of the open lists; -1 for an unnumbered one
	for len(stack) > 0 && !(w.truncated && w.out.Len()+w.line.Len() >= w.max) {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.leave != nil {
			f.leave()
			continue
		}
		n := f.node
		if n.Kind() == onehtml.TextNode {
			w.text(n.Data(), f.keepLines, f.keepSpaces)
			continue
		}
		if n.Kind() != onehtml.ElementNode || n.Namespace() != onehtml.HTML {
			continue
		}
		if !w.read(n) {
			break
		}
		name := n.Name()
		if textSkipped[name] || n.Has("hidden") {
			continue
		}
		sheet := w.sheetStyle(n, name)
		if sheet.hidden {
			continue
		}
		keepLines, keepSpaces := f.keepLines, f.keepSpaces
		if name == "pre" || name == "listing" || name == "xmp" || name == "plaintext" {
			keepLines, keepSpaces = true, true
		}
		if style, ok := n.Get("style"); ok {
			read := w.styleOf(style)
			if read.hidden {
				continue
			}
			sheet.merge(read)
		}
		switch sheet.whiteSpace {
		case "pre", "pre-wrap", "break-spaces":
			keepLines, keepSpaces = true, true
		case "pre-line":
			keepLines, keepSpaces = true, false
		}
		var leave []func()
		block := 0
		switch {
		case textParagraphs[name]:
			block = 2
		case (name == "ul" || name == "ol" || name == "table" || name == "menu" || name == "dir") && lists == 0:
			block = 2
		case textBlocks[name]:
			block = 1
		}
		if block > 0 {
			w.lineBreak(block)
			leave = append(leave, func() { w.lineBreak(block) })
		}
		if name == "blockquote" || strings.EqualFold(attribute(n, "type"), "cite") {
			w.lineBreak(1)
			w.quotes++
			leave = append(leave, func() { w.quotes--; w.lineBreak(1) })
		}
		switch name {
		case "br":
			if w.open {
				w.breaks = min(w.breaks+1, 3)
			}
		case "ul", "ol", "menu", "dir", "table":
			lists++
			leave = append(leave, func() { lists-- })
			if name == "table" {
				break
			}
			number := -1
			if name == "ol" {
				number = listNumber(attribute(n, "start"), 1)
			}
			numbers = append(numbers, number)
			leave = append(leave, func() { numbers = numbers[:len(numbers)-1] })
		case "li":
			marker := "* "
			if k := len(numbers) - 1; k >= 0 && numbers[k] >= 0 {
				numbers[k] = listNumber(attribute(n, "value"), numbers[k])
				marker = strconv.Itoa(numbers[k]) + ". "
				numbers[k]++
			}
			w.indents = append(w.indents, strings.Repeat(" ", len(marker)))
			w.marker = marker
			leave = append(leave, func() { w.indents, w.marker = w.indents[:len(w.indents)-1], "" })
		case "dd":
			w.indents = append(w.indents, "    ")
			leave = append(leave, func() { w.indents = w.indents[:len(w.indents)-1] })
		case "tr":
			used := w.rowUsed
			w.rowUsed = false
			leave = append(leave, func() { w.rowUsed = used })
		case "td", "th":
			if w.cells++; w.cells > w.o.maxCells {
				w.limit(DefectTableTooLarge)
				continue
			}
			// A cell that starts its own line needs no separator.
			w.cell = w.rowUsed && w.breaks == 0
			w.rowUsed = true
			leave = append(leave, func() { w.cell = false })
		case "img":
			w.image(n)
		case "a":
			if after := w.anchor(n); after != nil {
				leave = append(leave, after)
			}
		}
		if len(leave) > 0 {
			stack = append(stack, textFrame{leave: func() {
				for i := len(leave) - 1; i >= 0; i-- {
					leave[i]()
				}
			}})
		}
		push(n, keepLines, keepSpaces)
	}
}

func attribute(n onehtml.Node, name string) string {
	v, _ := n.Get(name)
	return v
}

func listNumber(v string, otherwise int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 && n < 1_000_000_000 {
		return n
	}
	return otherwise
}

func (w *textWriter) image(n onehtml.Node) {
	alt := strings.Join(strings.Fields(strings.Map(clean, attribute(n, "alt"))), " ")
	tiny := func(v string) bool {
		f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
		return err == nil && f <= 2
	}
	if alt == "" || w.o.images == ImageNone || tiny(attribute(n, "width")) && tiny(attribute(n, "height")) {
		return
	}
	if w.o.images == ImageBracketed {
		alt = "[" + alt + "]"
	}
	w.word(w.boundSpaces(alt))
}

// anchor starts a link and returns what writes its address after the text.
func (w *textWriter) anchor(n onehtml.Node) func() {
	u, form := classify(attribute(n, "href"))
	if w.o.links == LinkTextOnly || w.link != nil ||
		form != urlRemote && form != urlMail && form != urlRelative && form != urlBad {
		return nil
	}
	if form == urlBad {
		// Schemes that are not for showing are left out, others are kept.
		u = strings.TrimSpace(attribute(n, "href"))
		switch schemeOf(u) {
		case "", "javascript", "vbscript", "data", "cid", "file", "http", "https":
			return nil
		}
		if strings.IndexFunc(u, unwritable) >= 0 {
			return nil
		}
	}
	if len(u) > maxURL {
		return nil
	}
	text := &strings.Builder{}
	w.link = text
	return func() {
		w.link = nil
		shown := strings.TrimSpace(text.String())
		if comparable(shown) == comparable(u) {
			return
		}
		u := showURL(u)
		if shown == "" {
			w.word("<" + u + ">")
			return
		}
		w.space = true
		if w.o.links == LinkFootnotes {
			w.notes = append(w.notes, u)
			w.word("[" + strconv.Itoa(len(w.notes)) + "]")
			return
		}
		w.word("<" + u + ">")
	}
}

// comparable strips what two ways of writing an address may differ in.
func comparable(u string) string {
	u = asciiLower(u)
	for _, p := range []string{"https://", "http://", "mailto:", "tel:", "www."} {
		u = strings.TrimPrefix(u, p)
	}
	return strings.TrimSuffix(u, "/")
}
