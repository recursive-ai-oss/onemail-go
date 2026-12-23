package display

import "bytes"

// Sanitize must give markup that a browser reads back as the tree that was
// judged. [stabilize] shows that by parsing the output again, twice. Most
// messages have a shape for which the answer is known without parsing, and
// settled recognises it, so that they are parsed once.
//
// It reads what assemble is about to put together: css inside the style
// element and body inside the two divs of the box. It accepts only when all of
// the following hold, and then the HTML parser, with or without a doctype,
// inserts every start tag as a child of the element open at that point, closes
// exactly that element at every end tag, and keeps every character where it
// is written (HTML, "Tree construction"):
//
//   - The style sheet has no "<", which could end the style element, and no CR
//     or NUL, which the parser rewrites. The wrapper around body is fixed, and
//     every message class is prefixed, so neither can be taken for the box.
//   - Every element is one of keptElements. None of them is foreign, raw text,
//     a form control, a template or a select, and every one that is not void
//     has its own end tag, properly nested. So no formatting element is ever
//     left to be reconstructed or adopted.
//   - Nothing that closes a paragraph (a block, a list item, a table, hr) is
//     inside a p. That includes table, which closes p only without quirks.
//   - No heading is a child of a heading. No li is inside an li without a list
//     or table between, and no dd or dt inside a dd or dt likewise. No a is
//     inside an a. There is no rt or rp, which imply end tags.
//   - Every li, dd and dt has a wall around it inside the box, an element of
//     wallElements, so no search for an open item goes on into the page that
//     holds the output and closes one there.
//   - table holds only caption, colgroup, thead, tbody and tfoot; those three
//     row groups hold only tr, tr only td and th, and colgroup only col. Their
//     own text is spaces, tabs and line feeds, so nothing is fostered out and
//     no element is implied. The table parts appear nowhere else.
//   - A pre does not begin with exactly one line feed, which would be lost.
//   - The nesting and the size are far below every limit of the second parse.
//
// Anything else, sound or not, takes the full path.
func settled(css, body []byte) bool {
	if len(css)+len(body) > 4<<20 || bytes.IndexByte(css, '<') >= 0 ||
		bytes.IndexByte(css, '\r') >= 0 || bytes.IndexByte(css, 0) >= 0 {
		return false
	}
	var buf [32]openElement
	open := append(buf[:0], openElement{}) // the inner div of the box
	for i := 0; i < len(body); {
		parent := open[len(open)-1]
		if body[i] != '<' {
			end := bytes.IndexByte(body[i:], '<')
			if end < 0 {
				end = len(body) - i
			}
			if parent.holds != flow && len(bytes.Trim(body[i:i+end], " \t\n")) != 0 {
				return false
			}
			i += end
			continue
		}
		i++
		closing := i < len(body) && body[i] == '/'
		if closing {
			i++
		}
		start := i
		for i < len(body) && body[i] != ' ' && body[i] != '>' {
			i++
		}
		name := body[start:i]
		// A quoted value holds no quote, since it is escaped.
		for i < len(body) && body[i] != '>' {
			if body[i] == '"' {
				q := bytes.IndexByte(body[i+1:], '"')
				if q < 0 {
					return false
				}
				i += q + 1
			}
			i++
		}
		if i == len(body) {
			return false
		}
		i++
		if closing {
			if len(open) == 1 || string(name) != parent.name {
				return false
			}
			if parent.name == "pre" {
				// The end tag follows, so there is a byte after the first.
				if at := parent.content; body[at] == '\n' && body[at+1] != '\n' {
					return false
				}
			}
			open = open[:len(open)-1]
			continue
		}
		child, ok := parent.child(string(name))
		if !ok || len(open) > 500 {
			return false
		}
		if child.name != "" {
			child.content = i
			open = append(open, child)
		}
	}
	return len(open) == 1
}

// What an open element may hold.
const (
	flow     = iota // text and anything that is not part of a table
	tableOf         // caption, colgroup and row groups
	rowsOf          // tr
	cellsOf         // td and th
	columnOf        // col
)

// openElement is an element of the output that has not been closed, with what
// its ancestors forbid inside it.
type openElement struct {
	name    string
	content int // where its content starts
	holds   uint8
	heading bool
	inP     bool
	inA     bool
	inLi    bool // an li would close an open li
	inDD    bool // a dd or dt would close an open one
	walled  bool // no search for an open item goes past here
}

// child reports whether an element of this name is inserted as a child of p and
// nothing else happens, and returns it as an open element; the name of a void
// element is empty.
func (p openElement) child(name string) (openElement, bool) {
	c := openElement{inP: p.inP, inA: p.inA, inLi: p.inLi, inDD: p.inDD, walled: p.walled || wallElements[name]}
	var in uint8 = flow // what the parent has to hold
	block, void, ok := false, false, true
	switch name {
	case "br", "img", "wbr", "source":
		void = true
	case "hr":
		void, block = true, true
	case "col":
		void, in = true, columnOf
	case "caption":
		in = tableOf
	case "colgroup":
		in, c.holds = tableOf, columnOf
	case "thead", "tbody", "tfoot":
		in, c.holds = tableOf, rowsOf
	case "tr":
		in, c.holds = rowsOf, cellsOf
	case "td", "th":
		in = cellsOf
	case "table":
		c.holds, block = tableOf, true
		c.inLi, c.inDD = false, false
	case "a":
		ok, c.inA = !p.inA, true
	case "p":
		block, c.inP = true, true
	case "li":
		ok, block, c.inLi = !p.inLi, true, true
	case "dd", "dt":
		ok, block, c.inDD = !p.inDD, true, true
	case "ul", "ol":
		block = true
		c.inLi, c.inDD = false, false
	case "dl":
		block, c.inDD = true, false
	case "h1", "h2", "h3", "h4", "h5", "h6":
		ok, block, c.heading = !p.heading, true, true
	case "address", "article", "aside", "blockquote", "center", "details", "div", "figcaption",
		"figure", "footer", "header", "main", "nav", "pre", "section", "summary":
		block = true
	case "abbr", "acronym", "b", "bdi", "bdo", "big", "cite", "code", "del", "dfn", "em", "font",
		"i", "ins", "kbd", "mark", "picture", "q", "ruby", "s", "samp", "small", "span", "strike",
		"strong", "sub", "sup", "time", "tt", "u", "var":
	default:
		ok = false
	}
	if !void {
		c.name = elementNames[name]
	}
	return c, ok && in == p.holds && !(block && p.inP) && (p.walled || !itemElement(name))
}

// elementNames gives a kept element's name as a string that does not share
// memory with the output.
var elementNames = func() map[string]string {
	m := make(map[string]string, len(keptElements))
	for name := range keptElements {
		m[name] = name
	}
	return m
}()
