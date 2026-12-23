package contentline

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/internal/memo"
	"recursiveai.org/go/onemail/item"
)

// ErrInvalid is returned when a name, group or value would break the line
// format, or an item cannot be placed where asked.
var ErrInvalid = errors.New("contentline: invalid content line")

// Node is what a component holds: a *[Component] or a *[Property], the latter
// also standing for blank and malformed lines.
type Node interface {
	owner() *Component
	setOwner(*Component)
}

// Property is one line of a document: a property, or a blank or malformed line
// kept so that it can be written back.
type Property struct {
	parent *Component
	raw    []byte // nil once changed or when new
	offset int64
	kind   LineKind
	group  string
	name   string
	params []Param
	value  string
	cut    bool
}

func (p *Property) owner() *Component     { return p.parent }
func (p *Property) setOwner(c *Component) { p.parent = c }

// NewProperty returns a property with a raw value: text must already be
// escaped, as [EscapeText] does.
func NewProperty(name, value string) (*Property, error) {
	if !validPropertyName(name) || !validValue(value) {
		return nil, ErrInvalid
	}
	return &Property{kind: LineProperty, offset: -1, name: name, value: value}, nil
}

// Kind says whether this is a property, a blank line or a malformed one.
func (p *Property) Kind() LineKind { return p.kind }

// Offset is where the line started in the input, or -1 for a new one.
func (p *Property) Offset() int64 { return p.offset }

// Raw returns the line as stored, or nil when it is new or has been changed.
func (p *Property) Raw() []byte { return p.raw }

// Truncated reports that the value was cut at the line limit.
func (p *Property) Truncated() bool { return p.cut }

// Group returns the vCard group, or "".
func (p *Property) Group() string { return p.group }

// Name returns the name as written.
func (p *Property) Name() string { return p.name }

// Is reports whether the property has this name, in any letter case.
func (p *Property) Is(name string) bool { return p.kind == LineProperty && equalFold(p.name, name) }

// Value returns the value unfolded and converted from its charset, with
// escapes and transfer encoding intact.
func (p *Property) Value() string { return p.value }

// Params returns the parameters in order. The slice must not be modified.
func (p *Property) Params() []Param { return p.params }

// Param returns the first value of the first parameter of this name, and
// whether there is one with a value.
func (p *Property) Param(name string) (string, bool) {
	for _, q := range p.params {
		if len(q.Values) > 0 && equalFold(q.Name, name) {
			return q.Values[0], true
		}
	}
	return "", false
}

// ParamValues returns the values of every parameter of this name.
func (p *Property) ParamValues(name string) []string {
	var out []string
	for _, q := range p.params {
		if equalFold(q.Name, name) {
			out = append(out, q.Values...)
		}
	}
	return out
}

// Encoding returns the transfer encoding named by an ENCODING parameter or a
// bare vCard 2.1 parameter, in upper case, or "".
func (p *Property) Encoding() string {
	for _, q := range p.params {
		if len(q.Values) > 0 && equalFold(q.Name, "ENCODING") {
			return ascii.UpperASCII(q.Values[0])
		}
		if q.Values == nil && (equalFold(q.Name, "BASE64") || equalFold(q.Name, "QUOTED-PRINTABLE")) {
			return ascii.UpperASCII(q.Name)
		}
	}
	return ""
}

// Charset returns the CHARSET parameter, or "".
func (p *Property) Charset() string {
	s, _ := p.Param("CHARSET")
	return s
}

// Bytes returns the value with its transfer encoding removed, still in its
// charset when it was encoded and as UTF-8 otherwise. ok is false when the
// value claims to be base64 and is not.
func (p *Property) Bytes() (data []byte, ok bool) {
	switch encodingName(p.Encoding()) {
	case encQP:
		return DecodeQuotedPrintable(p.value), true
	case encBase64:
		return DecodeBase64(p.value)
	}
	return []byte(p.value), true
}

// Decoded returns the value with its transfer encoding removed and converted
// from its charset, escapes intact. A base64 value that cannot be decoded is
// returned as stored.
func (p *Property) Decoded() string {
	if encodingName(p.Encoding()) == encNone {
		return p.value
	}
	data, ok := p.Bytes()
	if !ok {
		return p.value
	}
	s, _, _ := decodeText(data, p.Charset())
	return s
}

// Text returns the value as text: transfer encoding and charset removed, and
// the escapes of RFC 5545 resolved.
func (p *Property) Text() string { return UnescapeText(p.Decoded()) }

var (
	windows1252, _ = charset.CodePage(1252)
)

// decodeText converts from the named charset. An unknown or missing one means
// UTF-8, or Windows-1252 when that is not valid, as mail clients do for old
// files.
func decodeText(b []byte, name string) (s string, unknown, guessed bool) {
	if name != "" {
		if e, ok := charset.Lookup(name); ok {
			s, _ = e.Decode(b)
			return s, false, false
		}
		unknown = true
	}
	if utf8.Valid(b) {
		return string(b), unknown, false
	}
	s, _ = windows1252.Decode(b)
	return s, unknown, true
}

func checkToken(s, extra string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f || c == ':' || c == ';' {
			return false
		}
		for j := 0; j < len(extra); j++ {
			if s[i] == extra[j] {
				return false
			}
		}
	}
	return true
}

func (p *Property) change() {
	p.parent.forget()
	p.raw = nil
	if p.kind != LineProperty {
		p.kind = LineProperty
	}
}

// SetName renames the property.
func (p *Property) SetName(name string) error {
	if !validPropertyName(name) {
		return ErrInvalid
	}
	p.change()
	p.name = name
	return nil
}

// SetGroup sets the vCard group; "" removes it.
func (p *Property) SetGroup(group string) error {
	if !checkToken(group, ". \"=,") {
		return ErrInvalid
	}
	p.change()
	p.group = group
	return nil
}

// SetValue sets the raw value. It may not hold a line break or NUL.
func (p *Property) SetValue(value string) error {
	if !validValue(value) {
		return ErrInvalid
	}
	p.change()
	p.value = value
	p.cut = false
	return nil
}

func validPropertyName(name string) bool { return name != "" && checkToken(name, ". \"=,") }

// validValue reports that a value holds no line break and no NUL.
func validValue(value string) bool {
	return strings.IndexByte(value, '\r') < 0 && strings.IndexByte(value, '\n') < 0 && strings.IndexByte(value, 0) < 0
}

func checkParam(q Param) error {
	if q.Name == "" || !checkToken(q.Name, " \"=,") {
		return ErrInvalid
	}
	for _, v := range q.Values {
		for i := 0; i < len(v); i++ {
			if v[i] == 0 {
				return ErrInvalid
			}
		}
	}
	return nil
}

// AddParam appends a parameter.
func (p *Property) AddParam(q Param) error {
	if err := checkParam(q); err != nil {
		return err
	}
	p.change()
	p.params = append(slices.Clip(p.params), Param{Name: q.Name, Values: slices.Clone(q.Values)})
	return nil
}

// SetParam replaces every parameter of this name with one holding values, at
// the place of the first. With no values the parameter is written bare.
func (p *Property) SetParam(name string, values ...string) error {
	q := Param{Name: name, Values: slices.Clone(values)}
	if err := checkParam(q); err != nil {
		return err
	}
	p.change()
	var out []Param
	done := false
	for _, old := range p.params {
		if !equalFold(old.Name, name) {
			out = append(out, old)
		} else if !done {
			out, done = append(out, q), true
		}
	}
	if !done {
		out = append(out, q)
	}
	p.params = out
	return nil
}

// RemoveParam removes every parameter of this name.
func (p *Property) RemoveParam(name string) {
	if len(p.params) == 0 {
		return
	}
	out := slices.DeleteFunc(slices.Clone(p.params), func(q Param) bool { return equalFold(q.Name, name) })
	if len(out) != len(p.params) {
		p.change()
		p.params = out
	}
}

// Component is a BEGIN line, what follows it, and the matching END line. The
// root of a [Document] is a component with no name.
type Component struct {
	parent     *Component
	begin, end *Property // end is nil when the component was not closed
	items      []Node
	root       bool
	memo       atomic.Pointer[any] // derived from the lines, see internal/memo
}

func init() {
	memo.Of = func(c any) *atomic.Pointer[any] { return &c.(*Component).memo }
}

func (c *Component) owner() *Component     { return c.parent }
func (c *Component) setOwner(p *Component) { c.parent = p }

// forget drops what typed views derived from c or from a component holding
// it.
func (c *Component) forget() {
	for ; c != nil; c = c.parent {
		c.memo.Store(nil)
	}
}

// A component's name is its BEGIN line's value; checkToken lets no line break
// or NUL through.
func validComponentName(name string) bool { return name != "" && checkToken(name, " \"=,") }

// NewComponent returns an empty component.
func NewComponent(name string) (*Component, error) {
	if !validComponentName(name) {
		return nil, ErrInvalid
	}
	// The component and its two lines live and die together.
	x := &struct {
		c          Component
		begin, end Property
	}{
		begin: Property{kind: LineProperty, offset: -1, name: "BEGIN", value: name},
		end:   Property{kind: LineProperty, offset: -1, name: "END", value: name},
	}
	x.c.begin, x.c.end = &x.begin, &x.end
	return &x.c, nil
}

// Name returns the component's name as written, such as "VEVENT", or "" for a
// document's root.
func (c *Component) Name() string {
	if c.begin == nil {
		return ""
	}
	return trimSpace(c.begin.value)
}

func trimSpace(s string) string {
	for len(s) > 0 && isWSP(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isWSP(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// Is reports whether the component has this name, in any letter case.
func (c *Component) Is(name string) bool { return equalFold(c.Name(), name) }

// SetName renames the component, rewriting its BEGIN and END lines.
func (c *Component) SetName(name string) error {
	c.forget()
	if c.begin == nil || !validComponentName(name) {
		return ErrInvalid
	}
	_ = c.begin.SetValue(name)
	if c.end != nil {
		_ = c.end.SetValue(name)
	}
	return nil
}

// Closed reports whether the component has its END line.
func (c *Component) Closed() bool { return c.end != nil }

// Offset is where the BEGIN line started in the input, or -1.
func (c *Component) Offset() int64 {
	if c.begin == nil {
		return -1
	}
	return c.begin.offset
}

// Items returns what the component holds, in order. The slice must not be
// modified.
func (c *Component) Nodes() []Node { return c.items }

// Property returns the first property of this name, or nil.
func (c *Component) Property(name string) *Property {
	for _, it := range c.items {
		if p, ok := it.(*Property); ok && p.Is(name) {
			return p
		}
	}
	return nil
}

// Properties returns the properties of this name in order; with "" it returns
// every property.
func (c *Component) Properties(name string) []*Property {
	var out []*Property
	for _, it := range c.items {
		if p, ok := it.(*Property); ok && p.kind == LineProperty && (name == "" || p.Is(name)) {
			out = append(out, p)
		}
	}
	return out
}

// Components returns the direct child components of this name in order; with
// "" it returns all of them.
func (c *Component) Components(name string) []*Component {
	var out []*Component
	for _, it := range c.items {
		if x, ok := it.(*Component); ok && (name == "" || x.Is(name)) {
			out = append(out, x)
		}
	}
	return out
}

// Add appends an item. An item belongs to one place: one that is already in a
// component, or that holds c, is refused.
func (c *Component) Add(it Node) error { return c.Insert(len(c.items), it) }

// Insert places an item before the item at index i.
func (c *Component) Insert(i int, it Node) error {
	c.forget()
	if it == nil || it.owner() != nil || i < 0 || i > len(c.items) {
		return ErrInvalid
	}
	if x, ok := it.(*Component); ok {
		if x.root {
			return ErrInvalid
		}
		for p := c; p != nil; p = p.parent {
			if p == x {
				return ErrInvalid
			}
		}
	}
	it.setOwner(c)
	if c.items == nil {
		c.items = make([]Node, 0, 8)
	}
	if i == len(c.items) {
		c.items = append(c.items, it) // building a document only ever appends
	} else {
		c.items = slices.Insert(c.items, i, it)
	}
	return nil
}

// Remove removes the item at index i.
func (c *Component) Remove(i int) error {
	c.forget()
	if i < 0 || i >= len(c.items) {
		return ErrInvalid
	}
	c.items[i].setOwner(nil)
	c.items = slices.Delete(c.items, i, i+1)
	return nil
}

// RemoveProperties removes every property of this name.
func (c *Component) RemoveProperties(name string) {
	c.forget()
	c.items = slices.DeleteFunc(c.items, func(it Node) bool {
		p, ok := it.(*Property)
		if ok && p.Is(name) {
			p.parent = nil
			return true
		}
		return false
	})
}

// Set gives the first property of this name the raw value, keeping its
// parameters, or adds one. It returns the property.
func (c *Component) Set(name, value string) (*Property, error) {
	if p := c.Property(name); p != nil {
		return p, p.SetValue(value)
	}
	p, err := NewProperty(name, value)
	if err != nil {
		return nil, err
	}
	return p, c.AddProperty(p)
}

// AddProperty adds p after the last property, ahead of any child components
// that follow it.
func (c *Component) AddProperty(p *Property) error {
	i := len(c.items)
	for j := len(c.items) - 1; j >= 0; j-- {
		if q, ok := c.items[j].(*Property); ok && q.kind == LineProperty {
			i = j + 1
			break
		}
	}
	return c.Insert(i, p)
}

// Document is a parsed or new file: any number of components and lines.
type Document struct {
	// Root holds the top-level items. Its name is "".
	Root    *Component
	newline string
	bom     bool
	defects []item.Defect
}

// New returns an empty document that uses CRLF.
func New() *Document { return &Document{Root: &Component{root: true}, newline: "\r\n"} }

// NewLine returns the line ending of lines that are added or changed: that of
// the first line of the input, or CRLF.
func (d *Document) NewLine() string { return d.newline }

// SetNewLine sets the line ending of new and changed lines: "\r\n", "\n" or
// "\r". Stored lines keep their own.
func (d *Document) SetNewLine(s string) error {
	if s != "\r\n" && s != "\n" && s != "\r" {
		return ErrInvalid
	}
	d.newline = s
	return nil
}

// Defects returns what was repaired, guessed or refused while reading.
func (d *Document) Defects() []item.Defect { return d.defects }

// Parse reads a document. It retains data, which must not be modified while
// the document is in use. It never fails on malformed content; the error is
// reserved and nil.
func Parse(data []byte, opts ...Option) (*Document, error) {
	d := New()
	cfg := newConfig(opts)
	lim := cfg.limits
	input := data
	rest := -1 // where reading stopped for the total size limit
	if len(data) > lim.MaxTotalBytes {
		cut := lim.MaxTotalBytes
		for cut > 0 && data[cut-1] != '\n' && data[cut-1] != '\r' {
			cut--
		}
		input, rest = data[:cut], cut
	}
	r := &Reader{data: input, cfg: cfg}
	r.start()
	d.bom = r.pos > 0

	cur := d.Root
	depth, comps, lines := 0, 0, 0
	open := map[string]int{}    // names on the open stack
	ignored := map[string]int{} // BEGIN lines kept as properties
	first := true
	var props properties
	var text texts
	for {
		if lines >= lim.MaxProperties && r.pos < len(data) {
			r.defects.add(DefectPropertyLimitExceeded, r.pos)
			cur.append(&Property{raw: data[r.pos:], offset: int64(r.pos), kind: LineMalformed})
			rest = -1
			break
		}
		l, ok := r.Next()
		if !ok {
			break
		}
		if first {
			first = false
			d.newline = newlineOf(l.Raw)
		}
		p := props.new()
		d.property(p, &l, &text, &r.defects)
		switch {
		case l.Kind == LineProperty && len(l.Group) == 0 && equalFold(p.name, "BEGIN"):
			name := ascii.UpperASCII(trimSpace(p.value))
			switch {
			case name == "":
				r.defects.add(DefectBeginWithoutName, int(l.Offset))
			case depth >= lim.MaxDepth:
				r.defects.add(DefectDepthLimitExceeded, int(l.Offset))
				ignored[name]++
			case comps >= lim.MaxComponents:
				r.defects.add(DefectComponentLimitExceeded, int(l.Offset))
				ignored[name]++
			default:
				x := &Component{begin: p}
				cur.append(x)
				cur = x
				depth++
				comps++
				lines++
				open[name]++
				continue
			}
		case l.Kind == LineProperty && len(l.Group) == 0 && equalFold(p.name, "END"):
			name := ascii.UpperASCII(trimSpace(p.value))
			switch {
			case ignored[name] > 0:
				ignored[name]--
			case open[name] > 0:
				for {
					n := ascii.UpperASCII(cur.Name())
					open[n]--
					depth--
					if n == name {
						cur.end = p
						cur = cur.parent
						break
					}
					r.defects.add(DefectMissingEnd, int(cur.Offset()))
					cur = cur.parent
				}
				continue
			default:
				r.defects.add(DefectUnmatchedEnd, int(l.Offset))
				p = &Property{raw: l.Raw, offset: l.Offset, kind: LineMalformed}
			}
		}
		cur.append(p)
		lines++
	}
	for ; cur != d.Root; cur = cur.parent {
		r.defects.add(DefectMissingEnd, int(cur.Offset()))
	}
	if rest >= 0 {
		r.defects.add(DefectTotalSizeLimitExceeded, rest)
		d.Root.append(&Property{raw: data[rest:], offset: int64(rest), kind: LineMalformed})
	}
	d.defects = r.defects.list
	return d, nil
}

func (c *Component) append(it Node) {
	c.memo.Store(nil)
	it.setOwner(c)
	if c.items == nil {
		c.items = make([]Node, 0, 8)
	}
	c.items = append(c.items, it)
}

func newlineOf(raw []byte) string {
	for i, c := range raw {
		switch c {
		case '\n':
			return "\n"
		case '\r':
			j := i
			for j < len(raw) && raw[j] == '\r' {
				j++
			}
			if j < len(raw) && raw[j] == '\n' {
				return "\r\n"
			}
			return "\r"
		}
	}
	return "\r\n"
}

// properties hands out Property values a block at a time, since a document has
// one for every line. The blocks start small, so that a short document does not
// pay for a long one.
type properties struct {
	free []Property
	size int // of the last block
}

func (a *properties) new() *Property {
	if len(a.free) == 0 {
		a.size = min(max(2*a.size, 8), 32)
		a.free = make([]Property, a.size)
	}
	p := &a.free[0]
	a.free = a.free[1:]
	return p
}

// texts turns the lines of a document into strings, many to one allocation.
type texts struct {
	b    strings.Builder // only ever appended to, so what it gave out stays
	size int             // of the last block
}

func (t *texts) string(line []byte) string {
	// A long line would mostly leave a block unused.
	if len(line) > 256 {
		return string(line)
	}
	if t.b.Cap()-t.b.Len() < len(line) {
		t.size = min(max(2*t.size, 256), 4096)
		t.b.Reset()
		t.b.Grow(t.size)
	}
	start := t.b.Len()
	t.b.Write(line)
	return t.b.String()[start:]
}

// maxCharsetName is longer than any charset label.
const maxCharsetName = 64

func (d *Document) property(p *Property, l *Line, text *texts, defects *defectList) {
	*p = Property{raw: l.Raw, offset: l.Offset, kind: l.Kind, cut: l.Truncated}
	if l.Kind != LineProperty {
		return
	}
	charsetName := ""
	// Every spelling of CHARSET has an H, which spares most lines the search.
	if bytes.IndexByte(l.params, 'H') >= 0 || bytes.IndexByte(l.params, 'h') >= 0 {
		scanParams(l.params, 0, nil, func(name []byte, values [][]byte) {
			if charsetName == "" && len(values) > 0 && equalFold(string(name), "CHARSET") {
				charsetName = string(values[0])
			}
		})
	}
	if charsetName != "" {
		// A name is looked up again for every part of the line, so one that no
		// label could be is dropped here. The text is then read as without one.
		if _, ok := charset.Lookup(charsetName); !ok || len(charsetName) > maxCharsetName {
			defects.add(DefectUnknownCharset, int(l.Offset))
			charsetName = ""
		}
	}
	// A line that is UTF-8 throughout and names no charset is converted once,
	// and its parts are pieces of that one string.
	line := ""
	if charsetName == "" && utf8.Valid(l.text) {
		line = text.string(l.text)
	}
	decode := func(b []byte) string {
		if at := cap(l.text) - cap(b); len(b) > 0 && at >= 0 && at+len(b) <= len(line) && &l.text[at] == &b[0] {
			return line[at : at+len(b)]
		}
		s, _, guessed := decodeText(b, charsetName)
		if guessed {
			defects.addOnce(DefectAmbiguousNonUTF8Text, int(l.Offset))
		}
		return s
	}
	p.group, p.name = decode(l.Group), decode(l.Name)
	p.value = decode(l.Value)
	if len(l.params) == 0 {
		return
	}
	scanParams(l.params, 0, nil, func(name []byte, values [][]byte) {
		q := Param{Name: decode(name)}
		if len(values) > 0 {
			q.Values = make([]string, len(values))
			for i, v := range values {
				q.Values[i] = DecodeCaret(decode(v))
			}
		}
		if p.params == nil {
			p.params = make([]Param, 0, 2)
		}
		p.params = append(p.params, q)
	})
}

// Range returns where the component was stored in the input, from its BEGIN
// line to the end of its END line, or -1, -1 when that is not known: the
// component is new, unclosed or has a changed BEGIN or END line.
func (c *Component) Range() (start, end int64) {
	if c.begin == nil || c.begin.raw == nil || c.end == nil || c.end.raw == nil {
		return -1, -1
	}
	return c.begin.offset, c.end.offset + int64(len(c.end.raw))
}
