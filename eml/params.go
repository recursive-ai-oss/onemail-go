package eml

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

const (
	maxParams  = 1024
	maxSegment = 255
)

// Param is one parameter of a Content-Type or Content-Disposition value.
type Param struct {
	// Name is in lower case.
	Name string
	// Value is decoded: quoting, continuations, charsets (RFC 2231) and
	// encoded words are resolved.
	Value string
	// Charset and Language are those an RFC 2231 extended value states, and
	// Extended reports that it took that form.
	Charset, Language string
	Extended          bool
}

// Params are parameters in the order their names first appear. Names are
// unique.
type Params []Param

// Get returns the value of the named parameter, ignoring ASCII case, or "".
func (p Params) Get(name string) string {
	for _, q := range p {
		if strings.EqualFold(q.Name, name) {
			return q.Value
		}
	}
	return ""
}

type segment struct {
	number   int
	extended bool
	value    []byte
	at       int
}

type rawParam struct {
	// first is room for the one form most parameters have.
	first segment
	used  bool
	name  string
	// plain is the first name=value, whole the first name*=value.
	plain, whole *segment
	parts        []segment
}

// endOfSegment returns the index of the ";" that ends the part starting at i.
// A quote opens a string only where a value starts.
func endOfSegment(b []byte, i int) int {
	startOfValue := true
	for ; i < len(b); i++ {
		switch c := b[i]; {
		case c == ';':
			return i
		case c == '"' && startOfValue:
			if q := closingQuote(b, i); q >= 0 {
				i = q
			} else {
				return len(b)
			}
			startOfValue = false
		case c == '(' && startOfValue:
			i = skipComment(b, i) - 1
		case c == '=':
			startOfValue = true
		case !isSpace(c):
			startOfValue = false
		}
	}
	return len(b)
}

// stripComments removes the comments that stand apart from a value: after
// white space or at its start, with nothing but white space or more comments
// after them. "Report (1).pdf" keeps its parentheses.
func stripComments(v []byte) []byte {
	v = bytes.Trim(v, " \t\r\n")
	for len(v) > 0 && v[0] == '(' {
		v = bytes.TrimLeft(v[skipComment(v, 0):], " \t\r\n")
	}
	for i := 1; i < len(v); i++ {
		if v[i] != '(' || !isSpace(v[i-1]) {
			continue
		}
		j := i
		for j < len(v) && v[j] == '(' {
			j = skipComment(v, j)
			for j < len(v) && isSpace(v[j]) {
				j++
			}
		}
		if j == len(v) {
			return bytes.TrimRight(v[:i], " \t\r\n")
		}
		i = j - 1
	}
	return v
}

func percentDecode(v []byte, at int, f *found) []byte {
	out := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '%' {
			if h, ok := hexByte(v[i+1:]); ok {
				c = h
				i += 2
			} else {
				f.add(DefectInvalidParameterEscape, at)
			}
		}
		out = append(out, c)
	}
	return out
}

// extended decodes the segments of an RFC 2231 value.
func extended(parts []segment, f *found) string {
	var data []byte
	label, at := "", parts[0].at
	for i, s := range parts {
		v := s.value
		if i == 0 && s.extended {
			if fields := bytes.SplitN(v, []byte("'"), 3); len(fields) == 3 {
				label, v = string(fields[0]), fields[2]
			} else {
				f.add(DefectMalformedExtendedParameter, s.at)
			}
		}
		if s.extended {
			v = percentDecode(v, s.at, f)
		}
		data = append(data, v...)
	}
	// The segments are joined before decoding, so a split character survives.
	if label == "" {
		return eightBit(data, at, f)
	}
	return decodeLabel(label, data, at, f)
}

func (p *rawParam) value(f *found) string {
	if p.whole != nil || len(p.parts) > 0 {
		// The RFC 2231 form wins over a plain one wherever it stands.
		if p.plain != nil || p.whole != nil && len(p.parts) > 0 {
			f.add(DefectAmbiguousParameterForms, p.plain.offset(p.whole))
		}
		if len(p.parts) == 0 {
			return extended([]segment{*p.whole}, f)
		}
		slices.SortStableFunc(p.parts, func(a, b segment) int { return a.number - b.number })
		next := 0
		for i, s := range p.parts {
			switch {
			case i > 0 && s.number == p.parts[i-1].number:
				f.add(DefectDuplicateParameterSegment, s.at)
			case s.number != next:
				f.add(DefectAmbiguousParameterSegments, s.at)
			}
			next = s.number + 1
		}
		return extended(p.parts, f)
	}
	v := p.plain.value
	if bytes.Contains(v, []byte("=?")) {
		var w found
		text := decodeWords(v, &w)
		if text != string(v) {
			f.add(DefectAmbiguousEncodedWordInQuotedString, p.plain.at)
		}
		for _, d := range w {
			f.add(d.Code, p.plain.at)
		}
		return text
	}
	return eightBit(v, p.plain.at, f)
}

func (s *segment) offset(other *segment) int {
	if s != nil {
		return s.at
	}
	if other != nil {
		return other.at
	}
	return 0
}

// extendedSegment returns the segment that starts an extended value, or nil.
func (p *rawParam) extendedSegment() *segment {
	for i := range p.parts {
		if p.parts[i].number == 0 && p.parts[i].extended {
			return &p.parts[i]
		}
	}
	if len(p.parts) == 0 {
		return p.whole
	}
	return nil
}

// ParseParameters splits a Content-Type or Content-Disposition value into the
// leading value, in lower case, and its parameters. At most 1024 parameters are
// read.
func ParseParameters(b []byte) (value string, params Params, defects []item.Defect) {
	v := parseValue(b)
	for _, p := range v.params {
		decoded := Param{Name: p.name, Value: p.value(&v.defects)}
		if first := p.extendedSegment(); first != nil {
			decoded.Extended = true
			if fields := bytes.SplitN(first.value, []byte("'"), 3); len(fields) == 3 {
				decoded.Charset, decoded.Language = string(fields[0]), string(fields[1])
			}
		}
		params = append(params, decoded)
	}
	return v.value, params, v.defects
}

// keep returns a copy of s that lasts as long as p.
func (p *rawParam) keep(s segment) *segment {
	if !p.used {
		p.first, p.used = s, true
		return &p.first
	}
	c := s
	return &c
}

// structured is a value with its parameters not yet decoded.
type structured struct {
	value   string
	params  []*rawParam
	defects found
}

// boundary returns the boundary parameter as written: a delimiter line is
// matched byte for byte, so no charset or encoded word is decoded.
func (v *structured) boundary() ([]byte, bool) {
	for _, p := range v.params {
		if p.name != "boundary" {
			continue
		}
		if p.whole == nil && len(p.parts) == 0 {
			return p.plain.value, true
		}
		var ignored found
		return []byte(p.value(&ignored)), true
	}
	return nil, false
}

// headValue returns the value that stands before the parameters, in lower case,
// and where it ends.
func headValue(b []byte) (value string, end int) {
	end = endOfSegment(b, 0)
	first := stripComments(b[:end])
	// Comments may also stand around the "/" of a media type.
	if i := bytes.IndexByte(first, '('); i >= 0 {
		first = bytes.TrimRight(first[:i], " \t\r\n")
	}
	return strings.ToLower(string(first)), end
}

func parseValue(b []byte) (out structured) {
	f := &out.defects
	value, end := headValue(b)
	out.value = value
	var byName map[string]*rawParam
	count := 0
	for i := end + 1; i < len(b); i = end + 1 {
		end = endOfSegment(b, i)
		seg := b[i:end]
		if len(stripComments(seg)) == 0 {
			continue
		}
		if count++; count > maxParams {
			f.add(DefectTextLimitExceeded, i)
			break
		}
		name, v, ok := bytes.Cut(seg, []byte("="))
		name = stripComments(name)
		if !ok || len(name) == 0 {
			f.add(DefectInvalidParameter, i)
			continue
		}
		s := segment{number: -1, at: i}
		if v = bytes.TrimLeft(v, " \t\r\n"); len(v) > 0 && v[0] == '"' {
			t := token{kind: tokQuoted, end: len(v)}
			if q := closingQuote(v, 0); q >= 0 {
				t.end = q + 1
			} else {
				f.add(DefectUnterminatedQuote, i)
			}
			s.value = unquote(v, t)
		} else {
			s.value = stripComments(v)
		}
		// A folded quoted string keeps its spaces but not the line ending.
		if bytes.ContainsAny(s.value, "\r\n") {
			s.value = bytes.ReplaceAll(bytes.ReplaceAll(s.value, []byte("\r"), nil), []byte("\n"), nil)
		}
		key := strings.ToLower(string(name))
		if key, s.extended = strings.CutSuffix(key, "*"); s.extended {
			s.number = -1
		}
		if star := strings.LastIndexByte(key, '*'); star > 0 {
			if n, err := strconv.Atoi(key[star+1:]); err == nil && n >= 0 {
				if n > maxSegment {
					f.add(DefectTextLimitExceeded, i)
					continue
				}
				s.number, key = n, key[:star]
			}
		}
		var p *rawParam
		if byName != nil {
			p = byName[key]
		} else {
			for _, q := range out.params {
				if q.name == key {
					p = q
					break
				}
			}
		}
		if p == nil {
			p = &rawParam{name: key}
			if out.params == nil {
				out.params = make([]*rawParam, 0, 2)
			}
			out.params = append(out.params, p)
			// Many names are looked up in a map, so that they take linear time.
			if byName != nil {
				byName[key] = p
			} else if len(out.params) > 16 {
				byName = map[string]*rawParam{}
				for _, q := range out.params {
					byName[q.name] = q
				}
			}
		}
		switch {
		case s.number >= 0:
			p.parts = append(p.parts, s)
		case s.extended && p.whole == nil:
			p.whole = p.keep(s)
		case !s.extended && p.plain == nil:
			p.plain = p.keep(s)
		default:
			f.add(DefectDuplicateParameter, i)
		}
	}
	return out
}
