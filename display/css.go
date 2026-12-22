package display

import (
	"strings"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onehtml/css"
)

// Style sheets are never copied. They are parsed, and each selector, property
// and value that is allowed is written again from its decoded tokens, so that
// escapes and comments hide nothing from the checks and cannot change what a
// browser reads.

const (
	maxSelectors = 500 // in one rule
	maxFunctions = 16  // nested in one value
)

var properties = set(`color opacity background background-attachment background-clip background-color
	background-image background-origin background-position background-position-x background-position-y
	background-repeat background-size border border-bottom border-bottom-color border-bottom-left-radius
	border-bottom-right-radius border-bottom-style border-bottom-width border-collapse border-color border-image
	border-image-outset border-image-repeat border-image-slice border-image-source border-image-width border-left
	border-left-color border-left-style border-left-width border-radius border-right border-right-color
	border-right-style border-right-width border-spacing border-style border-top border-top-color
	border-top-left-radius border-top-right-radius border-top-style border-top-width border-width outline
	outline-color outline-offset outline-style outline-width box-shadow box-sizing margin margin-bottom margin-left
	margin-right margin-top padding padding-bottom padding-left padding-right padding-top width height min-width
	min-height max-width max-height font font-family font-feature-settings font-kerning font-size font-size-adjust
	font-stretch font-style font-variant font-weight line-height letter-spacing word-spacing text-align
	text-align-last text-decoration text-decoration-color text-decoration-line text-decoration-style
	text-decoration-thickness text-indent text-justify text-overflow text-shadow text-transform
	text-underline-offset white-space word-break word-wrap overflow-wrap hyphens line-break tab-size direction
	unicode-bidi writing-mode vertical-align list-style list-style-image list-style-position list-style-type
	table-layout caption-side empty-cells display visibility float clear overflow overflow-x overflow-y flex
	flex-basis flex-direction flex-flow flex-grow flex-shrink flex-wrap order justify-content justify-items
	justify-self align-content align-items align-self gap row-gap column-gap grid-gap grid-template-columns
	grid-template-rows grid-column grid-row column-count column-width columns`)

var faceProperties = set(`font-family src font-style font-weight font-stretch font-display unicode-range`)

var functions = set(`rgb rgba hsl hsla hwb lab lch oklab oklch color calc min max clamp linear-gradient
	radial-gradient conic-gradient repeating-linear-gradient repeating-radial-gradient repeating-conic-gradient`)

var (
	pseudoClasses = set(`hover focus active visited link first-child last-child only-child first-of-type
		last-of-type only-of-type empty checked disabled enabled focus-within focus-visible`)
	pseudoElements = set(`first-line first-letter before after selection marker`)
	nthClasses     = set(`nth-child nth-last-child nth-of-type nth-last-of-type`)
)

// cssIdent and cssString write a name and a string with no "<", which could
// end the style element.
func cssIdent(s string) string {
	return strings.ReplaceAll(css.SerializeIdent(s), `\<`, `\3C `)
}

func cssString(s string) string {
	return strings.ReplaceAll(css.SerializeString(s), "<", `\3C `)
}

// maxStyleAttribute is the longest style attribute that [Text] reads.
const maxStyleAttribute = 100_000

func cssOptions() []css.ParseOption {
	return []css.ParseOption{css.WithMaxInput(-1), css.WithMaxNesting(64)}
}

// takeCSS counts CSS bytes against the limit.
func (s *sanitizer) takeCSS(n int) bool {
	if n > s.o.limits.MaxCSS-s.cssIn {
		s.cssIn = s.o.limits.MaxCSS
		s.limit("style")
		return false
	}
	s.cssIn += n
	return true
}

// styleSheet returns the rules of a style element that applies on screen.
func styleSheet(n onehtml.Node) (string, bool) {
	if t, ok := n.Get("type"); ok && t != "" && asciiLower(strings.TrimSpace(t)) != "text/css" {
		return "", false
	}
	if m, ok := n.Get("media"); ok {
		if m = asciiLower(strings.TrimSpace(m)); m != "" && m != "all" && m != "screen" {
			return "", false
		}
	}
	return n.TextContent(), true
}

// collectFaces notes the font families the message declares, so that they and
// the references to them can be renamed: a font face applies to the whole page
// and must not replace one of the host's.
func (s *sanitizer) collectFaces(root onehtml.Node) {
	budget := s.o.limits.MaxCSS
	for n := range root.Descendants() {
		if n.Kind() != onehtml.ElementNode || n.Name() != "style" || n.Namespace() != onehtml.HTML {
			continue
		}
		text, ok := styleSheet(n)
		if !ok || len(text) > budget || !strings.ContainsAny(text, "@\\") {
			continue
		}
		budget -= len(text)
		tree, err := css.ParseStylesheet(text, cssOptions()...)
		if err != nil {
			continue
		}
		for rule := range tree.Nodes() {
			if rule.Kind() != css.NodeAtRule || asciiLower(rule.Name()) != "font-face" {
				continue
			}
			for d := range rule.Children() {
				if d.Kind() == css.NodeDeclaration && asciiLower(d.Name()) == "font-family" {
					if name, ok := familyName(values(d.Value())); ok {
						if s.faces == nil {
							s.faces = map[string]bool{}
						}
						s.faces[asciiLower(name)] = true
					}
				}
			}
		}
	}
}

func (s *sanitizer) styleElement(n onehtml.Node) {
	text, ok := styleSheet(n)
	if !ok {
		s.change(ElementRemoved, "style")
		return
	}
	// A copied element brings its content again, so this is bounded by the
	// same limit.
	if !s.takeCSS(len(text)) {
		return
	}
	tree, err := css.ParseStylesheet(text, cssOptions()...)
	if err != nil {
		s.change(CSSRuleRemoved, "style sheet")
		return
	}
	for rule := range tree.Nodes() {
		if len(s.css) > s.o.limits.MaxOutput {
			s.limit("output")
			return
		}
		s.css = s.rule(s.css, rule)
	}
}

// rule writes a top-level rule, or nothing when it is not allowed.
func (s *sanitizer) rule(b []byte, rule css.Node) []byte {
	switch rule.Kind() {
	case css.NodeQualifiedRule:
		return s.styleRule(b, rule)
	case css.NodeAtRule:
	default:
		return b
	}
	name := asciiLower(rule.Name())
	switch name {
	case "media":
		query, ok := mediaQuery(values(rule.Prelude()))
		if !ok || !rule.HasBlock() {
			break
		}
		var inner []byte
		for r := range rule.Children() {
			if r.Kind() == css.NodeQualifiedRule {
				inner = s.styleRule(inner, r)
			} else {
				s.change(CSSRuleRemoved, "@media")
			}
		}
		if len(inner) == 0 {
			return b
		}
		return append(append(append(append(b, "@media "...), query...), '{'), append(inner, '}')...)
	case "font-face":
		var decls []byte
		var family, src bool
		for d := range rule.Children() {
			if d.Kind() != css.NodeDeclaration {
				continue
			}
			property := asciiLower(d.Name())
			value, ok := "", false
			switch {
			case property == "font-family":
				var n string
				if n, ok = familyName(values(d.Value())); ok {
					value, family = cssString(namePrefix+n), true
				}
			case faceProperties[property]:
				value, ok = s.value(values(d.Value()), KindFont, "@font-face", 0)
				src = src || ok && property == "src" && strings.Contains(value, "url(")
			}
			if !ok {
				s.change(CSSDeclarationRemoved, property)
				continue
			}
			decls = append(append(append(append(decls, property...), ':'), value...), ';')
		}
		if !family || !src {
			break
		}
		return append(append(append(b, "@font-face{"...), decls...), '}')
	case "import":
		for _, v := range values(rule.Prelude()) {
			t := v.Token()
			target := ""
			switch {
			case t.Kind == css.TokenString || t.Kind == css.TokenURL:
				target = t.Value
			case v.Kind() == css.ValueFunction && asciiLower(t.Value) == "url":
				for _, a := range values(v.Children()) {
					if a.Token().Kind == css.TokenString {
						target = a.Token().Value
					}
				}
			}
			if u, form := classify(target); form == urlRemote {
				s.reference(u, KindStylesheet, Removed, "@import")
				break
			}
		}
	}
	s.change(CSSRuleRemoved, "@"+name)
	return b
}

func (s *sanitizer) styleRule(b []byte, rule css.Node) []byte {
	var selectors []string
	parts := rule.Prelude().Split()
	if len(parts) > maxSelectors {
		parts = parts[:maxSelectors]
		s.limit("selectors")
	}
	for _, p := range parts {
		if sel, ok := scopedSelector(values(p.Trim())); ok {
			selectors = append(selectors, sel)
		}
	}
	if len(selectors) == 0 {
		s.change(CSSRuleRemoved, "selector")
		return b
	}
	var decls []byte
	for d := range rule.Children() {
		if d.Kind() != css.NodeDeclaration {
			s.change(CSSRuleRemoved, "nested rule")
			continue
		}
		decls = s.declaration(decls, d)
	}
	if len(decls) == 0 {
		return b
	}
	b = append(b, strings.Join(selectors, ",")...)
	b = append(b, '{')
	b = append(b, decls[:len(decls)-1]...)
	return append(b, '}')
}

// styleAttribute returns the allowed declarations of a style attribute.
func (s *sanitizer) styleAttribute(text string) string {
	if !s.takeCSS(len(text)) {
		return ""
	}
	tree, err := css.ParseBlockContents(text, cssOptions()...)
	if err != nil {
		s.change(CSSDeclarationRemoved, "style")
		return ""
	}
	var b []byte
	for d := range tree.Nodes() {
		if d.Kind() != css.NodeDeclaration {
			s.change(CSSDeclarationRemoved, "style")
			continue
		}
		b = s.declaration(b, d)
		if len(b) > s.o.limits.MaxOutput {
			s.limit("output")
			break
		}
	}
	if len(b) == 0 {
		return ""
	}
	return string(b[:len(b)-1])
}

// declaration appends "property:value;" when both are allowed.
func (s *sanitizer) declaration(b []byte, d css.Node) []byte {
	property := asciiLower(d.Name())
	if !properties[property] {
		s.change(CSSDeclarationRemoved, property)
		return b
	}
	vs := values(d.Value())
	kind := KindBackground
	if strings.HasPrefix(property, "list-style") {
		kind = KindImage
	}
	var value string
	var ok bool
	if s.faces != nil && (property == "font-family" || property == "font") {
		value, ok = s.familyValue(vs, property == "font")
	} else {
		value, ok = s.value(vs, kind, "css url()", 0)
	}
	if !ok || value == "" {
		s.change(CSSDeclarationRemoved, property)
		return b
	}
	b = append(append(append(b, property...), ':'), value...)
	if d.Important() {
		b = append(b, " !important"...)
	}
	return append(b, ';')
}

func values(l css.ComponentValues) []css.ComponentValue {
	out := make([]css.ComponentValue, 0, l.Len())
	for v := range l.All() {
		out = append(out, v)
	}
	return out
}

// value writes a property value from its tokens. Anything that is not in the
// small vocabulary of values rejects the whole declaration. Tokens are
// separated by spaces, so that no two can be read as one.
func (s *sanitizer) value(vs []css.ComponentValue, kind ResourceKind, where string, depth int) (string, bool) {
	var b strings.Builder
	prev := css.TokenWhitespace
	spaced := true
	for _, v := range vs {
		t := v.Token()
		var text string
		switch v.Kind() {
		case css.ValueToken:
			switch t.Kind {
			case css.TokenWhitespace:
				spaced = true
				continue
			case css.TokenIdent:
				text = cssIdent(t.Value)
			case css.TokenNumber:
				text = t.Repr
			case css.TokenPercentage:
				text = t.Repr + "%"
			case css.TokenDimension:
				// A unit that starts like an exponent would change the number.
				if !onlyBytes(t.Unit, "", 16) || t.Unit[0]|0x20 == 'e' && len(t.Unit) > 1 && t.Unit[1] >= '0' && t.Unit[1] <= '9' {
					return "", false
				}
				text = t.Repr + t.Unit
			case css.TokenHash:
				text = "#" + strings.TrimPrefix(cssIdent("h"+t.Value), "h")
			case css.TokenString:
				if !t.Terminated {
					return "", false
				}
				text = cssString(t.Value)
			case css.TokenUnicodeRange:
				if kind != KindFont {
					return "", false
				}
				text = v.String()
			case css.TokenComma:
				text = ","
			case css.TokenDelim:
				switch t.Value {
				case "/", "+", "-", "*":
					text = t.Value
				default:
					return "", false
				}
			case css.TokenURL:
				u, ok := s.load(t.Value, kind, where)
				if !ok {
					return "", false
				}
				text = "url(" + cssString(u) + ")"
			default:
				return "", false
			}
		case css.ValueFunction:
			name := asciiLower(t.Value)
			switch {
			case name == "url" || name == "format" && kind == KindFont:
				var arg []css.ComponentValue
				for _, a := range values(v.Children()) {
					if a.Token().Kind != css.TokenWhitespace {
						arg = append(arg, a)
					}
				}
				if len(arg) != 1 || arg[0].Token().Kind != css.TokenString {
					return "", false
				}
				u := arg[0].Token().Value
				if name == "url" {
					var ok bool
					if u, ok = s.load(u, kind, where); !ok {
						return "", false
					}
				}
				text = name + "(" + cssString(u) + ")"
			case functions[name] && depth < maxFunctions:
				inner, ok := s.value(values(v.Children()), kind, where, depth+1)
				if !ok {
					return "", false
				}
				text = name + "(" + inner + ")"
			default:
				return "", false
			}
		case css.ValueBlock:
			// A parenthesis glued to a value reads as a function name to some
			// tokenisers, so only one that stands apart is kept.
			if t.Kind != css.TokenLParen || depth == 0 || depth >= maxFunctions ||
				!spaced && prev != css.TokenComma && prev != css.TokenDelim {
				return "", false
			}
			inner, ok := s.value(values(v.Children()), kind, where, depth+1)
			if !ok {
				return "", false
			}
			text = "(" + inner + ")"
		}
		if b.Len() > 0 && t.Kind != css.TokenComma {
			b.WriteByte(' ')
		}
		b.WriteString(text)
		if b.Len() > s.o.limits.MaxOutput {
			return "", false
		}
		prev, spaced = t.Kind, false
	}
	return b.String(), true
}

// familyName reads one font family name: a string or a run of identifiers.
func familyName(vs []css.ComponentValue) (string, bool) {
	var words []string
	for _, v := range vs {
		switch t := v.Token(); {
		case v.Kind() != css.ValueToken:
			return "", false
		case t.Kind == css.TokenWhitespace:
		case t.Kind == css.TokenIdent:
			words = append(words, t.Value)
		case t.Kind == css.TokenString && len(words) == 0 && len(vs) <= 3:
			return t.Value, true
		default:
			return "", false
		}
	}
	return strings.Join(words, " "), len(words) > 0
}

// familyValue writes a font-family list, or a font shorthand, with the names of
// the message's own faces prefixed.
func (s *sanitizer) familyValue(vs []css.ComponentValue, shorthand bool) (string, bool) {
	var out []string
	start := 0
	for i := 0; i <= len(vs); i++ {
		if i < len(vs) && vs[i].Token().Kind != css.TokenComma {
			continue
		}
		part := vs[start:i]
		start = i + 1
		// The shorthand's first item starts with style and size, which stay.
		from := 0
		if shorthand && len(out) == 0 {
			for j, v := range part {
				switch t := v.Token(); t.Kind {
				case css.TokenDimension, css.TokenPercentage, css.TokenNumber:
					from = j + 1
				case css.TokenDelim:
					if t.Value == "/" {
						from = j + 2
						for from <= len(part) && from > 0 && part[from-1].Token().Kind == css.TokenWhitespace {
							from++
						}
					}
				}
			}
		}
		from = min(from, len(part))
		head, ok := s.value(part[:from], KindFont, "font", 0)
		if !ok {
			return "", false
		}
		var tail string
		if name, is := familyName(part[from:]); is && s.faces[asciiLower(name)] {
			tail = cssString(namePrefix + name)
		} else if tail, ok = s.value(part[from:], KindFont, "font", 0); !ok {
			return "", false
		}
		out = append(out, strings.TrimSpace(head+" "+tail))
	}
	return strings.Join(out, ","), true
}

// mediaQuery writes a plain media query list.
func mediaQuery(vs []css.ComponentValue) (string, bool) {
	var b []string
	nested := 0
	var write func(vs []css.ComponentValue) bool
	write = func(vs []css.ComponentValue) bool {
		for _, v := range vs {
			t := v.Token()
			switch {
			case v.Kind() == css.ValueBlock && t.Kind == css.TokenLParen && nested < 4:
				nested++
				b = append(b, "(")
				if !write(values(v.Children())) {
					return false
				}
				b = append(b, ")")
				nested--
			case v.Kind() != css.ValueToken:
				return false
			case t.Kind == css.TokenWhitespace:
			case t.Kind == css.TokenIdent:
				b = append(b, cssIdent(t.Value))
			case t.Kind == css.TokenNumber:
				b = append(b, t.Repr)
			case t.Kind == css.TokenDimension && onlyBytes(t.Unit, "", 16):
				b = append(b, t.Repr+t.Unit)
			case t.Kind == css.TokenColon:
				b = append(b, ":")
			case t.Kind == css.TokenComma:
				b = append(b, ",")
			case t.Kind == css.TokenDelim && (t.Value == "/" || t.Value == ">" || t.Value == "="):
				b = append(b, t.Value)
			default:
				return false
			}
		}
		return true
	}
	if len(vs) > 256 || !write(vs) || len(b) == 0 {
		return "", false
	}
	// The spaces keep a "(" after a word from making a function of it.
	return strings.Join(b, " "), true
}

// compound is one compound selector being rebuilt.
type compound struct {
	combinator string // before it: " ", ">", "+" or "~"
	name       string // type selector or "*"
	simple     strings.Builder
	root       bool // html, body or :root
	element    bool // has a pseudo-element, so it must be last
}

func (c *compound) empty() bool { return c.name == "" && c.simple.Len() == 0 && !c.root }

// scopedSelector rebuilds a selector and confines it to the message's box. It
// reports false for a selector that uses anything not allowed.
func scopedSelector(vs []css.ComponentValue) (string, bool) {
	if len(vs) == 0 || len(vs) > 128 {
		return "", false
	}
	list := []*compound{{}}
	combinator := ""
	for i := 0; i < len(vs); i++ {
		v := vs[i]
		t := v.Token()
		if v.Kind() == css.ValueToken && t.Kind == css.TokenWhitespace {
			if combinator == "" {
				combinator = " "
			}
			continue
		}
		if v.Kind() == css.ValueToken && t.Kind == css.TokenDelim && (t.Value == ">" || t.Value == "+" || t.Value == "~") {
			if combinator != "" && combinator != " " {
				return "", false
			}
			combinator = t.Value
			continue
		}
		if combinator != "" {
			last := list[len(list)-1]
			if last.empty() || last.element {
				return "", false
			}
			list = append(list, &compound{combinator: combinator})
			combinator = ""
		}
		c := list[len(list)-1]
		used, ok := c.add(vs[i:], false)
		if !ok {
			return "", false
		}
		i += used - 1
	}
	if list[len(list)-1].empty() || combinator != "" && combinator != " " {
		return "", false
	}
	// The body's children are the children of the inner div, so html, body and
	// :root at the start name that div. They cannot match anywhere else.
	var b strings.Builder
	b.WriteString("." + scopeClass)
	i := 0
	for ; i < len(list) && list[i].root; i++ {
		if list[i].combinator == "+" || list[i].combinator == "~" {
			return "", false
		}
		b.WriteString(list[i].simple.String())
	}
	if i > 0 && i < len(list) && (list[i].combinator == "+" || list[i].combinator == "~") {
		return "", false
	}
	for _, c := range list[i:] {
		if c.root {
			return "", false
		}
		if c.combinator == "" {
			c.combinator = " "
		}
		b.WriteString(c.combinator + c.name + c.simple.String())
	}
	return b.String(), true
}

// add reads one simple selector from the start of vs and returns how many
// values it used.
func (c *compound) add(vs []css.ComponentValue, inNot bool) (int, bool) {
	v := vs[0]
	t := v.Token()
	if v.Kind() == css.ValueBlock {
		if t.Kind != css.TokenLBracket {
			return 0, false
		}
		sel, ok := attributeSelector(values(v.Children().Trim()))
		c.simple.WriteString(sel)
		return 1, ok && !c.element
	}
	if v.Kind() != css.ValueToken {
		return 0, false
	}
	first := c.name == "" && c.simple.Len() == 0 && !c.root
	switch t.Kind {
	case css.TokenIdent:
		name := asciiLower(t.Value)
		switch {
		case !first:
			return 0, false
		case name == "html" || name == "body":
			if inNot {
				c.name = name
			} else {
				c.root = true
			}
		default:
			c.name = cssIdent(t.Value)
		}
		return 1, true
	case css.TokenHash:
		if c.element {
			return 0, false
		}
		c.simple.WriteString("#" + cssIdent(namePrefix+t.Value))
		return 1, true
	case css.TokenDelim:
		switch {
		case t.Value == "*" && first:
			c.name = "*"
			return 1, true
		case t.Value == "." && len(vs) > 1 && vs[1].Token().Kind == css.TokenIdent && vs[1].Kind() == css.ValueToken && !c.element:
			c.simple.WriteString("." + cssIdent(namePrefix+vs[1].Token().Value))
			return 2, true
		}
	case css.TokenColon:
		if len(vs) < 2 || c.element {
			return 0, false
		}
		next := vs[1]
		if next.Token().Kind == css.TokenColon {
			if len(vs) < 3 || vs[2].Kind() != css.ValueToken || vs[2].Token().Kind != css.TokenIdent {
				return 0, false
			}
			name := asciiLower(vs[2].Token().Value)
			c.element = true
			c.simple.WriteString("::" + name)
			return 3, pseudoElements[name] && !inNot
		}
		name := asciiLower(next.Token().Value)
		switch {
		case next.Kind() == css.ValueToken && next.Token().Kind == css.TokenIdent:
			switch {
			case name == "root" && !inNot:
				if !first && !c.root {
					return 0, false
				}
				c.root = true
			case pseudoClasses[name]:
				c.simple.WriteString(":" + name)
			case pseudoElements[name] && !inNot: // the old one-colon form
				c.element = true
				c.simple.WriteString("::" + name)
			default:
				return 0, false
			}
			return 2, true
		case next.Kind() == css.ValueFunction && nthClasses[name]:
			n, ok := css.ParseAnPlusB(next.Children().Trim().String())
			c.simple.WriteString(":" + name + "(" + n.String() + ")")
			return 2, ok
		case next.Kind() == css.ValueFunction && name == "not" && !inNot:
			inner := &compound{}
			args := values(next.Children().Trim())
			for i := 0; i < len(args); {
				used, ok := inner.add(args[i:], true)
				if !ok {
					return 0, false
				}
				i += used
			}
			c.simple.WriteString(":not(" + inner.name + inner.simple.String() + ")")
			return 2, !inner.empty()
		}
	}
	return 0, false
}

// attributeSelector rebuilds the inside of "[...]". Selectors on class, id and
// style are not allowed: their values are rewritten.
func attributeSelector(vs []css.ComponentValue) (string, bool) {
	var ts []css.Token
	for _, v := range vs {
		if v.Kind() != css.ValueToken {
			return "", false
		}
		if t := v.Token(); t.Kind != css.TokenWhitespace {
			ts = append(ts, t)
		}
	}
	if len(ts) == 0 || ts[0].Kind != css.TokenIdent {
		return "", false
	}
	switch asciiLower(ts[0].Value) {
	case "class", "id", "style":
		return "", false
	}
	out := "[" + cssIdent(ts[0].Value)
	ts = ts[1:]
	if len(ts) == 0 {
		return out + "]", true
	}
	op := ""
	if ts[0].Kind == css.TokenDelim && strings.Contains("~|^$*", ts[0].Value) {
		op, ts = ts[0].Value, ts[1:]
	}
	if len(ts) < 2 || ts[0].Kind != css.TokenDelim || ts[0].Value != "=" ||
		ts[1].Kind != css.TokenIdent && ts[1].Kind != css.TokenString {
		return "", false
	}
	out += op + "=" + cssString(ts[1].Value)
	switch ts = ts[2:]; {
	case len(ts) == 0:
	case len(ts) == 1 && ts[0].Kind == css.TokenIdent && (asciiLower(ts[0].Value) == "i" || asciiLower(ts[0].Value) == "s"):
		out += " " + asciiLower(ts[0].Value)
	default:
		return "", false
	}
	return out + "]", true
}
