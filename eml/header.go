package eml

import (
	"bytes"
	"encoding/binary"
	"errors"
	"iter"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/item"
)

// ErrInvalidHeader is returned for a field that cannot be written safely: a
// name that is empty or holds a colon, space, control or non-ASCII character,
// or a value that holds CR, LF or NUL and so could start a field of its own.
var ErrInvalidHeader = errors.New("eml: invalid header field")

// Field is one header field: a name and a value, with the exact bytes it was
// read or built as. The zero Field is empty and cannot be written.
type Field struct {
	// line is the whole field: name, colon, value, folds and line ending.
	line       []byte
	colon      int
	start, end int64
}

// Name returns the name as written, without surrounding white space. Compare it
// ignoring ASCII case. A name that is not ASCII is read as Latin-1.
func (f Field) Name() string { return latin1(f.name()) }

// Raw returns the bytes after the colon up to the last line ending: folds and
// encoded words are left as they are. The caller must not modify them.
func (f Field) Raw() []byte {
	if f.line == nil {
		return nil
	}
	v := f.line[f.colon+1:]
	if n := len(v); n > 0 && v[n-1] == '\n' {
		v = v[:n-1]
		if n > 1 && v[n-2] == '\r' {
			v = v[:n-2]
		}
	}
	return v
}

// Unfolded returns the value with its folds removed (RFC 5322 section 2.2.3:
// a line ending before a space or tab) and white space at both ends trimmed.
// Encoded words are left as written; [Field.Text] decodes them.
func (f Field) Unfolded() []byte {
	raw := f.Raw()
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		c, n := raw[i], 1
		if c == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
			n = 2
		}
		if (c == '\n' || n == 2) && i+n < len(raw) && (raw[i+n] == ' ' || raw[i+n] == '\t') {
			i += n - 1
			continue
		}
		out = append(out, c)
	}
	return trimSpace(out)
}

// ValueOffset returns where [Field.Raw] begins in the input, just after the
// colon. It is -1 for a field that was built rather than read.
func (f Field) ValueOffset() int64 {
	if f.line == nil || f.start < 0 {
		return -1
	}
	return f.start + int64(f.colon) + 1
}

// Text returns the value unfolded and trimmed, with encoded words
// (RFC 2047) decoded. It suits free text such as Subject. Use Addresses, Date,
// IDs or [ParseParameters] for fields with a syntax of their own.
func (f Field) Text() string {
	var d found
	return f.text(&d)
}

// Addresses returns the value read as an address list, groups kept.
func (f Field) Addresses() []Address {
	a, _ := ParseAddresses(f.Raw())
	return a
}

// Date returns the value read as a date. ok is false when it cannot be.
func (f Field) Date() (d item.Date, ok bool) {
	d, _ = ParseDate(f.Raw())
	return d, !d.Time.IsZero()
}

// IDs returns the value read as message identifiers, without angle brackets.
func (f Field) IDs() []string {
	ids, _ := ParseMessageIDs(f.Raw())
	return ids
}

// Defects returns what was repaired in reading the field: in its bytes, and in
// decoding it as its name calls for (an address list for From and To, a date
// for Date, identifiers for Message-ID and its relatives, parameters for
// Content-Type and Content-Disposition, free text otherwise).
func (f Field) Defects() []item.Defect {
	d := f.byteDefects()
	f.valueDefects(&d)
	return d
}

// valueDefects adds what was repaired in reading the value.
func (f Field) valueDefects(d *found) {
	at := int(f.start) + f.colon + 1
	if f.start < 0 {
		at = f.colon + 1
	}
	var list []item.Defect
	switch name := f.name(); {
	case isName(name, addressFields...):
		_, list = ParseAddresses(f.Raw())
	case isName(name, "date", "resent-date"):
		_, list = ParseDate(f.Raw())
	case isName(name, "message-id", "content-id", "in-reply-to", "references", "resent-message-id"):
		_, list = ParseMessageIDs(f.Raw())
	case isName(name, "content-type", "content-disposition"):
		_, _, list = ParseParameters(f.Raw())
	default:
		var text found
		f.text(&text)
		list = text
	}
	d.merge(list, at)
}

// Range returns the field's byte range in the input, line ending included. Both
// are -1 for a field that was built rather than read.
func (f Field) Range() (start, end int64) { return f.start, f.end }

// Header is the header block of an entity: its fields in order, duplicates
// kept. The zero Header is empty and ready to use.
//
// A copy of a Header value is an independent snapshot: no method changes
// storage that a copy shares, so editing one leaves the other as it was.
//
// Changing a field replaces the bytes of that field only. New and changed
// fields use the line ending of the message they belong to, CRLF when there is
// none.
type Header struct {
	fields []Field
	// eol is the line ending new fields take; changed is set by edits.
	eol     string
	changed bool
	// grown is the list this header last allocated to append to, and self the
	// header that did. While both still hold, no other value shares the room
	// past the fields, and appending need not copy them.
	grown []Field
	self  *Header
}

// Len returns the number of fields.
func (h *Header) Len() int { return len(h.fields) }

// At returns the i-th field. It panics if i is out of range.
func (h *Header) At(i int) Field { return h.fields[i] }

// All returns the fields in order.
func (h *Header) All() iter.Seq[Field] {
	return func(yield func(Field) bool) {
		for _, f := range h.fields {
			if !yield(f) {
				return
			}
		}
	}
}

// Lookup returns the first field with the name, ignoring ASCII case. Where
// mail software disagrees about duplicates, this package reads the first.
func (h *Header) Lookup(name string) (Field, bool) {
	for _, f := range h.fields {
		if isName(f.name(), name) {
			return f, true
		}
	}
	return Field{}, false
}

// Get returns the decoded text of the first field with the name, or "".
func (h *Header) Get(name string) string {
	if f, ok := h.Lookup(name); ok {
		return f.Text()
	}
	return ""
}

var addressFields = []string{"from", "sender", "reply-to", "to", "cc", "bcc",
	"resent-from", "resent-sender", "resent-to", "resent-cc", "resent-bcc"}

// trimSpace is bytes.Trim of the four white space bytes, without the set it
// would make on each call.
func trimSpace(b []byte) []byte {
	for len(b) > 0 && isSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && isSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

// name returns the name's bytes, trimmed. A leading byte order mark is not part
// of it.
func (f Field) name() []byte {
	if f.line == nil {
		return nil
	}
	return trimSpace(bytes.TrimPrefix(f.line[:f.colon], []byte("\ufeff")))
}

func isName(name []byte, any ...string) bool {
	for _, s := range any {
		if len(name) == len(s) && strings.EqualFold(string(name), s) {
			return true
		}
	}
	return false
}

func latin1(b []byte) string {
	for _, c := range b {
		if c >= 0x80 {
			r := make([]rune, len(b))
			for i, c := range b {
				r[i] = rune(c)
			}
			return string(r)
		}
	}
	return string(b)
}

func (f Field) text(d *found) string {
	raw := f.Raw()
	return strings.Trim(decodeWords(bytes.Trim(raw, " \t\r\n"), d), " \t")
}

// byteDefects reports what is wrong with the field's bytes, apart from how its
// value reads.
func (f Field) byteDefects() found {
	var d found
	if f.line == nil {
		return d
	}
	at := int(max(f.start, 0))
	name := f.line[:f.colon]
	if trimmed := bytes.TrimRight(name, " \t"); len(trimmed) != len(name) {
		d.add(DefectWhitespaceBeforeHeaderColon, at+len(trimmed))
		name = trimmed
	}
	for i, c := range name {
		if c <= ' ' || c >= 0x7F {
			d.add(DefectInvalidHeaderName, at+i)
		}
	}
	eight := -1
	for i := 0; i < len(f.line); i++ {
		if i+8 <= len(f.line) && allPrintable(binary.LittleEndian.Uint64(f.line[i:])) {
			i += 7
			continue
		}
		switch c := f.line[i]; {
		case c == 0:
			d.add(DefectNULInHeader, at+i)
		case c == '\r':
			if i+1 >= len(f.line) || f.line[i+1] != '\n' {
				d.add(DefectBareCarriageReturnInHeader, at+i)
			}
		case c < 0x20 && c != '\t' && c != '\n' || c == 0x7F:
			d.add(DefectControlCharacterInHeader, at+i)
		case c >= 0x80 && eight < 0:
			eight = i
		}
	}
	if eight >= 0 {
		if utf8.Valid(f.line) {
			d.add(DefectUTF8Header, at+eight)
		} else {
			d.add(DefectAmbiguousEightBitHeader, at+eight)
		}
	}
	return d
}
