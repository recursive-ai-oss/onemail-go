package compose

import (
	"html"
	"io"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// bodies is what is taken from the original.
type bodies struct {
	text, html       string
	hasText, hasHTML bool
	flowed, delsp    bool
}

// original reads the body forms that are to be quoted.
func (c *composer) original(orig item.Item) (b bodies, err error) {
	if c.format != HTMLOnly {
		if b.text, b.hasText, err = c.body(orig.TextBody, false); err != nil {
			return b, err
		}
	}
	if c.format != TextOnly {
		if b.html, b.hasHTML, err = c.body(orig.HTMLBody, true); err != nil {
			return b, err
		}
	}
	if !b.hasText && !b.hasHTML {
		// An original with rich text alone has a body that cannot be quoted here.
		unquoted := c.format != BothForms
		if !unquoted {
			rtf, err := orig.RTFBody()
			if err != nil {
				return b, err
			}
			unquoted = rtf != nil
		}
		if unquoted {
			c.defect(DefectBodyNotAvailable)
		}
	}
	if m, ok := orig.(*eml.Message); ok && b.hasText {
		if e := textEntity(m.Root); e != nil {
			_, params := e.ContentType()
			for _, p := range params {
				switch {
				case strings.EqualFold(p.Name, "format"):
					b.flowed = strings.EqualFold(p.Value, "flowed")
				case strings.EqualFold(p.Name, "delsp"):
					b.delsp = strings.EqualFold(p.Value, "yes")
				}
			}
		}
	}
	return b, nil
}

// textEntity finds the part eml.Message.TextBody reads, for its parameters.
func textEntity(root *eml.Entity) *eml.Entity {
	stack := []*eml.Entity{root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch e.Kind() {
		case eml.KindLeaf:
			t, _ := e.ContentType()
			if d, _ := e.Disposition(); t == "text/plain" && d != "attachment" {
				return e
			}
		case eml.KindMultipart:
			parts := e.Parts()
			if len(parts) == 0 {
				continue
			}
			switch t, _ := e.ContentType(); t {
			case "multipart/alternative":
				stack = append(stack, parts...)
			case "multipart/related", "multipart/signed":
				stack = append(stack, parts[0])
			default:
				for i := len(parts) - 1; i >= 0; i-- {
					stack = append(stack, parts[i])
				}
			}
		}
	}
	return nil
}

// body reads one body with LF line endings, no further than the quote limit.
func (c *composer) body(get func() (*item.Body, error), isHTML bool) (string, bool, error) {
	body, err := get()
	if err != nil || body == nil {
		return "", false, err
	}
	r, err := body.Content.Open()
	if err != nil {
		return "", false, err
	}
	defer r.Close()
	limit := c.limits.MaxQuoteCharacters
	// No charset takes more than four bytes for a character.
	most := int64(1<<63 - 1)
	if limit < unlimited/8 {
		most = 4*int64(limit) + 4
	}
	data, err := io.ReadAll(io.LimitReader(r, most+1))
	if err != nil {
		return "", false, err
	}
	cut := int64(len(data)) > most
	if cut {
		data = data[:most]
	}
	var s string
	if body.Decode != nil {
		s = body.Decode(data)
	} else {
		s = strings.ToValidUTF8(string(data), "\uFFFD")
	}
	s = lineFeeds(s)
	n, end := 0, len(s)
	for i := range s {
		if n == limit {
			end = i
			break
		}
		n++
	}
	if end < len(s) || cut {
		c.defect(DefectQuoteTruncated)
		// Cut at a line end; HTML without one, after a tag.
		if end < len(s) && s[end] == '\n' {
			s = s[:end]
		} else if i := strings.LastIndexByte(s[:end], '\n'); i >= 0 {
			s = s[:i]
		} else if i := strings.LastIndexByte(s[:end], '>'); isHTML && i >= 0 {
			s = s[:i+1]
		} else {
			s = s[:end]
		}
	}
	return s, true, nil
}

func lineFeeds(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// lines splits a body, dropping the empty lines at its end.
func lines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// ownLine readies a line we write ourselves for format=flowed: it must not read
// as a soft break, a quote or a stuffed line (RFC 3676 sections 4.2 to 4.4).
func ownLine(out *strings.Builder, line string) {
	if line != "-- " {
		line = strings.TrimRight(line, " ")
	}
	if strings.HasPrefix(line, " ") || strings.HasPrefix(line, ">") || strings.HasPrefix(line, "From ") {
		out.WriteByte(' ')
	}
	out.WriteString(line)
	out.WriteByte('\n')
}

// quoteLine writes one line of the original behind a quote mark.
func quoteLine(out *strings.Builder, line string, flowed bool) {
	if !flowed {
		if line == "" {
			out.WriteString(">\n")
			return
		}
		out.WriteString("> ")
		out.WriteString(line)
		out.WriteByte('\n')
		return
	}
	// RFC 3676 section 4.5: the marks go together, and the stuffing space, if
	// one is needed, follows the last of them.
	depth := 0
	for depth < len(line) && line[depth] == '>' {
		depth++
	}
	rest := strings.TrimPrefix(line[depth:], " ")
	out.WriteString(line[:depth])
	out.WriteByte('>')
	if strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, ">") {
		out.WriteByte(' ')
	}
	out.WriteString(rest)
	out.WriteByte('\n')
}

// bodyContent is what is between the body tags, or all of s without them.
func bodyContent(s string) string {
	low := asciiLower(s)
	for at := 0; ; {
		i := strings.Index(low[at:], "<body")
		if i < 0 {
			return s
		}
		at += i + len("<body")
		if at < len(s) && !strings.ContainsRune(" \t\n\f/>", rune(s[at])) {
			continue
		}
		// The tag ends at the first ">" outside an attribute value.
		var quote byte
		for ; at < len(s); at++ {
			switch c := s[at]; {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case (c == '"' || c == '\'') && s[at-1] == '=':
				quote = c
			case c == '>':
				end := strings.LastIndex(low, "</body")
				if end <= at {
					end = len(s)
				}
				return s[at+1 : end]
			}
		}
		return s
	}
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// textHTML shows plain text as HTML, keeping its lines.
func textHTML(s string) string {
	s = strings.TrimRight(lineFeeds(s), "\n")
	if s == "" {
		return ""
	}
	return "<div>" + strings.ReplaceAll(html.EscapeString(s), "\n", "<br>\n") + "</div>\n"
}

// cidReferences returns the Content-IDs that "cid:" URLs in s name (RFC 2392).
func cidReferences(s string) map[string]bool {
	ids := map[string]bool{}
	low := asciiLower(s)
	for at := 0; ; {
		i := strings.Index(low[at:], "cid:")
		if i < 0 {
			return ids
		}
		at += i + len("cid:")
		end := at
		for end < len(s) && end-at <= 1024 && !strings.ContainsRune("\"'<> \t\n)", rune(s[end])) {
			end++
		}
		id := s[at:end]
		if u := eml.UnescapeURI(id); utf8.ValidString(u) {
			id = u
		}
		ids[html.UnescapeString(id)] = true
		at = end
	}
}
