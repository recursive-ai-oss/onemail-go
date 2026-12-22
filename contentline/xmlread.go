package contentline

import (
	"bytes"
	"encoding/xml"
	"io"
	"slices"
	"strings"
)

// xnode is an element.
type xnode struct {
	space, name string
	attrs       []xml.Attr
	text        []byte
	items       []*xnode
	start, end  int64
}

func (n *xnode) str() string { return string(n.text) }

func (n *xnode) child(name string) *xnode {
	for _, c := range n.items {
		if c.name == name && c.space == n.space {
			return c
		}
	}
	return nil
}

func wellFormedElement(s string) bool {
	d := xml.NewDecoder(strings.NewReader(s))
	depth, roots := 0, 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			return depth == 0 && roots == 1
		}
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
		case xml.EndElement:
			if depth--; depth < 0 {
				return false
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) > 0 {
				return false
			}
		case xml.Directive, xml.ProcInst:
			return false
		}
	}
}

// parseXML builds the element tree. A document type declaration is refused, so
// there are no entities to expand and nothing external to fetch.
func (r *formReader) parseXML(data []byte) *xnode {
	d := xml.NewDecoder(bytes.NewReader(data))
	var root *xnode
	var stack []*xnode
	nodes := 0
	for {
		at := d.InputOffset()
		tok, err := d.Token()
		if err == io.EOF && root != nil && len(stack) == 0 {
			return root
		}
		if err != nil {
			r.defect(DefectNotWellFormed, d.InputOffset())
			return nil
		}
		switch t := tok.(type) {
		case xml.Directive:
			r.defect(DefectDTDProhibited, at)
			return nil
		case xml.StartElement:
			if nodes += 1 + len(t.Attr); nodes > r.cfg.limits.MaxNodes {
				r.defect(DefectNodeLimitExceeded, at)
				return nil
			}
			if len(stack) >= r.cfg.limits.MaxDepth {
				r.defect(DefectDepthLimitExceeded, at)
				return nil
			}
			n := &xnode{space: t.Name.Space, name: t.Name.Local, attrs: slices.Clone(t.Attr), start: at}
			switch {
			case len(stack) > 0:
				stack[len(stack)-1].items = append(stack[len(stack)-1].items, n)
			case root == nil:
				root = n
			default:
				r.defect(DefectNotWellFormed, at)
				return nil
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack[len(stack)-1].end = d.InputOffset()
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				n := stack[len(stack)-1]
				if len(n.text)+len(t) > r.cfg.limits.MaxStringBytes {
					r.defect(DefectStringTooLong, at)
					return nil
				}
				n.text = append(n.text, t...)
			}
		}
	}
}

// FromXML reads xCal or xCard. What had to be repaired or left out is in the
// document's Defects. The error is [ErrFormat] when the input is not XML of
// either form; the document is then empty.
func FromXML(data []byte, opts ...FormOption) (*Document, error) {
	r := &formReader{cfg: newFormConfig(opts)}
	if len(data) > r.cfg.limits.MaxInputBytes {
		r.defect(DefectInputTooLarge, -1)
		return r.result(nil, false)
	}
	root := r.parseXML(data)
	if root == nil {
		return r.result(nil, false)
	}
	var card bool
	switch {
	case root.name == "icalendar" && root.space == xCalSpace:
	case root.name == "vcards" && root.space == xCardSpace:
		card = true
	default:
		r.defect(DefectUnrecognizedRoot, 0)
		return r.result(nil, false)
	}
	type todo struct {
		n   *xnode
		out *[]*fcomp
	}
	var top []*fcomp
	var queue []todo
	for _, n := range root.items {
		queue = append(queue, todo{n, &top})
	}
	for i := 0; i < len(queue); i++ {
		n := queue[i].n
		if n.space != root.space || !validName(n.name) {
			r.defect(DefectMalformedStructure, n.start)
			continue
		}
		c := &fcomp{name: n.name}
		*queue[i].out = append(*queue[i].out, c)
		if card {
			c.props = append(c.props, &fprop{name: "version", typ: "text", values: []fvalue{{s: "4.0"}}})
			for _, p := range n.items {
				if p.name == "group" && p.space == root.space {
					group := ""
					for _, a := range p.attrs {
						if a.Name.Local == "name" {
							group = a.Value
						}
					}
					for _, q := range p.items {
						r.xmlProperty(c, q, data, root.space, group)
					}
					continue
				}
				r.xmlProperty(c, p, data, root.space, "")
			}
			continue
		}
		if props := n.child("properties"); props != nil {
			for _, p := range props.items {
				r.xmlProperty(c, p, data, root.space, "")
			}
		}
		if comps := n.child("components"); comps != nil {
			for _, x := range comps.items {
				queue = append(queue, todo{x, &c.comps})
			}
		}
	}
	return r.result(top, true)
}

// dropForeign removes what another namespace put inside a property element:
// only whole elements beside the properties are carried (RFC 6321 section 4.1).
func (r *formReader) dropForeign(property *xnode, space string) {
	for stack := []*xnode{property}; len(stack) > 0; {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, a := range n.attrs {
			// Namespace declarations and xml: attributes belong to XML itself.
			switch a.Name.Space {
			case "", "xmlns", "http://www.w3.org/XML/1998/namespace":
			default:
				r.defect(DefectForeignContent, n.start)
			}
		}
		n.items = slices.DeleteFunc(n.items, func(c *xnode) bool {
			if c.space == space {
				stack = append(stack, c)
				return false
			}
			r.defect(DefectForeignContent, c.start)
			return true
		})
	}
}

func (r *formReader) xmlProperty(c *fcomp, n *xnode, data []byte, space, group string) {
	// An element of another namespace is kept whole (RFC 6351 section 6).
	if n.space != space {
		if n.end > n.start {
			raw := strings.TrimSpace(string(data[n.start:n.end]))
			c.props = append(c.props, &fprop{name: "xml", group: group, typ: "text", values: []fvalue{{s: raw}}})
		}
		return
	}
	if !validName(n.name) {
		r.defect(DefectMalformedStructure, n.start)
		return
	}
	r.dropForeign(n, space)
	p := &fprop{name: lowerASCII(n.name), group: group}
	var fields []*xnode
	for _, x := range n.items {
		if x.space == space && x.name == "parameters" {
			for _, q := range x.items {
				var values []string
				for _, v := range q.items {
					values = append(values, v.str())
				}
				if name := lowerASCII(q.name); name == "group" && len(values) > 0 {
					p.group = values[0]
				} else if len(values) > 0 {
					p.params = append(p.params, fparam{name, values})
				}
			}
			continue
		}
		fields = append(fields, x)
	}
	if len(fields) == 0 {
		r.defect(DefectMissingValueElement, n.start)
		return
	}
	if names := structuredNames[p.name]; names != nil && slices.Contains(names, fields[0].name) {
		v := fvalue{kind: vStruct, fields: make([][]string, len(names))}
		last := 0
		for _, x := range fields {
			if i := slices.Index(names, x.name); i >= 0 {
				v.fields[i] = append(v.fields[i], x.str())
				last = max(last, i)
			}
		}
		// Trailing fields that may be left out are.
		if p.name != "n" && p.name != "adr" {
			v.fields = v.fields[:last+1]
		}
		for i := range v.fields {
			if v.fields[i] == nil {
				v.fields[i] = []string{""}
			}
		}
		p.typ = "text"
		if p.name == "geo" {
			p.typ = "float"
		}
		if p.name == "clientpidmap" {
			p.typ = "text"
		}
		p.values = []fvalue{v}
		c.props = append(c.props, p)
		return
	}
	if p.name == "org" && len(fields) > 1 {
		v := fvalue{kind: vStruct}
		for _, x := range fields {
			v.fields = append(v.fields, []string{x.str()})
		}
		p.typ, p.values = "text", []fvalue{v}
		c.props = append(c.props, p)
		return
	}
	p.typ = fields[0].name
	// The element names which form of date the value takes.
	if c.name == "vcard" && (p.name == "bday" || p.name == "anniversary") && (p.typ == "date" || p.typ == "date-time" || p.typ == "time") {
		if p.typ == "time" {
			fields[0].text = append([]byte("T"), fields[0].text...)
		}
		p.typ = "date-and-or-time"
	}
	for _, x := range fields {
		if x.name != fields[0].name {
			r.defect(DefectMixedValueTypes, x.start)
		}
		v := fvalue{s: x.str()}
		switch {
		case p.typ == "recur":
			v = fvalue{kind: vRecur}
			at := map[string]int{}
			for _, q := range x.items {
				name := lowerASCII(q.name)
				if i, ok := at[name]; ok {
					v.parts[i].values = append(v.parts[i].values, q.str())
					continue
				}
				at[name] = len(v.parts)
				v.parts = append(v.parts, fparam{name, []string{q.str()}})
			}
		case p.typ == "period":
			v = fvalue{kind: vPeriod}
			for _, q := range x.items {
				if q.name == "start" {
					v.s = q.str()
				} else {
					v.s2 = q.str()
				}
			}
		}
		p.values = append(p.values, v)
	}
	c.props = append(c.props, p)
}
