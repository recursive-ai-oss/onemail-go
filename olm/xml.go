package olm

// A small XML 1.0 reader. It exists because the files are hostile and large:
// text arrives in pieces so that limits apply before memory is taken, a document
// type declaration is skipped and never acted on, characters XML forbids are
// read rather than refused, and nothing recurses on nesting.

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onehtml/encoding"
)

var errMalformed = errors.New("olm: XML is not well-formed")

// maxName bounds element and attribute names, which the schemas keep short.
const maxName = 1024

// attrCost is the memory counted for an attribute or element besides its bytes.
const attrCost = 64

// xmlHandler receives the content of a document.
type xmlHandler interface {
	// start opens an element. truncated reports attributes cut by a limit.
	start(name string, attrs []Attr, truncated bool)
	// text adds character data to the open element.
	text(b []byte)
	// end closes the open element. It returns false to stop reading.
	end() bool
}

type xmlReader struct {
	br       *bufio.Reader
	h        xmlHandler
	maxDepth int // names are checked down to here
	maxText  int
	maxBytes int64
	// stack holds the names of the open elements down to maxDepth; deeper
	// ones are only counted, so hostile nesting takes no memory.
	stack []string
	depth int
	names map[string]string
	buf   []byte
	// ref holds what the last reference stood for.
	ref     [utf8.UTFMax]byte
	unknown bool // an undeclared entity was met
	utf16   bool
}

// newlines turns CR LF and lone CR into LF (XML 1.0 section 2.11).
type newlines struct {
	r  io.Reader
	cr bool
}

func (n *newlines) Read(p []byte) (int, error) {
	for {
		m, err := n.r.Read(p)
		// Without a CR, and with no LF left over from one, nothing changes.
		if m > 0 && (!n.cr || p[0] != '\n') && bytes.IndexByte(p[:m], '\r') < 0 {
			n.cr = false
			return m, err
		}
		out := 0
		for _, c := range p[:m] {
			switch {
			case c == '\r':
				p[out] = '\n'
				out++
			case c != '\n' || !n.cr:
				p[out] = c
				out++
			}
			n.cr = c == '\r'
		}
		if out > 0 || err != nil || m == 0 {
			return out, err
		}
	}
}

func decoded(r io.Reader, label string) (io.Reader, bool) {
	e, ok := encoding.Lookup(label)
	if !ok {
		return r, false
	}
	return e.NewDecoder().Reader(r), true
}

// readBuffers is what reading a document buffers in. An archive holds a file
// for each message, far smaller than the buffers, so they are used again.
type readBuffers struct {
	raw, br *bufio.Reader
	lines   newlines
	// names are element and attribute names already seen: the files of an
	// archive use the same ones.
	names map[string]string
}

var buffers = sync.Pool{New: func() any {
	return &readBuffers{raw: bufio.NewReaderSize(nil, 4096), br: bufio.NewReaderSize(nil, 32<<10), names: map[string]string{}}
}}

// release lets go of the input and puts the buffers back.
func (b *readBuffers) release() {
	b.raw.Reset(nil)
	b.br.Reset(nil)
	b.lines = newlines{}
	buffers.Put(b)
}

// parse reads one document, to the end of the input when it is well-formed. It
// returns errMalformed, the reader's own error, or nil.
func (x *xmlReader) parse(r io.Reader) error {
	b := buffers.Get().(*readBuffers)
	defer b.release()
	raw := b.raw
	raw.Reset(r)
	head, _ := raw.Peek(4)
	var src io.Reader = raw
	switch {
	case bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF}):
		raw.Discard(3)
	case bytes.HasPrefix(head, []byte{0xFF, 0xFE}):
		raw.Discard(2)
		src, x.utf16 = decoded(raw, "utf-16le")
	case bytes.HasPrefix(head, []byte{0xFE, 0xFF}):
		raw.Discard(2)
		src, x.utf16 = decoded(raw, "utf-16be")
	case bytes.HasPrefix(head, []byte{'<', 0}):
		src, x.utf16 = decoded(raw, "utf-16le")
	case bytes.HasPrefix(head, []byte{0, '<'}):
		src, x.utf16 = decoded(raw, "utf-16be")
	}
	b.lines = newlines{r: src}
	b.br.Reset(&b.lines)
	x.br = b.br
	x.names = b.names
	rooted := false
	for {
		c, err := x.br.ReadByte()
		if err == io.EOF {
			if !rooted || x.depth > 0 {
				return errMalformed
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case c == '<':
			stop, err := x.markup(&rooted)
			if stop || err != nil {
				return err
			}
		case x.depth == 0:
			if c != ' ' && c != '\t' && c != '\n' {
				return errMalformed
			}
		case c == '&':
			b, err := x.reference()
			if err != nil {
				return err
			}
			x.h.text(b)
		default:
			x.br.UnreadByte()
			if err := x.chars(); err != nil {
				return err
			}
		}
	}
}

// chars delivers the character data up to the next markup or reference.
func (x *xmlReader) chars() error {
	if _, err := x.br.Peek(1); err != nil {
		return err
	}
	b, _ := x.br.Peek(x.br.Buffered())
	n := bytes.IndexByte(b, '<')
	if n < 0 {
		n = len(b)
	}
	if a := bytes.IndexByte(b[:n], '&'); a >= 0 {
		n = a
	}
	x.h.text(b[:n])
	x.br.Discard(n)
	return nil
}

// byte reads one byte inside markup, where the end of input is an error.
func (x *xmlReader) byte() (byte, error) {
	c, err := x.br.ReadByte()
	if err == io.EOF {
		return 0, errMalformed
	}
	return c, err
}

// until consumes input through the delimiter, handing what comes before it to
// emit, which may be nil.
func (x *xmlReader) until(delim string, emit func([]byte)) error {
	for {
		if _, err := x.br.Peek(len(delim)); err != nil {
			if err == io.EOF {
				return errMalformed
			}
			return err
		}
		b, _ := x.br.Peek(x.br.Buffered())
		i := bytes.Index(b, []byte(delim))
		n := i
		if i < 0 {
			// Keep what may be the start of the delimiter.
			n = len(b) - len(delim) + 1
		}
		if emit != nil {
			emit(b[:n])
		}
		x.br.Discard(n)
		if i >= 0 {
			x.br.Discard(len(delim))
			return nil
		}
	}
}

// markup reads what follows "<".
func (x *xmlReader) markup(rooted *bool) (stop bool, err error) {
	c, err := x.byte()
	if err != nil {
		return false, err
	}
	switch c {
	case '?':
		return false, x.instruction(*rooted)
	case '!':
		p, _ := x.br.Peek(7)
		switch {
		case bytes.HasPrefix(p, []byte("--")):
			x.br.Discard(2)
			return false, x.until("-->", nil)
		case bytes.Equal(p, []byte("[CDATA[")) && x.depth > 0:
			x.br.Discard(7)
			return false, x.until("]]>", x.h.text)
		case bytes.Equal(p, []byte("DOCTYPE")) && !*rooted:
			return false, x.doctype()
		}
		return false, errMalformed
	case '/':
		return x.endTag()
	}
	x.br.UnreadByte()
	if x.depth == 0 && *rooted {
		return false, errMalformed
	}
	*rooted = true
	return x.startTag()
}

// instruction skips a processing instruction. The XML declaration may name an
// encoding, which then applies to the rest of the document.
func (x *xmlReader) instruction(rooted bool) error {
	var decl []byte
	err := x.until("?>", func(b []byte) {
		if len(decl) < 256 {
			decl = append(decl, b[:min(len(b), 256-len(decl))]...)
		}
	})
	if err != nil || rooted || x.utf16 || !bytes.HasPrefix(decl, []byte("xml")) {
		return err
	}
	_, rest, ok := strings.Cut(string(decl), "encoding")
	if !ok {
		return nil
	}
	rest = strings.TrimLeft(rest, " \t\n=")
	if len(rest) == 0 || (rest[0] != '"' && rest[0] != '\'') {
		return nil
	}
	label, _, ok := strings.Cut(rest[1:], rest[:1])
	l := strings.ToLower(label)
	// ISO-2022-JP is ASCII on the wire, and its decoder would hold the whole
	// document.
	if !ok || l == "utf-8" || l == "utf8" || l == "iso-2022-jp" || strings.HasPrefix(l, "utf-16") {
		return nil
	}
	if r, ok := decoded(x.br, label); ok {
		x.br = bufio.NewReaderSize(r, 32<<10)
	}
	return nil
}

// doctype skips a document type declaration with its internal subset. Nothing in
// it is read: no entity is declared and nothing external is opened.
func (x *xmlReader) doctype() error {
	brackets := 0
	for {
		c, err := x.byte()
		if err != nil {
			return err
		}
		switch c {
		case '"', '\'':
			if err := x.until(string(rune(c)), nil); err != nil {
				return err
			}
		case '<':
			if p, _ := x.br.Peek(3); string(p) == "!--" {
				x.br.Discard(3)
				if err := x.until("-->", nil); err != nil {
					return err
				}
			}
		case '[':
			brackets++
		case ']':
			brackets--
		case '>':
			if brackets <= 0 {
				return nil
			}
		}
	}
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }

// name reads a name; first is its first byte.
func (x *xmlReader) name(first byte) (string, error) {
	if !(first >= 'A' && first <= 'Z' || first >= 'a' && first <= 'z' || first == '_' || first == ':' || first >= 0x80) {
		return "", errMalformed
	}
	x.buf = append(x.buf[:0], first)
	for {
		c, err := x.byte()
		if err != nil {
			return "", err
		}
		if isSpace(c) || c == '/' || c == '>' || c == '=' {
			x.br.UnreadByte()
			break
		}
		if len(x.buf) >= maxName || c < 0x20 || c == '<' || c == '"' || c == '&' {
			return "", errMalformed
		}
		x.buf = append(x.buf, c)
	}
	if s, ok := x.names[string(x.buf)]; ok {
		return s, nil
	}
	s := strings.ToValidUTF8(string(x.buf), "\uFFFD")
	// Only short names are kept, which bounds what stays in memory.
	if len(x.names) < 1024 && len(s) <= 64 {
		x.names[s] = s
	}
	return s, nil
}

// space skips white space and returns the byte after it.
func (x *xmlReader) space() (byte, error) {
	for {
		c, err := x.byte()
		if err != nil || !isSpace(c) {
			return c, err
		}
	}
}

func (x *xmlReader) startTag() (stop bool, err error) {
	c, err := x.byte()
	if err != nil {
		return false, err
	}
	name, err := x.name(c)
	if err != nil {
		return false, err
	}
	var attrs []Attr
	truncated, size := false, int64(0)
	// Beyond the depth limit the element is dropped whatever it holds.
	keep := x.depth < x.maxDepth
	for {
		c, err := x.space()
		if err != nil {
			return false, err
		}
		empty := c == '/'
		if empty {
			if c, err = x.byte(); err != nil {
				return false, err
			}
			if c != '>' {
				return false, errMalformed
			}
		}
		if c == '>' {
			x.depth++
			if keep {
				x.stack = append(x.stack, name)
			}
			x.h.start(name, attrs, truncated)
			if empty {
				return x.close(), nil
			}
			return false, nil
		}
		attr, err := x.name(c)
		if err != nil {
			return false, err
		}
		if c, err = x.space(); err != nil {
			return false, err
		}
		if c != '=' {
			return false, errMalformed
		}
		value, cut, err := x.value(x.maxBytes-size, keep && !truncated)
		if err != nil {
			return false, err
		}
		truncated = truncated || cut
		if keep && !truncated {
			size += int64(len(attr)+len(value)) + attrCost
			if size > x.maxBytes {
				truncated = true
				continue
			}
			attrs = append(attrs, Attr{attr, value})
		}
	}
}

// value reads a quoted attribute value, normalised as XML 1.0 section 3.3.3
// says. What passes a limit is read and dropped.
func (x *xmlReader) value(room int64, keep bool) (string, bool, error) {
	quote, err := x.space()
	if err != nil {
		return "", false, err
	}
	if quote != '"' && quote != '\'' {
		return "", false, errMalformed
	}
	var out []byte
	chars, cut := 0, false
	add := func(b ...byte) {
		for _, c := range b {
			if c&0xC0 != 0x80 {
				chars++
			}
			if chars > x.maxText || int64(len(out)) >= room {
				cut = true
			}
			if keep && !cut {
				out = append(out, c)
			}
		}
	}
	for {
		c, err := x.byte()
		if err != nil {
			return "", false, err
		}
		switch {
		case c == quote:
			return strings.ToValidUTF8(string(out), "\uFFFD"), cut, nil
		case c == '&':
			b, err := x.reference()
			if err != nil {
				return "", false, err
			}
			add(b...)
		case c == '\t' || c == '\n':
			add(' ')
		default:
			add(c)
		}
	}
}

// reference resolves what follows "&". Only the predefined entities and
// character references mean anything; anything else is kept as written.
func (x *xmlReader) reference() ([]byte, error) {
	p, err := x.br.Peek(12)
	if len(p) == 0 && err != nil && err != io.EOF {
		return nil, err
	}
	if i := bytes.IndexByte(p, ';'); i > 0 {
		var r rune = -1
		switch s := string(p[:i]); s {
		case "amp":
			r = '&'
		case "lt":
			r = '<'
		case "gt":
			r = '>'
		case "quot":
			r = '"'
		case "apos":
			r = '\''
		default:
			if s[0] == '#' && len(s) > 1 {
				digits, base := s[1:], 10
				if digits[0] == 'x' {
					digits, base = digits[1:], 16
				}
				if n, err := strconv.ParseUint(digits, base, 32); err == nil {
					r = rune(n)
					if !utf8.ValidRune(r) {
						r = utf8.RuneError
					}
				}
			}
		}
		if r >= 0 {
			x.br.Discard(i + 1)
			return utf8.AppendRune(x.ref[:0], r), nil
		}
	}
	x.unknown = true
	return append(x.ref[:0], '&'), nil
}

func (x *xmlReader) endTag() (stop bool, err error) {
	c, err := x.byte()
	if err != nil {
		return false, err
	}
	name, err := x.name(c)
	if err != nil {
		return false, err
	}
	if c, err = x.space(); err != nil {
		return false, err
	}
	if c != '>' || x.depth == 0 || x.depth <= len(x.stack) && x.stack[x.depth-1] != name {
		return false, errMalformed
	}
	return x.close(), nil
}

func (x *xmlReader) close() (stop bool) {
	if x.depth <= len(x.stack) {
		x.stack = x.stack[:x.depth-1]
	}
	x.depth--
	return !x.h.end()
}
