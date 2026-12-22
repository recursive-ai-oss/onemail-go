package display

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onehtml/css"
)

// attrShape says how an allowed attribute's value is checked.
type attrShape uint8

const (
	shapeText attrShape = iota + 1
	shapeNumber
	shapeColor
	shapeWord
	shapeFlag
	shapeNames // class, id and headers: prefixed
	shapeSizes
	shapeStyle
	shapeURL
)

var globalAttrs = map[string]attrShape{
	"class": shapeNames, "id": shapeNames, "headers": shapeNames, "style": shapeStyle,
	"title": shapeText, "alt": shapeText, "lang": shapeText, "face": shapeText, "summary": shapeText,
	"abbr": shapeText, "datetime": shapeText, "char": shapeText,
	"width": shapeNumber, "height": shapeNumber, "border": shapeNumber, "cellpadding": shapeNumber,
	"cellspacing": shapeNumber, "colspan": shapeNumber, "rowspan": shapeNumber, "hspace": shapeNumber,
	"vspace": shapeNumber, "size": shapeNumber, "span": shapeNumber, "start": shapeNumber, "value": shapeNumber,
	"bgcolor": shapeColor, "color": shapeColor, "bordercolor": shapeColor,
	"dir": shapeWord, "align": shapeWord, "valign": shapeWord, "scope": shapeWord, "rules": shapeWord,
	"frame": shapeWord, "clear": shapeWord,
	"nowrap": shapeFlag, "noshade": shapeFlag, "reversed": shapeFlag, "open": shapeFlag,
}

// shapeOf returns how an attribute of an element is checked, or 0 when it is
// not allowed there.
func shapeOf(tag, name string) attrShape {
	switch name {
	case "href":
		if tag == "a" {
			return shapeURL
		}
	case "src":
		if tag == "img" {
			return shapeURL
		}
	case "srcset":
		if tag == "img" || tag == "source" {
			return shapeURL
		}
	case "sizes":
		if tag == "img" || tag == "source" {
			return shapeSizes
		}
	case "type":
		if tag == "ol" || tag == "ul" || tag == "li" {
			return shapeWord
		}
	case "background":
		switch tag {
		case "table", "tr", "td", "th", "thead", "tbody", "tfoot":
			return shapeURL
		}
	default:
		return globalAttrs[name]
	}
	return 0
}

func allowedAttribute(tag, name string) bool { return shapeOf(tag, name) != 0 }

// onlyBytes reports whether s is not empty, at most max long and made of ASCII
// letters, digits and the extra bytes.
func onlyBytes(s, extra string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(extra, c) >= 0) {
			return false
		}
	}
	return true
}

func checkValue(shape attrShape, v string) (string, bool) {
	switch shape {
	case shapeText:
		return v, true
	case shapeNumber:
		t := strings.TrimSpace(v)
		n := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(t, "%"), "px"), "*")
		if n == "" && t == "*" {
			return t, true
		}
		if len(t) > 32 || !onlyBytes(n, "+-.", 32) {
			return "", false
		}
		if _, err := strconv.ParseFloat(n, 64); err != nil {
			return "", false
		}
		return t, true
	case shapeColor:
		t := strings.TrimSpace(v)
		return t, onlyBytes(strings.TrimPrefix(t, "#"), "", 32)
	case shapeWord:
		t := strings.TrimSpace(v)
		return t, onlyBytes(t, "_-", 20)
	case shapeFlag:
		return "", true
	case shapeSizes:
		return v, onlyBytes(v, " ():,.%+*/-", 256)
	}
	return "", false
}

func prefixNames(v string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(v, isHTMLSpace) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(namePrefix)
		b.WriteString(w)
	}
	return b.String()
}

func isHTMLSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' }

func (s *sanitizer) startTag(n onehtml.Node, tag string) {
	s.out = append(append(s.out, '<'), tag...)
	img := tag == "img"
	var style string
	var sources []string // the remote URLs of an image
	var width, height string
	link := "" // the href written
	for a := range n.Attrs() {
		name, value := a.Name(), a.Value()
		if !s.read(len(value)) {
			break
		}
		shape := shapeOf(tag, name)
		if shape == 0 || a.Namespace() != onehtml.NoNamespace {
			// These three are written by the sanitiser itself.
			if name != "rel" && name != "target" && name != "referrerpolicy" {
				s.change(AttributeRemoved, name)
			}
			continue
		}
		ok := true
		switch shape {
		case shapeNames:
			value = prefixNames(value)
			ok = value != ""
		case shapeStyle:
			value = s.styleAttribute(value)
			style = value
			if value == "" {
				continue
			}
		case shapeURL:
			switch name {
			case "href":
				value, ok = s.link(value)
				if ok {
					link = value
				}
			case "srcset":
				value, ok = s.srcset(value, &sources)
			case "background":
				value, ok = s.load(value, KindBackground, tag+" background")
			default:
				value, ok = s.load(value, KindImage, tag+" src")
				if u, form := classify(a.Value()); form == urlRemote {
					sources = append(sources, u)
				}
			}
		default:
			value, ok = checkValue(shape, value)
			if !ok {
				s.change(AttributeRemoved, name)
			}
		}
		if !ok {
			continue
		}
		switch name {
		case "width":
			width = value
		case "height":
			height = value
		}
		s.out = appendAttr(s.out, name, value)
	}
	if link != "" {
		s.out = append(s.out, ` rel="noopener noreferrer"`...)
		// A fragment stays in the message, so it needs no window of its own.
		if !s.o.sameWindow && !strings.HasPrefix(link, "#") {
			s.out = append(s.out, ` target="_blank"`...)
		}
	}
	if img {
		s.out = append(s.out, ` referrerpolicy="no-referrer"`...)
		s.track(sources, width, height, style)
	}
	s.out = append(s.out, '>')
}

// bodyAttributes carries what the body element says about the whole message to
// the inner div.
func (s *sanitizer) bodyAttributes(n onehtml.Node) {
	var style []string
	var class, dir, lang string
	for a := range n.Attrs() {
		name, value := a.Name(), a.Value()
		if !s.read(len(value)) {
			return
		}
		switch name {
		case "class":
			class = prefixNames(value)
		case "dir":
			dir, _ = checkValue(shapeWord, value)
		case "lang":
			lang = value
		case "style":
			if v := s.styleAttribute(value); v != "" {
				style = append(style, v)
			}
		case "bgcolor", "text":
			if c, ok := checkValue(shapeColor, value); ok {
				property := "color"
				if name == "bgcolor" {
					property = "background-color"
				}
				style = slices.Insert(style, 0, property+":"+legacyColor(c))
			}
		case "background":
			if u, ok := s.load(value, KindBackground, "body background"); ok {
				style = slices.Insert(style, 0, "background-image:url("+css.SerializeString(u)+")")
			}
		default:
			s.change(AttributeRemoved, name)
		}
	}
	s.body = s.body[:0]
	for _, a := range []attr{{"class", class}, {"dir", dir}, {"lang", lang}, {"style", strings.Join(style, ";")}} {
		if a.value != "" {
			s.body = append(s.body, a)
		}
	}
}

// legacyColor adds the "#" that HTML colour attributes may leave out.
func legacyColor(c string) string {
	if (len(c) == 3 || len(c) == 6) && strings.Trim(c, "0123456789abcdefABCDEF") == "" {
		return "#" + c
	}
	return c
}

// track records a remote image that looks like an open tracker.
func (s *sanitizer) track(urls []string, width, height, style string) {
	if len(urls) == 0 {
		return
	}
	tiny := func(v string) bool {
		v = strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(v, " !important")), "px")
		f, err := strconv.ParseFloat(v, 64)
		return err == nil && f <= 1
	}
	isTiny, hidden := tiny(width) || tiny(height), false
	// The style is the sanitiser's own serialisation: "name:value" joined by ";".
	for _, d := range strings.Split(style, ";") {
		name, value, _ := strings.Cut(d, ":")
		value = strings.TrimSpace(strings.TrimSuffix(value, " !important"))
		switch name {
		case "width", "height":
			isTiny = isTiny || tiny(value)
		case "display":
			hidden = hidden || asciiLower(value) == "none"
		case "visibility":
			hidden = hidden || asciiLower(value) == "hidden"
		case "opacity":
			f, err := strconv.ParseFloat(value, 64)
			hidden = hidden || err == nil && f == 0
		}
	}
	for _, u := range urls {
		var reasons []TrackingReason
		if isTiny {
			reasons = append(reasons, TinySize)
		}
		if hidden {
			reasons = append(reasons, HiddenImage)
		}
		lower := asciiLower(u)
		for _, p := range []string{"/track/open", "/wf/open", "/open.gif", "/open.aspx", "/pixel.gif", "/o.gif"} {
			if strings.Contains(lower, p) {
				reasons = append(reasons, KnownPattern)
				break
			}
		}
		if len(reasons) > 0 && len(s.res.Tracking) < s.o.limits.MaxReported {
			s.res.Tracking = append(s.res.Tracking, Tracker{u, reasons})
		}
	}
}
