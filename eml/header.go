package eml

import (
	"errors"
	"iter"
	"time"

	"recursiveai.org/go/onemail/item"
)

// ErrInvalidHeader is returned for a field that cannot be written safely: a
// name that is empty or holds a colon, space, control or non-ASCII character,
// or a value that holds CR, LF or NUL and so could start a field of its own.
var ErrInvalidHeader = errors.New("eml: invalid header field")

// Field is one header field: a name and a value, with the exact bytes it was
// read or built as. The zero Field is empty and cannot be written.
type Field struct {
	start, end int64
}

// NewField builds a field from text, encoding and folding it as [Header.Set]
// does, with CRLF line endings.
func NewField(name, value string) (Field, error) {
	return Field{}, errNotImplemented
}

// Name returns the name as written, without surrounding white space. Compare it
// ignoring ASCII case. A name that is not ASCII is read as Latin-1.
func (f Field) Name() string { return "" }

// Raw returns the bytes after the colon up to the last line ending: folds and
// encoded words are left as they are. The caller must not modify them.
func (f Field) Raw() []byte { return nil }

// Text returns the value unfolded and trimmed, with encoded words
// (RFC 2047) decoded. It suits free text such as Subject. Use Addresses, Date,
// IDs or [ParseParameters] for fields with a syntax of their own.
func (f Field) Text() string { return "" }

// Addresses returns the value read as an address list, groups kept.
func (f Field) Addresses() []Address { return nil }

// Date returns the value read as a date. ok is false when it cannot be.
func (f Field) Date() (d item.Date, ok bool) { return item.Date{}, false }

// IDs returns the value read as message identifiers, without angle brackets.
func (f Field) IDs() []string { return nil }

// Defects returns what was repaired in reading the field: in its bytes, and in
// decoding it as its name calls for (an address list for From and To, a date
// for Date, identifiers for Message-ID and its relatives, parameters for
// Content-Type and Content-Disposition, free text otherwise).
func (f Field) Defects() []item.Defect { return nil }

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
func (h *Header) Lookup(name string) (Field, bool) { return Field{}, false }

// Get returns the decoded text of the first field with the name, or "".
func (h *Header) Get(name string) string { return "" }

// Set gives the field a new value: the first field of that name is replaced
// where it stands and any others are removed; with none, one is appended.
//
// The value is text, not wire form. Free-text fields (Subject, Comments,
// Keywords, Content-Description and names this package does not know) get
// encoded words where they are needed. Fields with a syntax of their own
// (addresses, identifiers, dates, Content-*) are written as given, non-ASCII
// as UTF-8 (RFC 6532); SetAddresses, SetDate and [FormatParameters] build
// those safely. Long values are folded at white space.
//
// It returns [ErrInvalidHeader] and changes nothing when the name or value
// cannot be written.
func (h *Header) Set(name, value string) error { return errNotImplemented }

// Add appends a field, written as Set writes it, keeping any of the same name.
func (h *Header) Add(name, value string) error { return errNotImplemented }

// SetAddresses sets an address field such as To. Display names are quoted or
// encoded as needed. With no addresses the field is removed.
func (h *Header) SetAddresses(name string, list ...Address) error { return errNotImplemented }

// SetDate sets a date field, written as [FormatDate] writes it.
func (h *Header) SetDate(name string, t time.Time) error { return errNotImplemented }

// Del removes every field with the name, ignoring ASCII case.
func (h *Header) Del(name string) {}
