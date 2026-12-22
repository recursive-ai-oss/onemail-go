package smtp

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Family is the family of this package's defects.
const Family item.Family = "smtp"

// Defects of replies.
const (
	// DefectBareLineFeed: a line ended in LF without CR.
	DefectBareLineFeed item.Code = "bare-line-feed"
	// DefectReplyCodeChanged: the lines of a reply carry different codes. The
	// last one counts.
	DefectReplyCodeChanged item.Code = "reply-code-changed"
	// DefectReplyLineWithoutCode: a line inside a reply has no code.
	DefectReplyLineWithoutCode item.Code = "reply-line-without-code"
)

// Reply is a server's reply (RFC 5321 section 4.2).
type Reply struct {
	// Code is the three digits.
	Code int
	// Lines is the text of each line after the code.
	Lines []string
	// Enhanced is the status code of RFC 3463 that starts the first line, such
	// as "2.1.0", or "".
	Enhanced string
	// Defects reports what was wrong with the reply's form.
	Defects []item.Defect
}

// Text returns the lines joined by newlines.
func (r Reply) Text() string { return strings.Join(r.Lines, "\n") }

// String returns the code and the text on one line.
func (r Reply) String() string { return strconv.Itoa(r.Code) + " " + strings.Join(r.Lines, " ") }

func (r *Reply) defect(code item.Code) {
	if !slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == code }) {
		r.Defects = append(r.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
	}
}

// addLine adds one line of a reply, without its line end, and reports whether
// it was the last. ok is false for a first line without a code, which is no
// reply at all.
func (r *Reply) addLine(line []byte, bareLF bool) (last, ok bool) {
	if bareLF {
		r.defect(DefectBareLineFeed)
	}
	code, sep, text, coded := splitReplyLine(line)
	if !coded {
		if len(r.Lines) == 0 {
			return false, false
		}
		r.defect(DefectReplyLineWithoutCode)
		r.Lines = append(r.Lines, string(line))
		return false, true
	}
	if len(r.Lines) == 0 {
		r.Enhanced = enhancedCode(text)
	} else if code != r.Code {
		r.defect(DefectReplyCodeChanged)
	}
	r.Code = code
	r.Lines = append(r.Lines, string(text))
	return sep != '-', true
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

func splitReplyLine(line []byte) (code int, sep byte, text []byte, ok bool) {
	if len(line) < 3 || line[0] < '1' || line[0] > '5' || !digit(line[1]) || !digit(line[2]) {
		return 0, 0, nil, false
	}
	code = int(line[0]-'0')*100 + int(line[1]-'0')*10 + int(line[2]-'0')
	if len(line) == 3 {
		return code, ' ', nil, true
	}
	if line[3] != ' ' && line[3] != '-' {
		return 0, 0, nil, false
	}
	return code, line[3], line[4:], true
}

// enhancedCode returns the status code at the start of text (RFC 3463 section
// 2: class "." subject "." detail).
func enhancedCode(text []byte) string {
	first, _, _ := strings.Cut(string(text[:min(len(text), 12)]), " ")
	parts := strings.Split(first, ".")
	if len(parts) != 3 || parts[0] != "2" && parts[0] != "4" && parts[0] != "5" {
		return ""
	}
	for _, p := range parts[1:] {
		if len(p) < 1 || len(p) > 3 || strings.Trim(p, "0123456789") != "" {
			return ""
		}
	}
	return first
}

// Capabilities is what a server announced in its EHLO reply.
type Capabilities struct {
	// Domain is the name the server gave itself.
	Domain string
	ext    map[string][]string
	auth   []string
}

func parseCapabilities(r Reply) *Capabilities {
	c := &Capabilities{ext: map[string][]string{}}
	known := map[string]bool{} // mechanisms listed: a server may send very many
	for i, line := range r.Lines {
		fields := strings.Fields(line)
		if i == 0 {
			if len(fields) > 0 {
				c.Domain = fields[0]
			}
			continue
		}
		if len(fields) == 0 {
			continue
		}
		keyword, params := upper(fields[0]), fields[1:]
		// "AUTH=" is an old form that some servers still send.
		if rest, ok := strings.CutPrefix(keyword, "AUTH="); ok {
			keyword = "AUTH"
			if rest != "" {
				params = append([]string{rest}, params...)
			}
		}
		if keyword == "AUTH" {
			for _, p := range params {
				if p = upper(p); !known[p] {
					known[p] = true
					c.auth = append(c.auth, p)
				}
			}
			params = c.auth
		}
		c.ext[keyword] = params
	}
	return c
}

// upper folds ASCII letters only.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// Has reports whether the server announced the extension. A nil Capabilities
// has none.
func (c *Capabilities) Has(keyword string) bool {
	if c == nil {
		return false
	}
	_, ok := c.ext[upper(keyword)]
	return ok
}

// Params returns the parameters of an extension.
func (c *Capabilities) Params(keyword string) []string {
	if c == nil {
		return nil
	}
	return slices.Clone(c.ext[upper(keyword)])
}

// Keywords returns the announced extensions in upper case, sorted.
func (c *Capabilities) Keywords() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.ext))
	for k := range c.ext {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Mechanisms returns the SASL mechanisms offered, in upper case.
func (c *Capabilities) Mechanisms() []string {
	if c == nil {
		return nil
	}
	return slices.Clone(c.auth)
}

// MaxSize returns the largest message the server says it takes (RFC 1870),
// and false when it names no limit.
func (c *Capabilities) MaxSize() (int64, bool) {
	if p := c.Params("SIZE"); len(p) > 0 {
		if n, err := strconv.ParseInt(p[0], 10, 64); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}
