package dkim

import (
	"errors"
	"strings"
)

// maxTags bounds one tag list; no defined field or record comes near it.
const maxTags = 64

// Errors returned by ParseTags.
var (
	ErrMalformedTagList = errors.New("dkim: malformed tag list")
	ErrDuplicateTag     = errors.New("dkim: duplicate tag")
)

// Tag is one tag=value of a tag list (RFC 6376 section 3.2).
type Tag struct {
	// Name is the tag name, which is case-sensitive.
	Name string
	// Value is the value without the white space around it; folds inside it
	// are kept.
	Value string
	// start and end bound everything after "=" in the parsed bytes.
	start, end int
}

// Tags is a parsed tag list in order.
type Tags []Tag

// Get returns the value of the named tag.
func (t Tags) Get(name string) (string, bool) {
	for i := range t {
		if t[i].Name == name {
			return t[i].Value, true
		}
	}
	return "", false
}

const fws = " \t\r\n"

// ParseTags parses the tag list of a signature field or key record. Names must
// not repeat, no element may be empty except after the last semicolon, control
// characters are refused, and at most 64 tags are read. White space, folds
// included, is allowed around names and values.
func ParseTags(b []byte) (Tags, error) {
	for i, c := range b {
		switch {
		case c >= 0x20 && c != 0x7F, c == '\t', c == '\n':
		case c == '\r' && i+1 < len(b) && b[i+1] == '\n':
		default:
			return nil, ErrMalformedTagList
		}
	}
	s := string(b)
	tags := make(Tags, 0, min(strings.Count(s, ";")+1, maxTags))
	duplicate := false
	for at := 0; ; {
		end := len(s)
		if i := strings.IndexByte(s[at:], ';'); i >= 0 {
			end = at + i
		}
		seg := s[at:end]
		if strings.Trim(seg, fws) == "" {
			if end == len(s) && len(tags) > 0 {
				break
			}
			return nil, ErrMalformedTagList
		}
		name, value, ok := strings.Cut(seg, "=")
		name = strings.Trim(name, fws)
		if !ok || !isTagName(name) || len(tags) == maxTags {
			return nil, ErrMalformedTagList
		}
		if _, seen := tags.Get(name); seen {
			duplicate = true
		}
		tags = append(tags, Tag{name, strings.Trim(value, fws), end - len(value), end})
		if end == len(s) {
			break
		}
		at = end + 1
	}
	if duplicate {
		return nil, ErrDuplicateTag
	}
	return tags, nil
}

func isTagName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !alpha && (i == 0 || !(c >= '0' && c <= '9' || c == '_')) {
			return false
		}
	}
	return s != ""
}

// stripFWS removes all white space, as base64 and list values allow it.
func stripFWS(s string) string {
	if !strings.ContainsAny(s, fws) {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(fws, s[i]) < 0 {
			b = append(b, s[i])
		}
	}
	return string(b)
}
