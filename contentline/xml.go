package contentline

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

const (
	xCalSpace  = "urn:ietf:params:xml:ns:icalendar-2.0"
	xCardSpace = "urn:ietf:params:xml:ns:vcard-4.0"
)

// structuredNames are the element names of structured values.
var structuredNames = map[string][]string{
	"n":              {"surname", "given", "additional", "prefix", "suffix"},
	"adr":            {"pobox", "ext", "street", "locality", "region", "code", "country"},
	"gender":         {"sex", "identity"},
	"clientpidmap":   {"sourceid", "uri"},
	"geo":            {"latitude", "longitude"},
	"request-status": {"code", "description", "data"},
}

var paramTypes = map[string]string{
	"rsvp": "boolean", "delegated-from": "cal-address", "delegated-to": "cal-address", "member": "cal-address",
	"sent-by": "cal-address", "altrep": "uri", "dir": "uri", "geo": "uri", "pref": "integer", "language": "language-tag",
}

func xmlName(s string) bool {
	if s == "" || !(s[0] >= 'a' && s[0] <= 'z' || s[0] == '_') || strings.HasPrefix(s, "xml") && s != "xml" {
		return false
	}
	return strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-_.") == ""
}

func xmlChar(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000
}

type xmlWriter struct {
	b      bytes.Buffer
	form   *formWriter
	indent bool
	depth  int
	card   bool
}

func (w *xmlWriter) newline() {
	if w.indent && w.b.Len() > 0 {
		w.b.WriteByte('\n')
		for range min(w.depth, 64) {
			w.b.WriteString("  ")
		}
	}
}

func (w *xmlWriter) open(name string, attrs ...string) {
	w.newline()
	w.b.WriteString("<" + name)
	for i := 0; i+1 < len(attrs); i += 2 {
		w.b.WriteString(" " + attrs[i] + `="`)
		w.chars(attrs[i+1])
		w.b.WriteString(`"`)
	}
	w.b.WriteString(">")
	w.depth++
}

func (w *xmlWriter) close(name string) {
	w.depth--
	w.newline()
	w.b.WriteString("</" + name + ">")
}

func (w *xmlWriter) chars(s string) {
	for _, r := range s {
		if !xmlChar(r) {
			w.form.lose(LossInvalidXMLCharacter, "")
			r = utf8.RuneError
		}
		switch r {
		case '<':
			w.b.WriteString("&lt;")
		case '>':
			w.b.WriteString("&gt;")
		case '&':
			w.b.WriteString("&amp;")
		case '"':
			w.b.WriteString("&quot;")
		case '\r':
			w.b.WriteString("&#xD;")
		default:
			w.b.WriteRune(r)
		}
	}
}

func (w *xmlWriter) leaf(name, text string) {
	w.newline()
	if text == "" {
		w.b.WriteString("<" + name + "/>")
		return
	}
	w.b.WriteString("<" + name + ">")
	w.chars(text)
	w.b.WriteString("</" + name + ">")
}

func (w *xmlWriter) property(p *fprop, version, path string) {
	path = join(path, p.name)
	if w.card && p.name == "version" {
		w.form.lose(LossVersionNotCarried, path)
		return
	}
	if !xmlName(p.name) {
		w.form.lose(LossPropertyNotCarried, path)
		return
	}
	if p.name == "xml" && w.card && len(p.values) == 1 && wellFormedElement(p.values[0].s) {
		w.newline()
		w.b.WriteString(p.values[0].s)
		return
	}
	params, typ, values := slices.Clone(p.params), p.typ, p.values
	// xCard is vCard 4.0: write the older forms as that version does.
	if w.card && version != "4.0" {
		if p.name == "geo" && len(values) == 1 && values[0].kind == vStruct {
			f := values[0].fields
			typ, values = "uri", []fvalue{{s: "geo:" + strings.Join(f[0], "") + "," + strings.Join(f[1], "")}}
			w.form.lose(LossVersionSpecificForm, path)
		}
		for i, q := range params {
			if q.name != "type" {
				continue
			}
			rest := slices.DeleteFunc(slices.Clone(q.values), func(s string) bool { return equalFold(s, "pref") })
			if len(rest) == len(q.values) {
				continue
			}
			w.form.lose(LossVersionSpecificForm, path)
			params[i].values = rest
			if p.param("pref") == nil {
				params = append(params, fparam{"pref", []string{"1"}})
			}
		}
	}
	w.open(p.name)
	params = slices.DeleteFunc(params, func(q fparam) bool {
		if len(q.values) == 0 {
			return true
		}
		if !xmlName(q.name) {
			w.form.lose(LossParameterNotCarried, path)
			return true
		}
		return false
	})
	if len(params) > 0 {
		w.open("parameters")
		for _, q := range params {
			w.open(q.name)
			t := paramTypes[q.name]
			if t == "" {
				t = "text"
			}
			for _, v := range q.values {
				if t == "boolean" {
					v = lowerASCII(v)
				}
				w.leaf(t, v)
			}
			w.close(q.name)
		}
		w.close("parameters")
	}
	for _, v := range values {
		w.value(p.name, typ, v, path)
	}
	w.close(p.name)
}

func (w *xmlWriter) value(name, typ string, v fvalue, path string) {
	if w.card {
		// xCard writes dates, times and offsets in the basic form.
		switch typ {
		case "date-and-or-time", "date", "date-time", "time", "timestamp", "utc-offset":
			s := strings.ReplaceAll(v.s, ":", "")
			if typ != "utc-offset" && typ != "time" && !strings.HasPrefix(s, "T") {
				s = basicDateTime(v.s)
			}
			if typ == "date-and-or-time" {
				switch {
				case strings.HasPrefix(s, "T"):
					typ, s = "time", s[1:]
				case strings.Contains(s, "T"):
					typ = "date-time"
				default:
					typ = "date"
				}
			}
			w.leaf(typ, s)
			return
		}
	}
	if !xmlName(typ) {
		w.form.lose(LossTypeNameNotCarried, path)
		typ = "unknown"
	}
	switch v.kind {
	case vStruct:
		names := structuredNames[name]
		if names == nil {
			for _, f := range v.fields {
				w.leaf(typ, strings.Join(f, ","))
			}
			return
		}
		if len(v.fields) > len(names) {
			w.form.lose(LossExtraComponentsDropped, path)
		}
		for i, n := range names {
			switch {
			case i < len(v.fields):
				for _, s := range v.fields[i] {
					w.leaf(n, s)
				}
			case name == "n" || name == "adr":
				w.leaf(n, "")
			}
		}
	case vRecur:
		w.open(typ)
		for _, q := range v.parts {
			if !xmlName(q.name) {
				w.form.lose(LossParameterNotCarried, path)
				continue
			}
			for _, s := range q.values {
				w.leaf(q.name, s)
			}
		}
		w.close(typ)
	case vPeriod:
		w.open(typ)
		w.leaf("start", v.s)
		if strings.ContainsAny(v.s2, "Pp") {
			w.leaf("duration", v.s2)
		} else {
			w.leaf("end", v.s2)
		}
		w.close(typ)
	default:
		w.leaf(typ, v.s)
	}
}

// XCal writes the calendar components as xCal (RFC 6321).
func (d *Document) XCal(opts ...FormOption) ([]byte, item.LossReport) { return d.xml(false, opts) }

// XCard writes the cards as xCard (RFC 6351), which is vCard 4.0.
func (d *Document) XCard(opts ...FormOption) ([]byte, item.LossReport) { return d.xml(true, opts) }

func (d *Document) xml(card bool, opts []FormOption) ([]byte, item.LossReport) {
	cfg := newFormConfig(opts)
	form := &formWriter{}
	w := &xmlWriter{form: form, indent: cfg.indent, card: card}
	root, space := "icalendar", xCalSpace
	if card {
		root, space = "vcards", xCardSpace
	}
	w.open(root, "xmlns", space)
	type frame struct {
		c       *fcomp
		next    int
		wrapped bool
	}
	open := func(c *fcomp, path string) {
		w.open(c.name)
		if card {
			version := ""
			for _, p := range c.props {
				if p.name == "version" && len(p.values) > 0 {
					version = p.values[0].s
				}
			}
			// Grouped properties that follow one another share an element.
			group := ""
			for _, p := range c.props {
				if p.group != group {
					if group != "" {
						w.close("group")
					}
					if group = p.group; group != "" {
						w.open("group", "name", group)
					}
				}
				w.property(p, version, path)
			}
			if group != "" {
				w.close("group")
			}
			return
		}
		if len(c.props) > 0 {
			w.open("properties")
			for _, p := range c.props {
				if p.group != "" {
					form.lose(LossGroupNotCarried, path)
				}
				w.property(p, "", path)
			}
			w.close("properties")
		}
	}
	for _, top := range form.model(d) {
		if (top.name == "vcard") != card || !xmlName(top.name) {
			form.lose(LossComponentNotCarried, join("", top.name))
			continue
		}
		open(top, join("", top.name))
		stack := []frame{{c: top}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.next < len(f.c.comps) {
				c := f.c.comps[f.next]
				f.next++
				if card || !xmlName(c.name) {
					form.lose(LossComponentNotCarried, join("", c.name))
					continue
				}
				if !f.wrapped {
					f.wrapped = true
					w.open("components")
				}
				open(c, join("", c.name))
				stack = append(stack, frame{c: c})
				continue
			}
			if f.wrapped {
				w.close("components")
			}
			w.close(f.c.name)
			stack = stack[:len(stack)-1]
		}
	}
	w.close(root)
	return w.b.Bytes(), form.report(card)
}
