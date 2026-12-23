package display

import (
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onehtml"
)

// The names of the message's box: the outer div clips, the inner one stands for
// the body element and every style rule of the message is confined to it.
const (
	boxClass   = "omx-box"
	scopeClass = "omx"
	namePrefix = "om-"
	boxRule    = ".omx-box{display:block;position:relative;overflow:hidden;contain:paint;isolation:isolate}"
)

// Sanitize rewrites the HTML of a message body so that it can be shown in a
// page. See the package documentation for what the output promises. It accepts
// any input and always returns a result; with the same input and options the
// result is the same.
//
// By default remote content is blocked, links are kept and open in a new
// window, and references into the message ("cid:") are removed, as there is
// nothing to resolve them with.
func Sanitize(html string, opts ...Option) Result {
	o := newOptions(opts)
	s := &sanitizer{o: &o}
	s.run(html)
	return s.res
}

// sanitizer is the state of one Sanitize call.
type sanitizer struct {
	o    *options
	res  Result
	out  []byte // the body of the message
	css  []byte // the rules kept from style elements
	body []attr // attributes of the inner div

	// rubies and walls count the open ruby elements and the open elements that
	// no list item or term reaches past; bare records an item or term outside
	// them all.
	rubies, walls int
	bare          bool
	cssIn         int // CSS bytes read
	attrIn        int // attribute bytes read
	nodes         int
	inline        int // image bytes inlined
	stop          bool
}

type attr struct{ name, value string }

func (s *sanitizer) change(k ChangeKind, name string) {
	s.res.ChangeCount++
	if len(s.res.Changes) < s.o.limits.MaxReported {
		s.res.Changes = append(s.res.Changes, Change{k, name})
	}
}

func (s *sanitizer) limit(name string) {
	s.res.Truncated = true
	s.change(LimitReached, name)
}

func (s *sanitizer) run(html string) {
	if len(html) > s.o.limits.MaxInput {
		n := s.o.limits.MaxInput
		for n > 0 && !utf8.RuneStart(html[n]) {
			n--
		}
		html = html[:n]
		s.limit("input")
	}
	html = strings.ToValidUTF8(html, "\uFFFD")
	doc, cut := parse(html, s.o.limits.MaxDepth)
	if cut {
		s.limit("document structure")
	}
	if doc != nil {
		// The body is seldom longer than what it was made from.
		s.out = make([]byte, 0, min(len(html), s.o.limits.MaxOutput)+64)
		s.walk(doc.Root())
		if s.bare {
			s.out = walled(s.out)
		}
	}
	s.res.HTML = s.assemble()
	if settled(s.css, s.out) {
		return // it parses as written
	}
	stable, ok := stabilize(s.res.HTML)
	if !ok {
		// The markup will not settle, so only its words are given.
		s.limit("structure")
		s.css, s.body = nil, nil
		s.out = s.out[:0]
		if doc != nil {
			s.textOnly(doc.Root())
		}
		stable = s.assemble()
	}
	s.res.HTML = stable
}

// parse parses the input, and when it is past what the parser accepts, the
// longest prefix that can be found with a few tries. A nil document means that
// not even an empty prefix parsed.
func parse(html string, maxDepth int) (doc *onehtml.Document, cut bool) {
	try := func(n int) *onehtml.Document {
		for n > 0 && n < len(html) && !utf8.RuneStart(html[n]) {
			n--
		}
		depth := 4096
		if maxDepth < 1<<20 {
			depth = max(depth, maxDepth+64)
		}
		// Scripting on: noscript is then text, as in the browser that might
		// show a copy of it.
		d, err := onehtml.ParseBytes([]byte(html[:n]), onehtml.WithEncoding("utf-8"), onehtml.WithScripting(true),
			onehtml.WithLimits(onehtml.Limits{MaxInputBytes: -1, MaxDepth: depth, MaxErrors: 1}))
		if err != nil {
			return nil
		}
		return d
	}
	if d := try(len(html)); d != nil {
		return d, false
	}
	lo, hi := 0, len(html)
	for range 12 {
		mid := lo + (hi-lo)/2
		if d := try(mid); d != nil {
			doc, lo = d, mid
		} else {
			hi = mid
		}
	}
	if doc == nil {
		doc = try(0)
	}
	return doc, true
}

// assemble puts the kept rules and the body into the box.
func (s *sanitizer) assemble() string {
	var class, rest []byte // the inner div's attributes
	for _, a := range s.body {
		if a.name == "class" {
			class = appendAttrValue(append(class, ' '), a.value)
		} else {
			rest = appendAttr(rest, a.name, a.value)
		}
	}
	var b strings.Builder
	b.Grow(len(s.css) + len(class) + len(rest) + len(s.out) + 256)
	b.WriteString("<style>")
	b.WriteString(boxRule)
	// The rules hold no "<": see cssString.
	b.Write(s.css)
	b.WriteString(`</style><div class="` + boxClass + `"><div class="` + scopeClass)
	b.Write(class)
	b.WriteByte('"')
	b.Write(rest)
	b.WriteByte('>')
	b.Write(s.out)
	b.WriteString("</div></div>")
	return b.String()
}

// frame is a pending step of the walk: a node to visit, or an end tag to write.
type frame struct {
	node  onehtml.Node
	end   string
	depth int
}

func children(stack []frame, n onehtml.Node, depth int) []frame {
	for c := n.LastChild(); c.Valid(); c = c.PrevSibling() {
		stack = append(stack, frame{node: c, depth: depth})
	}
	return stack
}

// walk writes the tree. It keeps its own stack, so depth costs no recursion.
func (s *sanitizer) walk(root onehtml.Node) {
	stack := children(make([]frame, 0, 64), root, 0)
	preOpen := false
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.end != "" {
			s.out = append(append(append(s.out, "</"...), f.end...), '>')
			preOpen = false
			if f.end == "ruby" {
				s.rubies--
			}
			if wallElements[f.end] {
				s.walls--
			}
			continue
		}
		if s.stop {
			continue // only the end tags are still written
		}
		n := f.node
		switch n.Kind() {
		case onehtml.TextNode:
			if !s.count() {
				continue
			}
			text := n.Data()
			// The parser drops a newline that follows <pre>, so one is added.
			if preOpen && (strings.HasPrefix(text, "\n") || strings.HasPrefix(text, "\r")) {
				s.out = append(s.out, '\n')
			}
			preOpen = false
			mark := len(s.out)
			s.out = appendText(s.out, text)
			s.fits(mark)
		case onehtml.ElementNode:
			name := n.Name()
			if n.Namespace() != onehtml.HTML {
				s.drop(n, name)
				continue
			}
			switch name {
			case "html", "head":
				stack = children(stack, n, f.depth)
			case "body":
				s.bodyAttributes(n)
				stack = children(stack, n, f.depth)
			case "style":
				s.styleElement(n)
			default:
				if droppedElements[name] || name == "source" && !n.Parent().Is("picture") {
					s.drop(n, name)
					continue
				}
				if f.depth >= s.o.limits.MaxDepth {
					s.limit("depth")
					continue
				}
				if !keptElements[name] || strayAnnotation(name, s.rubies) {
					s.change(ElementUnwrapped, name)
					stack = children(stack, n, f.depth+1)
					continue
				}
				if !s.count() {
					continue
				}
				mark := len(s.out)
				s.startTag(n, name)
				if !s.fits(mark) {
					continue
				}
				preOpen = name == "pre"
				s.bare = s.bare || s.walls == 0 && itemElement(name)
				if !voidElements[name] {
					if name == "ruby" {
						s.rubies++
					}
					if wallElements[name] {
						s.walls++
					}
					stack = append(stack, frame{end: name})
					stack = children(stack, n, f.depth+1)
				}
			}
		}
	}
}

// fits takes back what was written after mark if it passed the output limit,
// and stops there.
func (s *sanitizer) fits(mark int) bool {
	if len(s.out) <= s.o.limits.MaxOutput {
		return true
	}
	s.out = s.out[:mark]
	s.limit("output")
	s.stop = true
	return false
}

// count takes one node from the budget, and the output written so far.
func (s *sanitizer) count() bool {
	s.nodes++
	switch {
	case s.nodes > s.o.limits.MaxNodes:
		s.limit("nodes")
	case len(s.out) > s.o.limits.MaxOutput:
		s.limit("output")
	default:
		return true
	}
	s.stop = true
	return false
}

// read takes attribute bytes from the budget. The parser copies formatting
// elements where markup is misnested, so what is read can be far larger than
// the input.
func (s *sanitizer) read(n int) bool {
	if s.stop {
		return false
	}
	if n > s.o.limits.MaxOutput-s.attrIn {
		s.limit("attributes")
		s.stop = true
		return false
	}
	s.attrIn += n
	return true
}

// textOnly writes the text of the document with no markup.
func (s *sanitizer) textOnly(root onehtml.Node) {
	stack := children(nil, root, 0)
	for len(stack) > 0 && len(s.out) <= s.o.limits.MaxOutput {
		n := stack[len(stack)-1].node
		stack = stack[:len(stack)-1]
		switch n.Kind() {
		case onehtml.TextNode:
			mark := len(s.out)
			if s.out = appendText(s.out, n.Data()); len(s.out) > s.o.limits.MaxOutput {
				s.out = s.out[:mark]
				return
			}
		case onehtml.ElementNode:
			if name := n.Name(); n.Namespace() == onehtml.HTML && !droppedElements[name] && name != "style" {
				stack = children(stack, n, 0)
			}
		}
	}
}

// drop leaves out an element and its content, and reports what it would have
// loaded.
func (s *sanitizer) drop(n onehtml.Node, name string) {
	s.change(ElementRemoved, name)
	stack := []onehtml.Node{n}
	for len(stack) > 0 && len(s.res.References) < s.o.limits.MaxReported {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e.Kind() != onehtml.ElementNode {
			continue
		}
		s.droppedReferences(e)
		for c := e.LastChild(); c.Valid(); c = c.PrevSibling() {
			stack = append(stack, c)
		}
	}
}

func (s *sanitizer) droppedReferences(e onehtml.Node) {
	tag := e.Name()
	add := func(name string, kind ResourceKind) {
		v, ok := e.Get(name)
		if !ok || !s.read(len(v)) {
			return
		}
		u, form := classify(v)
		if form == urlRemote {
			s.reference(u, kind, Removed, tag+" "+name)
		}
	}
	if e.Namespace() == onehtml.SVG {
		if tag == "image" || tag == "use" || tag == "feImage" {
			// Both href and xlink:href.
			for a := range e.Attrs() {
				if a.Name() == "href" && s.read(len(a.Value())) {
					if u, form := classify(a.Value()); form == urlRemote {
						s.reference(u, KindMedia, Removed, tag+" href")
					}
				}
			}
		}
		return
	}
	switch tag {
	case "link":
		rel, _ := e.Get("rel")
		if slices.ContainsFunc(strings.Fields(rel), func(w string) bool { return asciiLower(w) == "stylesheet" }) {
			add("href", KindStylesheet)
		}
	case "video":
		add("poster", KindImage)
		add("src", KindMedia)
	case "audio", "source", "track", "iframe", "embed", "bgsound", "frame":
		add("src", KindMedia)
	case "object":
		add("data", KindMedia)
	case "input":
		if t, _ := e.Get("type"); asciiLower(t) == "image" {
			add("src", KindMedia)
		}
	}
}

func (s *sanitizer) reference(u string, k ResourceKind, o Outcome, where string) {
	if len(s.res.References) < s.o.limits.MaxReported {
		s.res.References = append(s.res.References, RemoteReference{u, k, o, where})
	}
}

// appendText writes text escaped. Control characters and noncharacters are not
// written: they mean nothing to a reader, and an escape character can switch
// the character set of a page that is labelled wrongly.
func appendText(b []byte, t string) []byte { return appendEscaped(b, t, false) }

func appendAttrValue(b []byte, t string) []byte { return appendEscaped(b, t, true) }

func appendEscaped(b []byte, t string, inAttr bool) []byte {
	copied := 0 // t before this has been dealt with
	for i := 0; i < len(t); {
		// Printable ASCII is copied in runs.
		if c := t[i]; c >= 0x20 && c < 0x7F && c != '&' && c != '<' && c != '>' && (c != '"' || !inAttr) {
			i++
			continue
		}
		b = append(b, t[copied:i]...)
		r, size := utf8.DecodeRuneInString(t[i:])
		switch {
		case r == '&':
			b = append(b, "&amp;"...)
		case r == '<':
			b = append(b, "&lt;"...)
		case r == '>':
			b = append(b, "&gt;"...)
		case r == '"' && inAttr:
			b = append(b, "&quot;"...)
		case r == 0xA0:
			b = append(b, "&nbsp;"...)
		case r == '\t' || r == '\n':
			b = append(b, byte(r))
		case r == '\r':
			if i+1 >= len(t) || t[i+1] != '\n' {
				b = append(b, '\n')
			}
		case r == '\f':
			b = append(b, ' ')
		case unwritable(r):
		default:
			b = utf8.AppendRune(b, r)
		}
		i += size
		copied = i
	}
	return append(b, t[copied:]...)
}

func unwritable(r rune) bool {
	return r < 0x20 || r >= 0x7F && r <= 0x9F || r >= 0xFDD0 && r <= 0xFDEF || r&0xFFFE == 0xFFFE
}

func appendAttr(b []byte, name, value string) []byte {
	b = append(append(b, ' '), name...)
	b = append(b, '=', '"')
	b = appendAttrValue(b, value)
	return append(b, '"')
}

// stabilize parses the output and writes it again until it stops changing and
// every part of the message is inside its box, in a page with and without a
// doctype. A tree that does not survive being serialised and parsed again is
// what mutation attacks use: an end tag that loses its own start tag can close
// the box instead.
func stabilize(html string) (string, bool) {
	for range 4 {
		next, inside, ok := reserialize("<!DOCTYPE html>", html)
		if !ok {
			return "", false
		}
		if next == html && inside {
			if next, inside, ok = reserialize("", html); !ok {
				return "", false
			}
			if next == html && inside {
				return html, true
			}
		}
		html = next
	}
	return "", false
}

// The places a node of the sanitiser's output can be in.
const (
	atTop = iota // html, head and body
	inBox
	inMessage
)

// reserialize writes the parse of the sanitiser's own output, keeping only
// allowed elements and attribute names, with the box written around whatever
// was found. inside reports that the parse had everything in the box already.
func reserialize(doctype, html string) (out string, inside, ok bool) {
	src := append(append(make([]byte, 0, len(doctype)+len(html)), doctype...), html...)
	doc, err := onehtml.ParseBytes(src, onehtml.WithEncoding("utf-8"), onehtml.WithScripting(true),
		onehtml.WithLimits(onehtml.Limits{MaxInputBytes: -1, MaxAttributes: -1, MaxTotalAttributes: -1,
			MaxDepth: 1 << 16, MaxNodes: 1 << 23, MaxErrors: 1}))
	if err != nil {
		return "", false, false
	}
	style, styled := "", false
	var scope []byte
	b := make([]byte, 0, len(html))
	stack := children(make([]frame, 0, 64), doc.Root(), atTop)
	preOpen, boxes, scopes := false, 0, 0
	rubies, walls, bare := 0, 0, false
	inside = true
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.end != "" {
			b = append(append(append(b, "</"...), f.end...), '>')
			preOpen = false
			if f.end == "ruby" {
				rubies--
			}
			if wallElements[f.end] {
				walls--
			}
			continue
		}
		n := f.node
		switch n.Kind() {
		case onehtml.TextNode:
			t := n.Data()
			inside = inside && f.depth == inMessage
			if preOpen && strings.HasPrefix(t, "\n") {
				b = append(b, '\n')
			}
			preOpen = false
			b = appendText(b, t)
		case onehtml.ElementNode:
			name := n.Name()
			class := ""
			if name == "div" {
				class, _ = n.Get("class")
			}
			switch {
			case n.Namespace() != onehtml.HTML:
				return "", false, false
			case name == "html" || name == "head" || name == "body":
				stack = children(stack, n, atTop)
			case name == "style":
				css := n.TextContent()
				if strings.Contains(css, "<") || styled {
					return "", false, false
				}
				style, styled = css, true
			// The message's own class names are prefixed, so these two are
			// the box.
			case name == "div" && class == boxClass:
				boxes++
				inside = inside && f.depth == atTop
				stack = children(stack, n, inBox)
			case name == "div" && (class == scopeClass || strings.HasPrefix(class, scopeClass+" ")):
				scopes++
				inside = inside && f.depth == inBox
				if scope == nil {
					for a := range n.Attrs() {
						if v := a.Name(); v == "class" || v == "dir" || v == "lang" || v == "style" {
							scope = appendAttr(scope, v, a.Value())
						}
					}
				}
				stack = children(stack, n, inMessage)
			case strayAnnotation(name, rubies):
				stack = children(stack, n, f.depth)
			case keptElements[name]:
				inside = inside && f.depth == inMessage
				b = append(append(b, '<'), name...)
				for a := range n.Attrs() {
					if v := a.Name(); allowedAttribute(name, v) || v == "rel" || v == "target" || v == "referrerpolicy" {
						b = appendAttr(b, v, a.Value())
					}
				}
				b = append(b, '>')
				preOpen = name == "pre"
				bare = bare || walls == 0 && itemElement(name)
				if !voidElements[name] {
					if name == "ruby" {
						rubies++
					}
					if wallElements[name] {
						walls++
					}
					stack = append(stack, frame{end: name})
					stack = children(stack, n, inMessage)
				}
			default:
				return "", false, false
			}
		}
	}
	if bare {
		b = walled(b)
	}
	if scope == nil {
		scope = appendAttr(nil, "class", scopeClass)
	}
	boxed := make([]byte, 0, len(style)+len(scope)+len(b)+64)
	boxed = append(append(append(boxed, "<style>"...), style...), `</style><div class="`+boxClass+`"><div`...)
	boxed = append(append(append(boxed, scope...), '>'), b...)
	boxed = append(boxed, "</div></div>"...)
	// What has settled is not copied again.
	if string(boxed) == html {
		out = html
	} else {
		out = string(boxed)
	}
	return out, inside && boxes == 1 && scopes == 1, true
}

// An rt or rp start tag inside a ruby element of the host page closes open
// list items and paragraphs, so that their end tags, then stray, can close the
// host's own and take what follows out of the box. With a ruby element of the
// message around it, it is read the same with or without the host's.
func strayAnnotation(name string, rubies int) bool {
	return rubies == 0 && (name == "rt" || name == "rp")
}

// A start tag of li, dd or dt closes an open one of its kind, looking past div,
// p and address for it: past the box, to one of the host page. Any other of
// these elements, around it, ends the search.
func itemElement(name string) bool { return name == "li" || name == "dd" || name == "dt" }

// walled puts the message inside an element that ends that search and is not
// laid out.
func walled(body []byte) []byte {
	out := make([]byte, 0, len(body)+48)
	out = append(out, `<section style="display:contents">`...)
	return append(append(out, body...), "</section>"...)
}

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

var (
	keptElements = set(`a abbr acronym address article aside b bdi bdo big blockquote br caption center cite code col
		colgroup dd del details dfn div dl dt em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hr i img ins kbd
		li main mark nav ol p picture pre q rp rt ruby s samp section small source span strike strong sub summary sup
		table tbody td tfoot th thead time tr tt u ul var wbr`)
	droppedElements = set(`script noscript template iframe object embed applet frame frameset noframes noembed title
		xmp plaintext textarea select datalist audio video track canvas dialog meta link base basefont param bgsound
		keygen map area input svg math listing isindex portal fencedframe slot`)
	voidElements = set(`br col hr img source wbr`)
	// wallElements are the kept elements no search for an open item goes past.
	wallElements = set(`article aside blockquote caption center colgroup dd details dl dt figcaption figure
		footer h1 h2 h3 h4 h5 h6 header li main nav ol pre section summary table tbody td tfoot th thead tr ul`)
)

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if b[i] >= 'A' && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
