package contentline

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"

	"recursiveai.org/go/onemail/item"
)

// JSON writes the document as jCal (RFC 7265) and jCard (RFC 7095): one
// component as it is, several in an array. The losses say what the form could
// not carry.
func (d *Document) JSON(opts ...FormOption) ([]byte, item.LossReport) {
	cfg := newFormConfig(opts)
	var w formWriter
	top := w.model(d)
	card := len(top) > 0 && top[0].name == "vcard"
	var b bytes.Buffer
	array := cfg.array || len(top) != 1
	if array {
		b.WriteByte('[')
	}
	for i, c := range top {
		if i > 0 {
			b.WriteByte(',')
		}
		writeJSONComponent(&b, c)
	}
	if array {
		b.WriteByte(']')
	}
	if cfg.indent {
		var out bytes.Buffer
		if json.Indent(&out, b.Bytes(), "", "  ") == nil {
			return out.Bytes(), w.report(card)
		}
	}
	return b.Bytes(), w.report(card)
}

func jsonString(b *bytes.Buffer, s string) {
	e := json.NewEncoder(b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	b.Truncate(b.Len() - 1) // the newline Encode adds
}

// writeJSONComponent recurses on the model's depth, which the reading limits of
// a document bound; an explicit stack keeps a built one safe too.
func writeJSONComponent(b *bytes.Buffer, top *fcomp) {
	type frame struct {
		c    *fcomp
		next int
	}
	open := func(c *fcomp) {
		b.WriteByte('[')
		jsonString(b, c.name)
		b.WriteString(",[")
		for i, p := range c.props {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONProperty(b, p)
		}
		b.WriteByte(']')
		if c.name != "vcard" {
			b.WriteString(",[")
		}
	}
	open(top)
	stack := []frame{{c: top}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.c.name != "vcard" && f.next < len(f.c.comps) {
			if f.next > 0 {
				b.WriteByte(',')
			}
			c := f.c.comps[f.next]
			f.next++
			open(c)
			stack = append(stack, frame{c: c})
			continue
		}
		if f.c.name != "vcard" {
			b.WriteByte(']')
		}
		b.WriteByte(']')
		stack = stack[:len(stack)-1]
	}
}

func jsonList(b *bytes.Buffer, list []string, one func(string)) {
	if len(list) == 1 {
		one(list[0])
		return
	}
	b.WriteByte('[')
	for i, s := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		one(s)
	}
	b.WriteByte(']')
}

func writeJSONProperty(b *bytes.Buffer, p *fprop) {
	b.WriteByte('[')
	jsonString(b, p.name)
	b.WriteString(",{")
	str := func(s string) { jsonString(b, s) }
	first := true
	param := func(name string, values []string) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		jsonString(b, name)
		b.WriteByte(':')
		jsonList(b, values, str)
	}
	if p.group != "" {
		param("group", []string{p.group})
	}
	for _, q := range p.params {
		param(q.name, q.values)
	}
	b.WriteString("},")
	jsonString(b, p.typ)
	for _, v := range p.values {
		b.WriteByte(',')
		numeric := p.typ == "integer" || p.typ == "float"
		scalar := func(s string) {
			if numeric || p.typ == "boolean" {
				b.WriteString(s)
			} else {
				str(s)
			}
		}
		switch v.kind {
		case vStruct:
			if len(v.fields) == 1 {
				jsonList(b, v.fields[0], scalar)
				break
			}
			b.WriteByte('[')
			for i, f := range v.fields {
				if i > 0 {
					b.WriteByte(',')
				}
				jsonList(b, f, scalar)
			}
			b.WriteByte(']')
		case vRecur:
			b.WriteByte('{')
			for i, q := range v.parts {
				if i > 0 {
					b.WriteByte(',')
				}
				jsonString(b, q.name)
				b.WriteByte(':')
				jsonList(b, q.values, func(s string) {
					if n, ok := canonicalNumber(s, false); ok && n == s && q.name != "until" {
						b.WriteString(s)
					} else {
						str(s)
					}
				})
			}
			b.WriteByte('}')
		case vPeriod:
			b.WriteByte('[')
			str(v.s)
			b.WriteByte(',')
			str(v.s2)
			b.WriteByte(']')
		default:
			scalar(v.s)
		}
	}
	b.WriteByte(']')
}

// cleanJSON removes comments and trailing commas, which some writers leave.
func cleanJSON(data []byte) []byte {
	out := slices.Clone(data)
	blank := func(a, b int) {
		for i := a; i < b; i++ {
			out[i] = ' '
		}
	}
	comma := -1 // a comma with nothing but space after it
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"':
			comma = -1
			for i++; i < len(out) && out[i] != '"'; i++ {
				if out[i] == '\\' {
					i++
				}
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			j := i
			for j < len(out) && out[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := bytes.Index(out[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			blank(i, i+end+4)
			i += end + 3
		case c == ',':
			comma = i
		case c == ']' || c == '}':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
		case c != ' ' && c != '\t' && c != '\r' && c != '\n':
			comma = -1
		}
	}
	return out
}

// jnode is a JSON value.
type jnode struct {
	kind  byte // '[', '{', 's', 'n', 'b', '0'
	s     string
	keys  []string
	items []*jnode
}

type formReader struct {
	cfg     formConfig
	defects []item.Defect
}

func (r *formReader) defect(code item.Code, offset int64) {
	if len(r.defects) < maxDefects {
		r.defects = append(r.defects, item.Defect{Family: Family, Code: code, Offset: offset})
	}
}

// parseJSON builds the value tree without recursion.
func (r *formReader) parseJSON(data []byte) *jnode {
	dec := json.NewDecoder(bytes.NewReader(cleanJSON(data)))
	dec.UseNumber()
	var root *jnode
	var stack []*jnode
	var key *string
	nodes := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			if err != io.EOF || root == nil || len(stack) > 0 {
				r.defect(DefectNotWellFormed, dec.InputOffset())
				return nil
			}
			return root
		}
		if root != nil && len(stack) == 0 {
			r.defect(DefectNotWellFormed, dec.InputOffset())
			return root
		}
		var n *jnode
		switch v := tok.(type) {
		case json.Delim:
			if v == ']' || v == '}' {
				stack = stack[:len(stack)-1]
				continue
			}
			n = &jnode{kind: byte(v)}
		case string:
			if len(v) > r.cfg.limits.MaxStringBytes {
				r.defect(DefectStringTooLong, dec.InputOffset())
				return nil
			}
			if len(stack) > 0 && stack[len(stack)-1].kind == '{' && key == nil {
				key = &v
				continue
			}
			n = &jnode{kind: 's', s: v}
		case json.Number:
			n = &jnode{kind: 'n', s: v.String()}
		case bool:
			n = &jnode{kind: 'b', s: "false"}
			if v {
				n.s = "true"
			}
		default:
			n = &jnode{kind: '0'}
		}
		if nodes++; nodes > r.cfg.limits.MaxNodes {
			r.defect(DefectNodeLimitExceeded, dec.InputOffset())
			return nil
		}
		if len(stack) > 0 {
			p := stack[len(stack)-1]
			if p.kind == '{' {
				if slices.Contains(p.keys[max(0, len(p.keys)-64):], *key) {
					r.defect(DefectDuplicateKey, dec.InputOffset())
				}
				p.keys = append(p.keys, *key)
				key = nil
			}
			p.items = append(p.items, n)
		} else {
			root = n
		}
		if n.kind == '[' || n.kind == '{' {
			if len(stack) >= r.cfg.limits.MaxDepth {
				r.defect(DefectDepthLimitExceeded, dec.InputOffset())
				return nil
			}
			stack = append(stack, n)
		}
	}
}

func (n *jnode) isString() bool { return n != nil && n.kind == 's' }

func isComponentNode(n *jnode) bool {
	return n.kind == '[' && len(n.items) >= 2 && n.items[0].isString() && n.items[1].kind == '['
}

func scalarText(n *jnode) (string, bool) {
	switch n.kind {
	case 's', 'n', 'b':
		return n.s, true
	}
	return "", false
}

func (r *formReader) jsonModel(root *jnode) ([]*fcomp, bool) {
	var nodes []*jnode
	switch {
	case root == nil:
		return nil, false
	case isComponentNode(root):
		nodes = []*jnode{root}
	case root.kind == '[' && (len(root.items) == 0 || isComponentNode(root.items[0])):
		nodes = root.items
	default:
		r.defect(DefectUnrecognizedRoot, -1)
		return nil, false
	}
	type todo struct {
		n   *jnode
		out *[]*fcomp
	}
	var top []*fcomp
	var queue []todo
	for _, n := range nodes {
		queue = append(queue, todo{n, &top})
	}
	for i := 0; i < len(queue); i++ {
		n := queue[i].n
		if !isComponentNode(n) {
			r.defect(DefectMalformedStructure, -1)
			continue
		}
		c := &fcomp{name: n.items[0].s}
		if !validName(c.name) {
			r.defect(DefectMalformedStructure, -1)
			continue
		}
		*queue[i].out = append(*queue[i].out, c)
		for _, p := range n.items[1].items {
			if q := r.jsonProperty(p); q != nil {
				c.props = append(c.props, q)
			}
		}
		if len(n.items) > 2 {
			if n.items[2].kind != '[' {
				r.defect(DefectMalformedStructure, -1)
				continue
			}
			for _, child := range n.items[2].items {
				queue = append(queue, todo{child, &c.comps})
			}
		}
	}
	return top, true
}

func (r *formReader) jsonProperty(n *jnode) *fprop {
	if n.kind != '[' || len(n.items) < 3 || !n.items[0].isString() || n.items[1].kind != '{' || !n.items[2].isString() {
		r.defect(DefectMalformedStructure, -1)
		return nil
	}
	p := &fprop{name: lowerASCII(n.items[0].s), typ: lowerASCII(n.items[2].s)}
	params := n.items[1]
	for i, v := range params.items {
		name := lowerASCII(params.keys[i])
		list := []*jnode{v}
		if v.kind == '[' {
			list = v.items
		}
		var values []string
		for _, x := range list {
			s, ok := scalarText(x)
			if !ok || x.kind != 's' {
				r.defect(DefectParameterValueNotString, -1)
			}
			if ok {
				values = append(values, s)
			}
		}
		if name == "group" && len(values) > 0 {
			p.group = values[0]
		} else if len(values) > 0 {
			p.params = append(p.params, fparam{name, values})
		}
	}
	for _, v := range n.items[3:] {
		if value, ok := r.jsonValue(v, p.typ); ok {
			if !shapeFits(v, p.typ) {
				r.defect(DefectValueShape, -1)
			}
			p.values = append(p.values, value)
		} else {
			r.defect(DefectMalformedStructure, -1)
		}
	}
	return p
}

// shapeFits reports whether a value is the kind of JSON value its type takes
// (RFC 7265 section 3.6, RFC 7095 section 3.5). Structured values are arrays
// of text, or of numbers for GEO.
func shapeFits(n *jnode, typ string) bool {
	switch n.kind {
	case '{':
		return typ == "recur"
	case '[':
		switch typ {
		case "text", "float", "period", "unknown":
			return true
		}
		return false
	case 'n':
		return typ == "integer" || typ == "float"
	case 'b':
		return typ == "boolean"
	}
	switch typ {
	case "integer", "float", "boolean", "recur", "period":
		return false
	}
	return true
}

func (r *formReader) jsonValue(n *jnode, typ string) (fvalue, bool) {
	if s, ok := scalarText(n); ok {
		return fvalue{s: s}, true
	}
	switch {
	case n.kind == '{':
		v := fvalue{kind: vRecur}
		for i, x := range n.items {
			list := []*jnode{x}
			if x.kind == '[' {
				list = x.items
			}
			q := fparam{name: lowerASCII(n.keys[i])}
			for _, y := range list {
				s, ok := scalarText(y)
				if !ok {
					return v, false
				}
				q.values = append(q.values, s)
			}
			v.parts = append(v.parts, q)
		}
		return v, true
	case n.kind == '[' && typ == "period":
		if len(n.items) != 2 || !n.items[0].isString() || !n.items[1].isString() {
			return fvalue{}, false
		}
		return fvalue{kind: vPeriod, s: n.items[0].s, s2: n.items[1].s}, true
	case n.kind == '[':
		v := fvalue{kind: vStruct}
		for _, x := range n.items {
			list := []*jnode{x}
			if x.kind == '[' {
				list = x.items
			}
			var f []string
			for _, y := range list {
				s, ok := scalarText(y)
				if !ok {
					return v, false
				}
				f = append(f, s)
			}
			v.fields = append(v.fields, f)
		}
		return v, true
	}
	return fvalue{}, false
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// FromJSON reads jCal or jCard. What had to be repaired or left out is in the
// document's Defects. The error is [ErrFormat] when the input is not JSON of
// either form; the document is then empty.
func FromJSON(data []byte, opts ...FormOption) (*Document, error) {
	r := &formReader{cfg: newFormConfig(opts)}
	if len(data) > r.cfg.limits.MaxInputBytes {
		r.defect(DefectInputTooLarge, -1)
		return r.result(nil, false)
	}
	return r.result(r.jsonModel(r.parseJSON(data)))
}

func (r *formReader) result(top []*fcomp, ok bool) (*Document, error) {
	d, broken := document(top)
	for range broken {
		r.defect(DefectLineBreakEscaped, -1)
	}
	d.defects = r.defects
	if !ok {
		return d, ErrFormat
	}
	return d, nil
}
