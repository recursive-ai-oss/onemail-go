package pop3

import (
	"bytes"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of POP3 responses.
const Family item.Family = "pop3"

// Defects of a response.
const (
	// DefectUnknownStatus marks a line that starts with none of +OK, -ERR and
	// +.
	DefectUnknownStatus item.Code = "unknown-status"
	// DefectBareLineFeed marks a status line ended by LF alone.
	DefectBareLineFeed item.Code = "bare-line-feed"
)

// Status is the kind of a response line.
type Status uint8

const (
	// Unknown is a line that is no POP3 response. It is the zero value.
	Unknown Status = iota
	// OK is +OK.
	OK
	// Err is -ERR.
	Err
	// Continuation is "+", a challenge during AUTH (RFC 5034).
	Continuation
)

// String returns "+OK", "-ERR", "+" or "?".
func (s Status) String() string {
	switch s {
	case OK:
		return "+OK"
	case Err:
		return "-ERR"
	case Continuation:
		return "+"
	}
	return "?"
}

// Response is the status line of a reply.
type Response struct {
	Status Status
	// Code is the response code of a line such as "-ERR [IN-USE] busy", without
	// its brackets (RFC 2449 section 8).
	Code string
	// Text is what follows the status and the code. For an Unknown line it is
	// the whole line, and for a Continuation the challenge in base64.
	Text    string
	Defects []item.Defect
}

// String gives the response as a line.
func (r Response) String() string {
	s := r.Status.String()
	if r.Code != "" {
		s += " [" + r.Code + "]"
	}
	return s + " " + r.Text
}

func (r *Response) defect(code item.Code) {
	r.Defects = append(r.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
}

// parseResponse reads a status line without its line end. The indicators are
// compared without regard to case.
func parseResponse(line []byte, bareLF bool) Response {
	var r Response
	word, rest, _ := bytes.Cut(line, []byte{' '})
	switch {
	case len(word) == 3 && upper(string(word)) == "+OK":
		r.Status = OK
	case len(word) == 4 && upper(string(word)) == "-ERR":
		r.Status = Err
	case len(word) == 1 && word[0] == '+':
		r.Status = Continuation
	default:
		rest = line
		r.defect(DefectUnknownStatus)
	}
	if (r.Status == OK || r.Status == Err) && len(rest) > 0 && rest[0] == '[' {
		if i := bytes.IndexByte(rest, ']'); i > 1 {
			r.Code = string(rest[1:i])
			rest = bytes.TrimPrefix(rest[i+1:], []byte{' '})
		}
	}
	r.Text = string(rest)
	if bareLF {
		r.defect(DefectBareLineFeed)
	}
	return r
}

// upper folds ASCII letters only, as protocol keywords are compared.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - 32
		}
	}
	return string(b)
}

// Capabilities is what a server announced in answer to CAPA (RFC 2449). All its
// methods accept nil, which stands for a server without CAPA.
type Capabilities struct {
	tags map[string][]string
}

func parseCapabilities(lines []string) *Capabilities {
	c := &Capabilities{tags: map[string][]string{}}
	for _, line := range lines {
		if f := strings.Fields(line); len(f) > 0 {
			k := upper(f[0])
			c.tags[k] = append(c.tags[k], f[1:]...)
		}
	}
	return c
}

// Has reports whether the keyword, such as "TOP" or "PIPELINING", is announced.
// Case does not matter.
func (c *Capabilities) Has(keyword string) bool {
	if c == nil {
		return false
	}
	_, ok := c.tags[upper(keyword)]
	return ok
}

// Params returns the words after a keyword.
func (c *Capabilities) Params(keyword string) []string {
	if c == nil {
		return nil
	}
	return slices.Clone(c.tags[upper(keyword)])
}

// Keywords returns the announced keywords in upper case, sorted.
func (c *Capabilities) Keywords() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.tags))
	for k := range c.tags {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Mechanisms returns the mechanisms of the SASL keyword, in upper case and in the
// server's order.
func (c *Capabilities) Mechanisms() []string {
	out := c.Params("SASL")
	for i := range out {
		out[i] = upper(out[i])
	}
	return out
}
