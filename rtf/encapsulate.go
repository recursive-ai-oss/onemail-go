package rtf

import (
	"html"
	"strconv"
	"strings"
	"unicode/utf16"
)

// appendRTFText writes text as seven-bit RTF, with \par or \line for a line
// break as lineBreak says.
func appendRTFText(b []byte, s string, lineBreak string) []byte {
	const hexDigits = "0123456789abcdef"
	for i, r := range s {
		switch {
		case r == '\\' || r == '{' || r == '}':
			b = append(b, '\\', byte(r))
		case r == '\t':
			b = append(b, `\tab `...)
		case r == '\r' || r == '\n':
			if r != '\n' || i == 0 || s[i-1] != '\r' {
				b = append(b, lineBreak...)
			}
		case r < 0x20 || r == 0x7f:
			b = append(b, '\\', '\'', hexDigits[r>>4], hexDigits[r&15])
		case r < 0x7f:
			b = append(b, byte(r))
		case r <= 0xffff:
			b = appendUnit(b, uint16(r))
		default:
			hi, lo := utf16.EncodeRune(r)
			b = appendUnit(appendUnit(b, uint16(hi)), uint16(lo))
		}
	}
	return b
}

func appendUnit(b []byte, u uint16) []byte {
	b = append(b, `\u`...)
	b = strconv.AppendInt(b, int64(int16(u)), 10)
	return append(b, '?')
}

// EncapsulateText wraps plain text in RTF (MS-OXRTFEX section 2.1). Every line
// break (CR, LF or CR LF) reads back as CR LF; all else reads back exactly.
// Bytes that are not UTF-8 become U+FFFD.
func EncapsulateText(text string) []byte {
	b := make([]byte, 0, len(text)+len(text)/8+128)
	b = append(b, "{\\rtf1\\ansi\\ansicpg1252\\fromtext \\deff0{\\fonttbl{\\f0\\fmodern Courier New;}}\r\n\\pard\\plain\\f0\\fs20 "...)
	b = appendRTFText(b, text, "\\par\r\n")
	return append(b, '}')
}

// The HTMLTagParameter values of MS-OXRTFEX section 2.1.3.1.4.1.
const (
	tagInBody  = 0x0000
	tagInHead  = 0x0001
	tagInHTML  = 0x0002
	tagOutHTML = 0x0003
	tagInPara  = 0x0004
	tagClose   = 0x0008
)

type htmlWriter struct {
	b          []byte
	where      int
	inPara     bool
	noMoreTags bool // a search for a tag's end already failed
	noMoreEnds bool // the same for the end of a comment
}

func (w *htmlWriter) tag(param int, content string) {
	if w.inPara {
		param |= tagInPara
	}
	w.b = append(w.b, `{\*\htmltag`...)
	w.b = strconv.AppendInt(w.b, int64(param), 10)
	w.b = append(w.b, ' ')
	w.b = appendRTFText(w.b, content, `\par `)
	w.b = append(w.b, '}')
}

// EncapsulateHTML wraps HTML in RTF (MS-OXRTFEX section 2.1): markup goes into
// \htmltag groups and text stays visible to RTF readers. No formatting is
// produced; this does not convert HTML to RTF.
//
// Every line break reads back as CR LF; all else reads back exactly. Bytes
// that are not UTF-8 become U+FFFD.
func EncapsulateHTML(document string) []byte {
	w := htmlWriter{where: tagInBody}
	if hasElement(document, "html") {
		w.where = tagOutHTML
	}
	w.b = make([]byte, 0, len(document)*2+256)
	w.b = append(w.b, "{\\rtf1\\ansi\\ansicpg1252\\fromhtml1 \\deff0{\\fonttbl{\\f0\\fswiss Arial;}{\\f1\\fmodern Courier New;}}\r\n{\\*\\htmltag64}"...)
	for s := document; s != ""; {
		switch {
		case s[0] == '<':
			if n := w.markup(s); n > 0 {
				s = s[n:]
				continue
			}
		case s[0] == '&':
			if n := entityLength(s); n > 0 {
				entity := s[:n]
				if text := html.UnescapeString(entity); text != entity {
					w.tag(w.where, entity)
					w.b = append(w.b, `\htmlrtf `...)
					w.b = appendRTFText(w.b, text, `\line `)
					w.b = append(w.b, `\htmlrtf0 `...)
					s = s[n:]
					continue
				}
			}
		case s[0] == '\r' || s[0] == '\n':
			if strings.HasPrefix(s, "\r\n") {
				s = s[1:]
			}
			s = s[1:]
			w.tag(w.where, "\n")
			w.b = append(w.b, "\\htmlrtf  \\htmlrtf0\r\n"...)
			continue
		}
		// Visible text, up to what needs other handling. The first byte is
		// taken whatever it is.
		n := 1
		for n < len(s) && s[n] != '<' && s[n] != '&' && s[n] != '\r' && s[n] != '\n' {
			n++
		}
		w.b = appendRTFText(w.b, s[:n], "")
		s = s[n:]
	}
	return append(w.b, '}')
}

func hasElement(s, name string) bool {
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 || len(s)-i < len(name)+1 {
			return false
		}
		if strings.EqualFold(s[i+1:i+1+len(name)], name) {
			return true
		}
		s = s[i+1:]
	}
}

func entityLength(s string) int {
	for i := 1; i < len(s) && i <= 33; i++ {
		switch c := s[i]; {
		case c == ';':
			if i == 1 {
				return 0
			}
			return i + 1
		case !isLetter(c) && !isDigit(c) && c != '#':
			return 0
		}
	}
	return 0
}

// markup writes the tag, comment or declaration that s starts with and returns
// its length, or 0 when s starts with none that is complete.
func (w *htmlWriter) markup(s string) int {
	if strings.HasPrefix(s, "<!--") {
		if w.noMoreEnds {
			return 0
		}
		i := strings.Index(s[4:], "-->")
		if i < 0 {
			w.noMoreEnds = true
			return 0
		}
		w.tag(w.where, s[:i+7])
		return i + 7
	}
	if len(s) < 2 || w.noMoreTags || !isLetter(s[1]) && s[1] != '/' && s[1] != '!' && s[1] != '?' {
		return 0
	}
	n := tagLength(s)
	if n == 0 {
		w.noMoreTags = true
		return 0
	}
	closing := s[1] == '/'
	i := 1
	if closing {
		i = 2
	}
	j := i
	for j < n && (isLetter(s[j]) || isDigit(s[j])) {
		j++
	}
	name := ""
	if j-i <= 8 {
		name = strings.ToLower(s[i:j])
	}
	// A script or style element is markup as a whole.
	if !closing && (name == "script" || name == "style") && s[n-2] != '/' {
		if end := indexClosing(s[n:], name); end >= 0 {
			n += end
		} else {
			n = len(s)
		}
	}
	var kind int
	next, opensPara := -1, false // what holds after this tag
	switch name {
	case "html":
		kind = 0x10
		w.where = tagOutHTML
		if !closing {
			next = tagInHTML
		}
	case "head":
		kind = 0x20
		w.where = tagInHTML
		if !closing {
			next = tagInHead
		}
	case "body":
		kind = 0x30
		w.where = tagInHTML
		if !closing {
			next = tagInBody
		}
	case "p":
		kind = 0x40
		w.inPara = false
		if !closing {
			opensPara = true
		}
	case "div", "table", "tr", "td", "li", "ul", "ol":
		kind = 0x50
		if closing {
			kind = 0x60
		}
	case "br":
		kind = 0x70
	case "pre":
		kind = 0x80
	case "font", "b", "i", "u", "em", "strong", "span":
		kind = 0x90
	case "h1", "h2", "h3", "h4", "h5", "h6":
		kind = 0xa0
	case "title":
		kind = 0xb0
	case "plaintext":
		kind = 0xc0
	case "":
		if s[1] != '!' {
			kind = 0xf0
		}
	default:
		kind = 0xf0
	}
	if closing {
		kind |= tagClose
	}
	w.tag(kind|w.where, s[:n])
	if next >= 0 {
		w.where = next
	}
	if opensPara {
		w.inPara = true
	}
	return n
}

// tagLength returns the length of the tag s starts with, counting quoted
// attribute values, or 0 when it does not end.
func tagLength(s string) int {
	var quote byte
	afterEquals := false
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '>':
			return i + 1
		case afterEquals && (c == '"' || c == '\''):
			quote, afterEquals = c, false
		case c == '=':
			afterEquals = true
		case c != ' ' && c != '\t' && c != '\r' && c != '\n':
			afterEquals = false
		}
	}
	return 0
}

// indexClosing returns where "</name" first appears, ignoring case, or -1.
func indexClosing(s, name string) int {
	for at := 0; ; {
		i := strings.Index(s[at:], "</")
		if i < 0 {
			return -1
		}
		at += i
		if len(s)-at >= len(name)+2 && strings.EqualFold(s[at+2:at+2+len(name)], name) {
			return at
		}
		at += 2
	}
}
