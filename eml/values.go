package eml

import (
	"time"

	"recursiveai.org/go/onemail/item"
)

// Address is one entry of an address list: a mailbox, or a named group of
// mailboxes (RFC 5322 section 3.4).
type Address struct {
	// Name is the decoded display name of a mailbox, or the name of a group.
	Name string
	// Addr is the mailbox's address, as [item.Address] describes it; "" for a
	// group, and for the empty address "<>".
	Addr string
	// Group marks a group; Members holds its mailboxes, possibly none.
	Group   bool
	Members []item.Address
}

// ParseAddresses reads the value of an address field. It accepts what real mail
// holds, including unquoted commas in names and missing angle brackets, and
// reports each such reading. Offsets are into b.
func ParseAddresses(b []byte) ([]Address, []item.Defect) { return nil, nil }

// ParseDate reads a date in the form of RFC 5322 section 3.3, the obsolete
// forms of section 4.3 and common damage. When nothing usable is there the Date
// is zero (d.Time.IsZero) and the defects say why.
func ParseDate(b []byte) (d item.Date, defects []item.Defect) { return item.Date{}, nil }

// FormatDate writes t as an RFC 5322 date with its numeric zone offset, such as
// "Mon, 14 May 2001 16:39:00 -0700".
func FormatDate(t time.Time) string { return "" }

// ParseMessageIDs reads the identifiers in a Message-ID, In-Reply-To,
// References or Content-ID value, without their angle brackets.
func ParseMessageIDs(b []byte) ([]string, []item.Defect) { return nil, nil }

// Param is one parameter of a Content-Type or Content-Disposition value.
type Param struct {
	// Name is in lower case.
	Name string
	// Value is decoded: quoting, continuations, charsets (RFC 2231) and
	// encoded words are resolved.
	Value string
}

// Params are parameters in the order their names first appear. Names are
// unique.
type Params []Param

// Get returns the value of the named parameter, ignoring ASCII case, or "".
func (p Params) Get(name string) string { return "" }

// ParseParameters splits a Content-Type or Content-Disposition value into the
// leading value, in lower case, and its parameters. At most 1024 parameters are
// read.
func ParseParameters(b []byte) (value string, params Params, defects []item.Defect) {
	return "", nil, nil
}

// FormatParameters writes a value and its parameters, quoting values and using
// RFC 2231 extended and continued forms where needed. It returns
// [ErrInvalidHeader] if value or a parameter name is not a valid token.
func FormatParameters(value string, params Params) (string, error) {
	return "", errNotImplemented
}

// DecodeWords decodes header text: it removes folds and decodes encoded words
// (RFC 2047), dropping the white space between adjacent ones. Bytes outside
// encoded words are read as UTF-8, or as windows-1252 when they are not valid
// UTF-8.
func DecodeWords(b []byte) (string, []item.Defect) { return "", nil }

// EncodeWords returns s with encoded words of UTF-8 wherever it holds
// characters outside printable ASCII, or text that would be read as an encoded
// word. Other text is unchanged.
func EncodeWords(s string) string { return "" }

// DecodeCharset converts bytes in a charset named as mail names it to text:
// the labels of the WHATWG Encoding Standard, and UTF-7, UTF-32, the ISO-2022
// family and code page spellings such as "cp437". An empty or unknown label is
// read as UTF-8 when b is valid UTF-8 and as windows-1252 otherwise. Decoding
// never fails; offsets in the defects are into b. Line endings and any byte
// order mark are kept.
func DecodeCharset(charset string, b []byte) (string, []item.Defect) { return "", nil }
