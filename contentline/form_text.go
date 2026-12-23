package contentline

import (
	"slices"
	"strings"

	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/item"
)

// formWriter turns a document into the model, noting what is lost.
type formWriter struct {
	losses item.LossReport
	index  map[item.Code]int
}

var (
	unescapeBreaks = strings.NewReplacer(`\n`, "\n", `\N`, "\n")
	escapeBreaks   = strings.NewReplacer("\n", `\n`, "\r", `\n`)
	oneLine        = strings.NewReplacer("\r\n", `\n`, "\r", `\n`, "\n", `\n`, "\x00", "")
)

func (w *formWriter) lose(code item.Code, path string) {
	if i, ok := w.index[code]; ok {
		w.losses[i].Count++
		return
	}
	if w.index == nil {
		w.index = map[item.Code]int{}
	}
	w.index[code] = len(w.losses)
	w.losses = append(w.losses, item.Loss{Name: path, Kind: item.LossApproximated, Code: code,
		Reason: "the form cannot carry it as it was", Count: 1})
}

// report gives the losses, the family being that of the document written.
func (w *formWriter) report(card bool) item.LossReport {
	family := item.FamilyICalendar
	if card {
		family = item.FamilyVCard
	}
	for i := range w.losses {
		w.losses[i].Family = family
	}
	return w.losses
}

func (w *formWriter) name(s, path string) string {
	if s != ascii.UpperASCII(s) {
		w.lose(LossNameCase, path)
	}
	return strings.ToLower(s)
}

func folded(raw []byte) bool {
	for i := 0; i+1 < len(raw); i++ {
		if (raw[i] == '\n' || raw[i] == '\r') && isWSP(raw[i+1]) {
			return true
		}
	}
	return false
}

// A loss is named by the path to its first occurrence. Every part of a path is
// bounded, because one is made for every property and a component's name can be
// as long as the file.
const maxStepBytes, maxPathBytes = 64, 512

func join(path, name string) string {
	if len(path) >= maxPathBytes {
		return path
	}
	if len(name) > maxStepBytes {
		name = strings.ToValidUTF8(name[:maxStepBytes], "") + "…"
	}
	if path == "" {
		return name
	}
	return path + "/" + name
}

// model converts the document. Top-level lines that are not components have no
// place in the forms.
func (w *formWriter) model(d *Document) []*fcomp {
	type frame struct {
		c       *Component
		out     *fcomp
		path    string
		card    bool
		version string
	}
	var top []*fcomp
	var stack []frame
	enter := func(c *Component, path string) *fcomp {
		f := frame{c: c, out: &fcomp{name: w.name(c.Name(), path)}}
		f.path = join(path, f.out.name)
		if f.card = f.out.name == "vcard"; f.card {
			if v := c.Property("VERSION"); v != nil {
				f.version = strings.TrimSpace(v.value)
			}
		}
		if c.begin.raw != nil && folded(c.begin.raw) {
			w.lose(LossFolding, f.path)
		}
		stack = append(stack, f)
		return f.out
	}
	for _, it := range d.Root.items {
		switch x := it.(type) {
		case *Property:
			w.lose(LossLineNotCarried, "")
		case *Component:
			top = append(top, enter(x, ""))
			// Walk the component with its own stack, in order.
			pos := []int{0}
			for len(stack) > 0 {
				f := stack[len(stack)-1]
				i := pos[len(pos)-1]
				if i >= len(f.c.items) {
					stack, pos = stack[:len(stack)-1], pos[:len(pos)-1]
					continue
				}
				pos[len(pos)-1]++
				switch y := f.c.items[i].(type) {
				case *Component:
					if f.card {
						w.lose(LossComponentNotCarried, f.path)
						continue
					}
					f.out.comps = append(f.out.comps, enter(y, f.path))
					pos = append(pos, 0)
				case *Property:
					if y.kind != LineProperty {
						w.lose(LossLineNotCarried, f.path)
						continue
					}
					if len(f.out.comps) > 0 {
						w.lose(LossItemOrder, f.path)
					}
					if y.raw != nil && folded(y.raw) {
						w.lose(LossFolding, f.path)
					}
					f.out.props = append(f.out.props, w.property(y, f.path, f.card, f.version))
				}
			}
		}
	}
	return top
}

func (w *formWriter) property(p *Property, path string, card bool, version string) *fprop {
	out := &fprop{group: p.group}
	path = join(path, strings.ToLower(p.name[:min(len(p.name), maxStepBytes+1)]))
	out.name = w.name(p.name, path)

	var valueParam string
	var bareTypes []string
	seen := map[string]int{}
	for _, q := range p.params {
		name := strings.ToLower(q.Name)
		if ascii.UpperASCII(q.Name) != q.Name {
			w.lose(LossNameCase, path)
		}
		values := slices.Clone(q.Values)
		if values == nil {
			switch {
			case !card:
				values = []string{""}
			case encodingName(q.Name) != encNone:
				continue // the transfer encoding, handled below
			default:
				w.lose(LossBareParameterAsType, path)
				bareTypes = append(bareTypes, q.Name)
				continue
			}
		}
		if name == "value" && len(values) > 0 && valueParam == "" {
			valueParam = strings.ToLower(values[0])
			continue
		}
		if splitParams[name] {
			var split []string
			for _, v := range values {
				split = append(split, strings.Split(v, ",")...)
			}
			values = split
		}
		if card && name == "label" {
			// RFC 6350 section 6.3.1 writes a label's line breaks as "\n".
			for i, v := range values {
				values[i] = unescapeBreaks.Replace(v)
			}
		}
		if i, ok := seen[name]; ok {
			w.lose(LossDuplicateParameterMerged, path)
			old := &out.params[i]
			old.values = append(old.values, values...)
			continue
		}
		seen[name] = len(out.params)
		out.params = append(out.params, fparam{name, values})
	}
	if len(bareTypes) > 0 {
		if t := out.param("type"); t != nil {
			t.values = append(bareTypes, t.values...)
		} else {
			out.params = append(out.params, fparam{"type", bareTypes})
		}
	}

	raw := p.value
	enc := encodingName(p.Encoding())
	typ := defaultType(card, out.name, version)
	if out.param("charset") != nil {
		w.lose(LossCharsetRemoved, path)
		out.removeParam("charset")
	}
	switch {
	case enc == encQP:
		raw = strings.ReplaceAll(p.Decoded(), "\r\n", "\n")
		// Line breaks of the decoded text become escapes, to be read as the
		// other values are.
		raw = escapeBreaks.Replace(raw)
		w.lose(LossTransferEncodingRemoved, path)
		out.removeParam("encoding")
	case enc == encBase64 && card:
		data := strings.Join(strings.Fields(raw), "")
		media := "application/octet-stream"
		if t := out.param("type"); t != nil {
			for _, v := range t.values {
				low := strings.ToLower(v)
				if low == "pref" || low == "home" || low == "work" {
					continue
				}
				switch {
				case strings.Contains(low, "/"):
					media = low
				case out.name == "photo" || out.name == "logo":
					media = "image/" + strings.Replace(low, "jpg", "jpeg", 1)
				case out.name == "sound":
					media = "audio/" + low
				default:
					media = "application/" + low
				}
				break
			}
		}
		w.lose(LossInlineBinaryAsDataURI, path)
		out.removeParam("encoding")
		out.typ, out.values = "uri", []fvalue{{s: "data:" + media + ";base64," + data}}
		return out
	}

	if valueParam != "" {
		switch {
		case !card && valueParam == typ, card && valueParam == typ:
			w.lose(LossRedundantValueParameter, path)
		}
		if typ = valueParam; typ == "uri" || typ == "url" {
			typ = "uri"
		}
	}
	if !card {
		if enc == encBase64 && (out.name == "attach" || valueParam == "" && strings.HasPrefix(out.name, "x-") || valueParam == "binary") {
			if valueParam != "binary" {
				w.lose(LossAmbiguousValueType, path)
			}
			typ = "binary"
		} else if typ == "binary" {
			w.lose(LossAmbiguousValueType, path)
			out.params = append(out.params, fparam{"encoding", []string{"BASE64"}})
		}
		if typ == "date-time" && valueParam == "" && icalDateTime[out.name] {
			if t, ok := ParseTime(strings.SplitN(raw, ",", 2)[0], ""); ok && t.Kind == TimeDate {
				w.lose(LossAmbiguousValueType, path)
				typ = "date"
			}
		}
	}
	// A card's TZ may be written as an offset.
	if card && out.name == "tz" && valueParam == "" {
		if _, ok := ParseUTCOffset(strings.ReplaceAll(raw, ":", "")); ok {
			typ = "utc-offset"
		}
	}
	if values, ok := w.values(raw, out.name, typ, path, card, version); ok {
		out.typ, out.values = typ, values
		return out
	}
	// A value that is not of its type is carried as written.
	w.lose(LossValueNotRepresentable, path)
	out.typ, out.values = "unknown", []fvalue{{s: raw}}
	if valueParam != "" {
		out.params = append(out.params, fparam{"value", []string{ascii.UpperASCII(valueParam)}})
	}
	return out
}

func (w *formWriter) values(raw, name, typ, path string, card bool, version string) ([]fvalue, bool) {
	semicolons := !card && (name == "geo" && typ == "float" || name == "request-status")
	fields, structured := cardStructured[name]
	if card {
		structured = structured && typ == "text" || name == "geo" && typ == "float"
	} else {
		structured = semicolons
	}
	if structured {
		parts := SplitEscaped(raw, ';')
		if len(parts) < fields {
			w.lose(LossStructuredPadded, path)
			for len(parts) < fields {
				parts = append(parts, "")
			}
		}
		v := fvalue{kind: vStruct}
		for _, part := range parts {
			items := []string{part}
			if name == "n" || name == "adr" {
				items = SplitEscaped(part, ',')
			}
			for i := range items {
				if typ == "float" {
					n, ok := canonicalNumber(items[i], true)
					if !ok {
						return nil, false
					}
					items[i] = n
				} else {
					items[i] = UnescapeText(items[i])
				}
			}
			v.fields = append(v.fields, items)
		}
		if typ == "float" && len(v.fields) != 2 {
			return nil, false
		}
		return []fvalue{v}, true
	}
	parts := []string{raw}
	if card && cardMulti[name] || !card && icalMulti[name] {
		parts = SplitEscaped(raw, ',')
	}
	var out []fvalue
	for _, s := range parts {
		v, ok := typedValue(s, typ, card)
		if !ok {
			return nil, false
		}
		if card && version == "2.1" && typ == "text" {
			v.s = unescape(s, `\;`, true)
		}
		out = append(out, v)
	}
	return out, true
}

// document turns the model back into content lines.
// The second result counts the values whose line breaks had to be escaped.
func document(top []*fcomp) (*Document, int) {
	d := New()
	type frame struct {
		in  *fcomp
		out *Component
	}
	var stack []frame
	broken := 0
	add := func(parent *Component, in *fcomp) {
		name := ascii.UpperASCII(in.name)
		c := &Component{
			begin: &Property{kind: LineProperty, name: "BEGIN", value: name, offset: -1},
			end:   &Property{kind: LineProperty, name: "END", value: name, offset: -1},
		}
		parent.append(c)
		version := ""
		if name == "VCARD" {
			for _, p := range in.props {
				if p.name == "version" && len(p.values) > 0 {
					version = p.values[0].s
				}
			}
		}
		for _, p := range in.props {
			if line, escaped := textProperty(p, name == "VCARD", version); line != nil {
				if escaped {
					broken++
				}
				c.append(line)
			}
		}
		stack = append(stack, frame{in, c})
	}
	for _, in := range top {
		add(d.Root, in)
		// Children are added in order; the list grows as they are.
		for i := 0; i < len(stack); i++ {
			for _, child := range stack[i].in.comps {
				add(stack[i].out, child)
			}
		}
		stack = stack[:0]
	}
	return d, broken
}

// textValue writes one value of a type as it stands in a content line.
func textValue(v fvalue, typ string, card bool, version string) string {
	switch v.kind {
	case vStruct:
		fields := make([]string, len(v.fields))
		for i, f := range v.fields {
			items := slices.Clone(f)
			for j := range items {
				if typ == "text" {
					items[j] = EscapeText(items[j])
				}
			}
			fields[i] = strings.Join(items, ",")
		}
		return strings.Join(fields, ";")
	case vRecur:
		// FREQ is written first (RFC 5545 section 3.3.10).
		var parts, rest []string
		for _, p := range v.parts {
			values := strings.Join(p.values, ",")
			if p.name == "until" {
				values = basicDateTime(values)
			}
			part := ascii.UpperASCII(p.name) + "=" + values
			if p.name == "freq" {
				parts = append(parts, part)
			} else {
				rest = append(rest, part)
			}
		}
		slices.Reverse(parts) // as when each was put before the last
		return strings.Join(append(parts, rest...), ";")
	case vPeriod:
		end := v.s2
		if !strings.ContainsAny(end, "Pp") {
			end = basicDateTime(end)
		}
		return basicDateTime(v.s) + "/" + end
	}
	switch typ {
	case "date", "date-time", "date-and-or-time", "timestamp":
		return basicDateTime(v.s)
	case "time", "utc-offset":
		return strings.ReplaceAll(v.s, ":", "")
	case "text":
		if card && version == "2.1" {
			return EscapeText21(v.s)
		}
		return EscapeText(v.s)
	case "boolean":
		return ascii.UpperASCII(v.s)
	}
	return v.s
}

// textProperty makes the content line of a property, and reports whether a raw
// line break in its value had to be escaped.
func textProperty(p *fprop, card bool, version string) (*Property, bool) {
	name := ascii.UpperASCII(p.name)
	if !checkToken(name, ". \"=,") || name == "" || name == "BEGIN" || name == "END" {
		return nil, false
	}
	line := &Property{kind: LineProperty, name: name, offset: -1}
	if checkToken(p.group, ". \"=,") {
		line.group = p.group
	}
	add := func(name string, values ...string) {
		if q := (Param{Name: ascii.UpperASCII(name), Values: values}); checkParam(q) == nil {
			line.params = append(line.params, q)
		}
	}
	def := defaultType(card, p.name, version)
	typ := p.typ
	if typ == "" {
		typ = def
	}
	var parts []string
	for _, v := range p.values {
		parts = append(parts, textValue(v, typ, card, version))
	}
	value := strings.Join(parts, ",")

	// Inline data of the older cards goes back to base64.
	if card && (version == "2.1" || version == "3.0") && typ == "uri" {
		if head, data, ok := strings.Cut(value, ";base64,"); ok && len(head) > 5 && equalFold(head[:5], "data:") {
			if version == "2.1" {
				add("ENCODING", "BASE64")
			} else {
				add("ENCODING", "b")
			}
			_, sub, _ := strings.Cut(head[5:], "/")
			if p.param("type") == nil && sub != "" && sub != "octet-stream" {
				add("TYPE", ascii.UpperASCII(sub))
			}
			value, typ = data, def
		}
	}
	// An offset in a TZ needs no VALUE; base64 data says what it is.
	writeValue := typ != def && typ != "unknown" && !(card && p.name == "tz" && typ == "utc-offset")
	if card && (p.name == "bday" || p.name == "anniversary") && (typ == "date" || typ == "date-time" || typ == "time") {
		writeValue = false
	}
	if writeValue {
		add("VALUE", valueName(typ, card))
	}
	for _, q := range p.params {
		if q.name != "group" {
			values := q.values
			if card && q.name == "label" {
				values = slices.Clone(values)
				for i, v := range values {
					values[i] = strings.ReplaceAll(v, "\n", `\n`)
				}
			}
			add(q.name, values...)
		}
	}
	if typ == "binary" && p.param("encoding") == nil {
		add("ENCODING", "BASE64")
	}
	if card && version == "2.1" && strings.Contains(value, `\n`) {
		// vCard 2.1 can only hold a line break in quoted-printable.
		text := strings.ReplaceAll(unescape(value, `;`, true), "\n", "\r\n")
		value = EncodeQuotedPrintable([]byte(text))
		add("ENCODING", "QUOTED-PRINTABLE")
		add("CHARSET", "UTF-8")
	}
	escaped := strings.ContainsAny(value, "\r\n")
	value = oneLine.Replace(value)
	line.value = value
	return line, escaped
}

func valueName(typ string, card bool) string {
	if card {
		return typ
	}
	return ascii.UpperASCII(typ)
}
