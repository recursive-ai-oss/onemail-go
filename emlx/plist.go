package emlx

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// Bounds on a property list. Mail's are a few hundred bytes.
const (
	maxPlistBytes  = 1 << 20
	maxPlistDepth  = 32
	maxPlistValues = 100_000
)

// ErrPlist is returned for bytes that are not an XML property list, and for a
// value that cannot be written as one.
var ErrPlist = errors.New("emlx: not an XML property list")

// ParsePlist reads an XML property list. A dictionary becomes a map[string]any,
// an array []any, and the other elements string, int64 (uint64 above its
// range), float64, bool, time.Time and []byte. Of a key repeated in a
// dictionary the last value counts.
//
// The document type declaration is ignored: nothing is fetched and no entity of
// its own is expanded. Binary property lists are not read. A list over 1 MiB,
// 32 levels or 100,000 values gives an [item.LimitError].
func ParsePlist(data []byte) (any, error) {
	if len(data) > maxPlistBytes {
		return nil, &item.LimitError{Limit: "property list size", Max: maxPlistBytes}
	}
	p := plistParser{d: xml.NewDecoder(bytes.NewReader(data))}
	return p.parse()
}

// container is a dictionary or array being read.
type container struct {
	dict   map[string]any
	array  []any
	key    string
	hasKey bool
}

type plistParser struct {
	d      *xml.Decoder
	stack  []*container
	values int
	root   any
	done   bool
}

// start returns the next start element, or ok false at an end element.
func (p *plistParser) next() (start xml.StartElement, ok bool, err error) {
	for {
		tok, err := p.d.Token()
		if err != nil {
			return start, false, ErrPlist
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, true, nil
		case xml.EndElement:
			return start, false, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return start, false, ErrPlist
			}
		}
	}
}

// text reads the content of an element that holds only text.
func (p *plistParser) text() (string, error) {
	var b strings.Builder
	for {
		tok, err := p.d.Token()
		if err != nil {
			return "", ErrPlist
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			return b.String(), nil
		case xml.StartElement:
			return "", ErrPlist
		}
	}
}

func (p *plistParser) add(v any) error {
	if len(p.stack) == 0 {
		p.root, p.done = v, true
		return nil
	}
	c := p.stack[len(p.stack)-1]
	if c.dict == nil {
		c.array = append(c.array, v)
		return nil
	}
	if !c.hasKey {
		return ErrPlist
	}
	c.dict[c.key], c.hasKey = v, false
	return nil
}

func (p *plistParser) parse() (any, error) {
	start, ok, err := p.next()
	if err != nil || !ok || start.Name.Local != "plist" {
		return nil, ErrPlist
	}
	for {
		start, ok, err := p.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(p.stack) == 0 {
				// The end of the plist element.
				if !p.done {
					return nil, ErrPlist
				}
				if err := p.trailing(); err != nil {
					return nil, err
				}
				return p.root, nil
			}
			c := p.stack[len(p.stack)-1]
			p.stack = p.stack[:len(p.stack)-1]
			var v any = c.dict
			if c.dict == nil {
				v = c.array
			} else if c.hasKey {
				return nil, ErrPlist
			}
			if err := p.add(v); err != nil {
				return nil, err
			}
			continue
		}
		if p.done {
			return nil, ErrPlist
		}
		name := start.Name.Local
		if name == "key" {
			if len(p.stack) == 0 {
				return nil, ErrPlist
			}
			c := p.stack[len(p.stack)-1]
			if c.dict == nil || c.hasKey {
				return nil, ErrPlist
			}
			if c.key, err = p.text(); err != nil {
				return nil, err
			}
			c.hasKey = true
			continue
		}
		if p.values++; p.values > maxPlistValues {
			return nil, &item.LimitError{Limit: "property list values", Max: maxPlistValues}
		}
		if name == "dict" || name == "array" {
			if len(p.stack) >= maxPlistDepth {
				return nil, &item.LimitError{Limit: "property list depth", Max: maxPlistDepth}
			}
			c := &container{array: []any{}}
			if name == "dict" {
				c = &container{dict: map[string]any{}}
			}
			p.stack = append(p.stack, c)
			continue
		}
		text, err := p.text()
		if err != nil {
			return nil, err
		}
		v, err := scalar(name, text)
		if err != nil {
			return nil, err
		}
		if err := p.add(v); err != nil {
			return nil, err
		}
	}
}

// trailing accepts only white space and comments after the list.
func (p *plistParser) trailing() error {
	for {
		tok, err := p.d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrPlist
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return ErrPlist
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				return ErrPlist
			}
		}
	}
}

func scalar(name, text string) (any, error) {
	switch name {
	case "string":
		return text, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	text = strings.TrimSpace(text)
	switch name {
	case "integer":
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			return v, nil
		}
		if v, err := strconv.ParseUint(text, 10, 64); err == nil {
			return v, nil
		}
	case "real":
		if v, err := strconv.ParseFloat(text, 64); err == nil {
			return v, nil
		}
	case "date":
		if v, err := time.Parse(time.RFC3339, text); err == nil {
			return v.UTC(), nil
		}
	case "data":
		if v, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(text), "")); err == nil {
			return v, nil
		}
	}
	return nil, ErrPlist
}

const plistHead = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

// MarshalPlist writes v as an XML property list. It takes the types
// [ParsePlist] returns and int; dictionary keys are written in order. Text
// that XML cannot hold, a value of another type or nesting over 32 levels is
// refused with [ErrPlist].
func MarshalPlist(v any) ([]byte, error) {
	b, err := appendPlist([]byte(plistHead), v, 0)
	if err != nil {
		return nil, err
	}
	return append(b, "</plist>\n"...), nil
}

// appendPlist recurses, to no more than maxPlistDepth.
func appendPlist(b []byte, v any, depth int) ([]byte, error) {
	var err error
	switch v := v.(type) {
	case map[string]any:
		if depth >= maxPlistDepth {
			return nil, ErrPlist
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		b = append(b, "<dict>\n"...)
		for _, k := range keys {
			if b, err = appendText(b, "key", k); err == nil {
				b, err = appendPlist(b, v[k], depth+1)
			}
			if err != nil {
				return nil, err
			}
		}
		return append(b, "</dict>\n"...), nil
	case []any:
		if depth >= maxPlistDepth {
			return nil, ErrPlist
		}
		b = append(b, "<array>\n"...)
		for _, e := range v {
			if b, err = appendPlist(b, e, depth+1); err != nil {
				return nil, err
			}
		}
		return append(b, "</array>\n"...), nil
	case string:
		return appendText(b, "string", v)
	case bool:
		if v {
			return append(b, "<true/>\n"...), nil
		}
		return append(b, "<false/>\n"...), nil
	case int:
		return appendText(b, "integer", strconv.Itoa(v))
	case int64:
		return appendText(b, "integer", strconv.FormatInt(v, 10))
	case uint64:
		return appendText(b, "integer", strconv.FormatUint(v, 10))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, ErrPlist
		}
		return appendText(b, "real", strconv.FormatFloat(v, 'g', -1, 64))
	case time.Time:
		return appendText(b, "date", v.UTC().Format("2006-01-02T15:04:05Z"))
	case []byte:
		return appendText(b, "data", base64.StdEncoding.EncodeToString(v))
	}
	return nil, ErrPlist
}

func appendText(b []byte, element, text string) ([]byte, error) {
	if !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff
	}) {
		return nil, ErrPlist
	}
	b = append(append(append(b, '<'), element...), '>')
	var escaped bytes.Buffer
	if err := xml.EscapeText(&escaped, []byte(text)); err != nil {
		return nil, err
	}
	b = append(b, escaped.Bytes()...)
	return append(append(append(b, "</"...), element...), ">\n"...), nil
}
