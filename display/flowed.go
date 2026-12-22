package display

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxQuoteDepth is the deepest nesting of quotations written; deeper quoting
// is shown at this depth.
const maxQuoteDepth = 32

// maxLink is the longest run of address characters that is made a link.
const maxLink = 4096

// Paragraph is one paragraph of a format=flowed body (RFC 3676), or one fixed
// line.
type Paragraph struct {
	// QuoteDepth is the number of ">" marks before it.
	QuoteDepth int
	Text       string
}

// ParseFlowed reads a format=flowed body into paragraphs, following RFC 3676
// section 4: quote marks are counted, one stuffed space is removed, and a line
// that ends in a space is joined to the next line of the same quote depth. The
// signature separator "-- " never flows and nothing is joined to it. With
// delSp the space that marks a flowed line is removed.
func ParseFlowed(text string, delSp bool) []Paragraph {
	var out []Paragraph
	var open strings.Builder
	depth, flowing := 0, false
	flush := func() {
		if flowing {
			out = append(out, Paragraph{depth, open.String()})
			open.Reset()
			flowing = false
		}
	}
	for line := range lines(text) {
		d := 0
		for d < len(line) && line[d] == '>' {
			d++
		}
		rest := strings.TrimPrefix(line[d:], " ")
		signature := rest == "-- "
		if d != depth || signature {
			flush()
		}
		depth = d
		if !signature && strings.HasSuffix(rest, " ") {
			if delSp {
				rest = rest[:len(rest)-1]
			}
			open.WriteString(rest)
			flowing = true
			continue
		}
		open.WriteString(rest)
		flowing = true
		flush()
	}
	flush()
	return out
}

// ParsePlain reads text that is not flowed as paragraphs, one for each line:
// leading ">" marks, a space after each allowed, are its quote depth.
func ParsePlain(text string) []Paragraph {
	var out []Paragraph
	for l := range lines(text) {
		d, rest := quoted(l)
		out = append(out, Paragraph{d, rest})
	}
	return out
}

// quoted counts the quote marks of a line: ">>", "> >" and "> > " are all two
// levels.
func quoted(l string) (depth int, rest string) {
	i := 0
	for i < len(l) && l[i] == '>' {
		depth++
		i++
		if i < len(l) && l[i] == ' ' {
			i++
		}
	}
	return depth, l[i:]
}

// DecodeFlowed returns a format=flowed body as plain text: paragraphs joined,
// quoted ones marked with "> ". An unquoted paragraph that starts with ">" gets
// a leading space, so that it does not read as a quotation.
func DecodeFlowed(text string, delSp bool) string {
	var b strings.Builder
	for _, p := range ParseFlowed(text, delSp) {
		switch {
		case p.QuoteDepth > 0:
			b.WriteString(strings.Repeat(">", p.QuoteDepth))
			if p.Text != "" {
				b.WriteByte(' ')
			}
		case strings.HasPrefix(p.Text, ">"):
			b.WriteByte(' ')
		}
		b.WriteString(p.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// EncodeFlowed writes paragraphs as a format=flowed body with CRLF line ends,
// wrapped at width characters (78 when width is 0 or less, and at least 20) as RFC 3676 section
// 4.2 describes. Words longer than a line are split only with delSp, where the
// reader can join them again. Trailing spaces of a paragraph are dropped,
// except in the signature separator. At most 32 quote marks are written.
func EncodeFlowed(paragraphs []Paragraph, width int, delSp bool) string {
	if width <= 0 {
		width = 78
	}
	width = max(width, 20)
	var b strings.Builder
	for _, p := range paragraphs {
		marks := strings.Repeat(">", max(0, min(p.QuoteDepth, maxQuoteDepth)))
		text := p.Text
		if text != "-- " {
			text = strings.TrimRight(text, " ")
		}
		for first := true; first || text != ""; first = false {
			prefix := marks
			if marks != "" || strings.HasPrefix(text, " ") || strings.HasPrefix(text, ">") || strings.HasPrefix(text, "From ") {
				prefix += " "
			}
			room := width - len(prefix)
			if delSp {
				room--
			}
			room = max(room, 1)
			cut := len(text)
			if text != "-- " && longer(text, room) {
				cut = wrapAt(text, room, delSp)
			}
			b.WriteString(prefix)
			b.WriteString(text[:cut])
			if cut < len(text) && delSp {
				b.WriteByte(' ')
			}
			b.WriteString("\r\n")
			text = text[cut:]
		}
	}
	return b.String()
}

// longer reports whether text has more than n characters, looking no further.
func longer(text string, n int) bool {
	if len(text) <= n {
		return false
	}
	for i := range text {
		if n == 0 {
			return i < len(text)
		}
		n--
	}
	return false
}

// wrapAt returns where to end a line of at most room characters: after a space,
// or, with delSp, anywhere. A word too long to split ends after its next space.
func wrapAt(text string, room int, delSp bool) int {
	n, space := 0, 0
	for i, r := range text {
		if n == room {
			switch {
			case space > 0:
				return space
			case delSp:
				return i
			}
		}
		if n >= room && space > 0 {
			return space
		}
		if r == ' ' {
			space = i + 1
			if n >= room {
				return space
			}
		}
		n++
	}
	return len(text)
}

// lines yields the lines of text without their CR LF, LF or CR.
func lines(text string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for text != "" {
			i := strings.IndexAny(text, "\r\n")
			if i < 0 {
				yield(text)
				return
			}
			n := i + 1
			if text[i] == '\r' && n < len(text) && text[n] == '\n' {
				n++
			}
			if !yield(text[:i]) {
				return
			}
			text = text[n:]
		}
	}
}

// segment is a run of plain text, or an address found in it.
type segment struct {
	text string
	link bool
}

// findLinks cuts a line at the addresses that start with one of the schemes or,
// with www, "www.". Sentence punctuation and unbalanced closing brackets stay
// outside. The work is linear in the length of the line.
func findLinks(line string, schemes []string, www bool) []segment {
	var out []segment
	done := 0
	for i := 0; i < len(line); {
		c := line[i] | 0x20
		if c != 'h' && c != 'f' && c != 'm' && c != 'w' || i > 0 && wordBefore(line[:i]) {
			i++
			continue
		}
		prefix := 0
		for _, p := range schemes {
			if hasFoldPrefix(line[i:], p) {
				prefix = len(p)
				break
			}
		}
		if prefix == 0 && www && hasFoldPrefix(line[i:], "www.") {
			prefix = 4
		}
		if prefix == 0 {
			i++
			continue
		}
		end := i + prefix
		for end < len(line) {
			r, n := utf8.DecodeRuneInString(line[end:])
			if unicode.IsSpace(r) || unwritable(r) || r == '<' || r == '>' || r == '"' {
				break
			}
			end += n
		}
		if end-i > maxLink {
			i = end
			continue
		}
		cut := trimLink(line[i:end])
		address := line[i : i+cut]
		if cut > prefix && (!hasFoldPrefix(address, "mailto:") || strings.Contains(address, "@")) &&
			(prefix != 4 || strings.Contains(address[4:], ".") || !hasFoldPrefix(address, "www.")) {
			if i > done {
				out = append(out, segment{text: line[done:i]})
			}
			out = append(out, segment{address, true})
			done = i + cut
		}
		i = end
	}
	if done < len(line) {
		out = append(out, segment{text: line[done:]})
	}
	return out
}

func wordBefore(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func hasFoldPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && asciiLower(s[:len(prefix)]) == prefix
}

func trimLink(u string) int {
	var open, closed [3]int
	for i := 0; i < len(u); i++ {
		if k := strings.IndexByte("([{", u[i]); k >= 0 {
			open[k]++
		}
		if k := strings.IndexByte(")]}", u[i]); k >= 0 {
			closed[k]++
		}
	}
	n := len(u)
	for n > 0 {
		c := u[n-1]
		if k := strings.IndexByte(")]}", c); k >= 0 && closed[k] > open[k] {
			closed[k]--
		} else if !strings.ContainsRune(".,;:!?'*", rune(c)) {
			break
		}
		n--
	}
	return n
}
