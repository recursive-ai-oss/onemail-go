package imap

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of this package.
const Family item.Family = "imap"

// Defect codes. A server response that breaks the grammar never stops reading:
// as much as can be read is kept and the response lists what was wrong. A
// defect's offset counts from the start of its response.
const (
	// DefectMalformed marks a line that does not follow the grammar.
	DefectMalformed item.Code = "malformed"
	// DefectUnterminatedList marks a list still open at the end of the line.
	DefectUnterminatedList item.Code = "unterminated-list"
	// DefectUnterminatedQuoted marks a quoted string still open at the end of
	// the line.
	DefectUnterminatedQuoted item.Code = "unterminated-quoted"
	// DefectLiteralSkipped marks a literal above MaxBufferedLiteral that was
	// read and thrown away.
	DefectLiteralSkipped item.Code = "literal-skipped"
	// DefectNestingTooDeep marks lists nested beyond MaxNesting. The rest of
	// the line is kept as one atom.
	DefectNestingTooDeep item.Code = "nesting-too-deep"
	// DefectBareLineFeed marks a line ended by LF without CR.
	DefectBareLineFeed item.Code = "bare-line-feed"
	// DefectUnexpectedShape marks a FETCH item that does not have the shape
	// the grammar requires. The raw values are still in Response.Data.
	DefectUnexpectedShape item.Code = "unexpected-shape"
)

// ValueKind says how a value was written on the wire.
type ValueKind uint8

// The kinds of value.
const (
	// KindNil is the atom NIL, in any case. Data keeps its spelling, because
	// where the grammar wants a string it may be a name.
	KindNil ValueKind = iota
	// KindAtom is an unquoted word. A section specifier stays whole, as in
	// BODY[HEADER.FIELDS (FROM TO)]<0>.
	KindAtom
	// KindQuoted is a quoted string, with its escapes removed.
	KindQuoted
	// KindLiteral is a literal ({n} or ~{n}).
	KindLiteral
	// KindList is a parenthesised list.
	KindList
	// KindSkipped is a literal too large to keep; Size is its length.
	KindSkipped
	// KindStreamed is a literal that a LiteralHandler took; Size is its length.
	KindStreamed
)

// Value is one element of a response. The zero value is NIL.
type Value struct {
	Kind ValueKind
	// Data holds the bytes of an atom, quoted string or literal.
	Data []byte
	// List holds the elements of a list.
	List []Value
	// Size is the length of a skipped or streamed literal.
	Size int64
}

// IsNil reports whether the value is NIL.
func (v Value) IsNil() bool { return v.Kind == KindNil }

// Text returns Data as a string; it is empty for NIL and lists.
func (v Value) Text() string {
	if v.Kind == KindNil {
		return ""
	}
	return string(v.Data)
}

// isString reports whether v is a string of any spelling, atoms included.
func (v Value) isString() bool {
	return v.Kind == KindAtom || v.Kind == KindQuoted || v.Kind == KindLiteral
}

// astring reads v where the grammar wants a string, so that the atom NIL is
// the name "NIL".
func (v Value) astring() (string, bool) {
	if v.isString() || v.Kind == KindNil && len(v.Data) > 0 {
		return string(v.Data), true
	}
	return "", false
}

// Number reads an atom (or string) of digits.
func (v Value) Number() (uint64, bool) {
	if !v.isString() {
		return 0, false
	}
	return parseNumber(v.Data)
}

func parseNumber(b []byte) (uint64, bool) {
	if len(b) == 0 || len(b) > 20 {
		return 0, false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(string(b), 10, 64)
	return n, err == nil
}

// ResponseKind says which of the three response forms a line has.
type ResponseKind uint8

// The kinds of response.
const (
	// Untagged is a "*" line.
	Untagged ResponseKind = iota + 1
	// Tagged completes a command.
	Tagged
	// Continuation is a "+" line.
	Continuation
)

// Response is one server response: a line, with any literals and the lines that
// continue after them.
type Response struct {
	Kind ResponseKind
	// Tag is the tag of a tagged response.
	Tag string
	// Status is OK, NO, BAD, PREAUTH or BYE for a status response, else "".
	Status string
	// Number is the number before the name, as in "* 3 EXISTS"; HasNumber
	// says whether there was one.
	Number    uint32
	HasNumber bool
	// Name is the keyword of an untagged data response, in upper case.
	Name string
	// Code is the bracketed response code of a status response, or nil.
	Code *ResponseCode
	// Text is the human-readable text of a status response or continuation.
	Text string
	// Data holds the values after the name.
	Data []Value
	// Defects lists what was wrong with the response.
	Defects []item.Defect
	// FirstLine is the first line without its line end.
	FirstLine string

	utf8 bool  // mailbox names are UTF-8, not modified UTF-7
	size int64 // bytes it was read from, skipped literals aside
}

// ResponseCode is the bracketed part of a status response, such as
// [UIDNEXT 4392].
type ResponseCode struct {
	// Name is the code in upper case.
	Name string
	// Args holds the parsed arguments.
	Args []Value
	// Raw is everything between the brackets.
	Raw string
}

// is reports whether the code is named name.
func (c *ResponseCode) is(name string) bool { return c != nil && c.Name == name }

// upper folds ASCII letters only: keywords are ASCII, and Unicode folding
// would turn some other letters into them.
func upper(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'a' && c <= 'z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'a' && b[j] <= 'z' {
					b[j] -= 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func equalFold(a, b string) bool {
	return len(a) == len(b) && (a == b || upper(a) == upper(b))
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && equalFold(s[:len(prefix)], prefix)
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) && equalFold(v, s) {
			return true
		}
	}
	return false
}
