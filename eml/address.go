package eml

import (
	"bytes"
	"strings"

	"recursiveai.org/go/onemail/item"
)

type tokenKind byte

const (
	tokAtom    tokenKind = 'a'
	tokQuoted  tokenKind = '"'
	tokComment tokenKind = '('
	// Any other kind is the special character itself.
)

type token struct {
	kind       tokenKind
	start, end int
	// space is set when white space or a comment came before.
	space bool
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// skipComment returns the end of the comment opening at i.
func skipComment(b []byte, i int) int {
	for depth := 0; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(b)
}

// closingQuote returns the index of the quote closing the string at i, or -1.
func closingQuote(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

// tokenize appends the tokens of b to out, which lets a caller lend room for
// the few that a field usually has.
func tokenize(out []token, b []byte, f *found) []token {
	space := false
	for i := 0; i < len(b); {
		c := b[i]
		if isSpace(c) {
			space = true
			i++
			continue
		}
		t := token{kind: tokenKind(c), start: i, end: i + 1, space: space}
		switch c {
		case '(':
			t.kind, t.end = tokComment, skipComment(b, i)
		case '"':
			if q := closingQuote(b, i); q >= 0 {
				t.kind, t.end = tokQuoted, q+1
			} else {
				// An open quote ends where an address begins.
				f.add(DefectUnterminatedQuote, i)
				t.kind, t.end = tokQuoted, len(b)
				if lt := bytes.IndexByte(b[i:], '<'); lt >= 0 {
					t.end = i + lt
				}
			}
		case '[':
			t.kind, t.end = tokAtom, len(b)
			if e := bytes.IndexByte(b[i:], ']'); e >= 0 {
				t.end = i + e + 1
			}
		case '<', '>', ':', ';', ',', '@':
		default:
			t.kind = tokAtom
			for t.end < len(b) && !isSpace(b[t.end]) && !isSpecial(b[t.end]) {
				t.end++
			}
		}
		out = append(out, t)
		space = t.kind == tokComment
		i = t.end
	}
	return out
}

// isSpecial reports the characters that end an atom.
func isSpecial(c byte) bool {
	switch c {
	case '(', ')', '<', '>', ':', ';', ',', '@', '"', '[':
		return true
	}
	return false
}

// unquote returns the content of a quoted string or comment token.
func unquote(b []byte, t token) []byte {
	s := b[t.start+1 : t.end]
	close := byte('"')
	if t.kind == tokComment {
		close = ')'
	}
	if len(s) > 0 && s[len(s)-1] == close {
		s = s[:len(s)-1]
	}
	if bytes.IndexByte(s, '\\') < 0 {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		out = append(out, s[i])
	}
	return out
}

func isWord(k tokenKind) bool { return k == tokAtom || k == tokQuoted }

type addressParser struct {
	b []byte
	f found
}

// name decodes a display name.
func (p *addressParser) name(tokens []token) string {
	var lent [96]byte
	raw := lent[:0]
	at := -1
	for _, t := range tokens {
		if t.kind == tokComment {
			continue
		}
		if at < 0 {
			at = t.start
		} else if t.space {
			raw = append(raw, ' ')
		}
		if t.kind != tokQuoted {
			raw = append(raw, p.b[t.start:t.end]...)
			continue
		}
		s := unquote(p.b, t)
		if bytes.Contains(s, []byte("=?")) {
			p.f.add(DefectAmbiguousEncodedWordInQuotedString, t.start)
		}
		raw = append(raw, s...)
	}
	var f found
	name := decodeWords(raw, &f)
	for _, d := range f {
		p.f.add(d.Code, max(at, 0))
	}
	return strings.TrimSpace(name)
}

// addrSpec joins the tokens of an address, without comments or white space
// around "@" and ".".
func (p *addressParser) addrSpec(tokens []token, at int) string {
	var lent [96]byte
	out := lent[:0]
	var previous token
	ats := 0
	for _, t := range tokens {
		if t.kind == tokComment {
			continue
		}
		if t.kind == '@' {
			ats++
		}
		text := p.b[t.start:t.end]
		// Two words with neither "." nor "@" between them, as in a"."@x.
		if len(out) > 0 && !t.space && isWord(t.kind) && isWord(previous.kind) &&
			text[0] != '.' && out[len(out)-1] != '.' {
			p.f.add(DefectInvalidAddressSyntax, t.start)
		}
		if len(out) > 0 && t.space && t.kind != '@' && previous.kind != '@' &&
			text[0] != '.' && out[len(out)-1] != '.' {
			out = append(out, ' ')
			p.f.add(DefectInvalidAddressSyntax, t.start)
		}
		out = append(out, text...)
		previous = t
	}
	addr := eightBit(out, at, &p.f)
	local, domain, _ := strings.Cut(addr, "@")
	if i := strings.LastIndexByte(addr, '@'); i >= 0 {
		local, domain = addr[:i], addr[i+1:]
	}
	switch {
	case addr == "":
		p.f.add(DefectEmptyAddress, at)
	case ats > 1:
		p.f.add(DefectInvalidAddressSyntax, at)
	case domain == "":
		p.f.add(DefectMissingDomain, at)
	case !strings.HasPrefix(local, `"`) && (strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..")):
		p.f.add(DefectObsoleteLocalPart, at)
	}
	return addr
}

func indexKind(tokens []token, kind tokenKind) int {
	for i, t := range tokens {
		if t.kind == kind {
			return i
		}
	}
	return -1
}

// mailboxes reads one element of a list.
func (p *addressParser) mailboxes(tokens []token, out []item.Address) []item.Address {
	first := len(out)
	comment := ""
	for _, t := range tokens {
		if t.kind == tokComment {
			comment = strings.TrimSpace(decodeWords(unquote(p.b, t), &p.f))
		}
	}
	lt := indexKind(tokens, '<')
	switch {
	case lt >= 0:
		for lt >= 0 {
			name := p.name(tokens[:lt])
			at := tokens[lt].start
			inside := tokens[lt+1:]
			tokens = nil
			if gt := indexKind(inside, '>'); gt >= 0 {
				inside, tokens = inside[:gt], inside[gt+1:]
			} else {
				p.f.add(DefectUnclosedAngle, at)
			}
			// RFC 5322 section 4.4: a route before the address is ignored.
			if colon := indexKind(inside, ':'); colon >= 0 && len(inside) > 0 && inside[0].kind == '@' {
				p.f.add(DefectObsoleteRoute, at)
				inside = inside[colon+1:]
			}
			out = append(out, item.Address{Name: name, Addr: p.addrSpec(inside, at)})
			if lt = indexKind(tokens, '<'); lt >= 0 {
				p.f.add(DefectAmbiguousAdjacentAngleAddrs, tokens[lt].start)
			}
		}
		for _, t := range tokens {
			if t.kind != tokComment {
				p.f.add(DefectUnparsedAddressText, t.start)
			}
		}
	default:
		var words []token
		for _, t := range tokens {
			if t.kind != tokComment {
				words = append(words, t)
			}
		}
		if len(words) == 0 {
			return out
		}
		// Words in front of a bare address are taken for its name.
		start := 0
		if at := indexKind(words, '@'); at > 0 {
			start = at - 1
			for start > 0 && (!words[start].space && isWord(words[start-1].kind) ||
				p.b[words[start].start] == '.' || p.b[words[start-1].end-1] == '.') {
				start--
			}
		}
		var name string
		if start > 0 {
			name = p.name(words[:start])
			p.f.add(DefectMissingAngleBrackets, words[0].start)
		}
		out = append(out, item.Address{Name: name, Addr: p.addrSpec(words[start:], words[0].start)})
	}
	if comment != "" && len(out) == first+1 && out[first].Name == "" {
		out[first].Name = comment
	}
	return out
}

// ParseAddresses reads the value of an address field. It accepts what real mail
// holds, including unquoted commas in names and missing angle brackets, and
// reports each such reading once. Offsets are into b.
func ParseAddresses(b []byte) ([]Address, []item.Defect) {
	p := addressParser{b: b}
	var lent [16]token
	tokens := tokenize(lent[:0], b, &p.f)
	var out []Address
	var group *Address
	add := func(element []token) {
		for _, a := range p.mailboxes(element, nil) {
			if group != nil {
				group.Members = append(group.Members, a)
			} else {
				out = append(out, Address{Name: a.Name, Addr: a.Addr})
			}
		}
	}
	// "Doe, John <j@x>": words with neither "@" nor "<" before a comma belong
	// to the name of the address after it. pending is where they start.
	pending := -1
	start, angle := 0, false
	for i := 0; i <= len(tokens); i++ {
		var kind tokenKind
		if i < len(tokens) {
			kind = tokens[i].kind
		}
		switch {
		case kind == '<':
			angle = true
		case kind == '>':
			angle = false
		case angle && i < len(tokens):
		case kind == ':' && group == nil && indexKind(tokens[start:i], '@') < 0:
			out = append(out, Address{Name: p.name(tokens[start:i]), Group: true})
			group = &out[len(out)-1]
			start, pending = i+1, -1
		case kind == ',' || kind == ';' || i == len(tokens):
			from := start
			if pending >= 0 {
				from = pending
			}
			element := tokens[start:i]
			switch {
			case kind == ',' && len(element) > 0 && indexKind(element, '@') < 0 && indexKind(element, '<') < 0 && laterAngle(tokens[i+1:]):
				pending = from
			default:
				if from != start {
					if indexKind(element, '<') >= 0 {
						p.f.add(DefectAmbiguousUnquotedCommaInPhrase, tokens[from].start)
						element = tokens[from:i]
					} else {
						add(tokens[from : start-1])
					}
				}
				pending = -1
				add(element)
			}
			start = i + 1
			if kind == ';' {
				if group != nil {
					group = nil
				} else if i+1 < len(tokens) {
					p.f.add(DefectUnparsedAddressText, tokens[i+1].start)
					return out, p.f
				}
			}
		}
	}
	return out, p.f
}

// laterAngle reports whether the list goes on to an address in angle brackets
// before any bare one. It looks a bounded way ahead.
func laterAngle(tokens []token) bool {
	for _, t := range tokens[:min(len(tokens), 32)] {
		switch t.kind {
		case '<':
			return true
		case '@', ';', ':':
			return false
		}
	}
	return false
}
