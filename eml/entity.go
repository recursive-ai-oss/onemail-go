package eml

import (
	"io"
	"iter"

	"recursiveai.org/go/onemail/item"
)

// EntityKind is the structure of an entity.
type EntityKind uint8

// The kinds.
const (
	// KindLeaf holds bytes.
	KindLeaf EntityKind = iota + 1
	// KindMultipart holds parts between boundary lines (RFC 2046 section 5.1).
	KindMultipart
	// KindMessage holds another message: message/rfc822 or message/global.
	KindMessage
)

// String returns "leaf", "multipart" or "message".
func (k EntityKind) String() string {
	switch k {
	case KindLeaf:
		return "leaf"
	case KindMultipart:
		return "multipart"
	case KindMessage:
		return "message"
	}
	return "unknown"
}

// Entity is a MIME entity: a header block and a body. The message itself is one,
// and so is each part.
//
// An entity's kind is fixed when it is read or built. Editing its Content-Type
// changes what ContentType reports, not its structure. A body that has not been
// changed stays where it was read from and is read again when asked for. An
// entity belongs to one place in one tree.
type Entity struct {
	// Header is the entity's header block.
	Header Header

	kind     EntityKind
	parts    []*Entity
	embedded *Entity
}

// NewPart returns a leaf with the given Content-Type value and decoded content.
// The transfer encoding is chosen when the content is written: 7bit for short
// ASCII lines of text, quoted-printable for other text, base64 otherwise. The
// content is read then, not before.
func NewPart(contentType string, content item.Content) (*Entity, error) {
	return nil, errNotImplemented
}

// NewMultipart returns a multipart/subtype entity holding parts, with a
// boundary that is chosen at random.
func NewMultipart(subtype string, parts ...*Entity) (*Entity, error) {
	return nil, errNotImplemented
}

// NewMessagePart returns a message/rfc822 entity holding m.
func NewMessagePart(m *Message) (*Entity, error) { return nil, errNotImplemented }

// Kind returns the entity's structure.
func (e *Entity) Kind() EntityKind { return e.kind }

// Range returns the entity's byte range in the input: header block, separator
// and body. The line ending before a boundary line belongs to the boundary.
// Both are -1 for an entity that was built.
func (e *Entity) Range() (start, end int64) { return -1, -1 }

// EnvelopeLine returns the mbox "From " line in front of the header block, with
// its line ending, or nil.
func (e *Entity) EnvelopeLine() []byte { return nil }

// Defects returns what reading found in this entity's structure and header
// block, not in the entities inside it, with offsets into the input. Repairs
// made in decoding a field are reported by [Field.Defects], and those made in
// decoding content by [Entity.Decode]. It is empty for an entity that was
// built.
func (e *Entity) Defects() []item.Defect { return nil }

// ContentType returns the media type as "type/subtype" in lower case and its
// parameters. An absent or unusable field gives the default: message/rfc822 for
// a part of a multipart/digest, text/plain otherwise. The first Content-Type
// field decides.
func (e *Entity) ContentType() (mediaType string, params Params) { return "", nil }

// Disposition returns the Content-Disposition type in lower case, "" when
// absent, and its parameters.
func (e *Entity) Disposition() (disposition string, params Params) { return "", nil }

// TransferEncoding returns the declared encoding, Encoding7Bit when none is.
func (e *Entity) TransferEncoding() TransferEncoding { return Encoding7Bit }

// FileName returns the decoded filename parameter of the disposition, else the
// name parameter of the type, else "". It is untrusted text, not a safe path.
func (e *Entity) FileName() string { return "" }

// ContentID returns the Content-ID without angle brackets, or "".
func (e *Entity) ContentID() string { return "" }

// Body returns a leaf's body as transported, still encoded; nil for other
// kinds.
func (e *Entity) Body() item.Content { return nil }

// Content returns a leaf's body with its transfer encoding removed, or the
// bytes of the message a KindMessage entity holds; nil for a multipart. It is
// decoded as it is read, so a large part is never held whole.
func (e *Entity) Content() item.Content { return nil }

// Decode writes what Content yields to w and reports what decoding had to
// repair.
func (e *Entity) Decode(w io.Writer) ([]item.Defect, error) { return nil, errNotImplemented }

// Text returns a leaf's content decoded from the charset of its Content-Type,
// as package charset decodes it; a missing or unknown charset is read as
// charset.DecodeUnknown does. Line endings are left as they are. The
// content is held in memory.
func (e *Entity) Text() (string, error) { return "", errNotImplemented }

// SetContent replaces a leaf's content with decoded bytes and sets its
// Content-Transfer-Encoding to match: enc, or one chosen as for [NewPart] when
// enc is empty. The content is read when the message is written. It returns an
// error if e is not a leaf.
func (e *Entity) SetContent(content item.Content, enc TransferEncoding) error {
	return errNotImplemented
}

// Parts returns a multipart's parts, nil for other kinds. The slice must not be
// modified; use InsertPart and RemovePart.
func (e *Entity) Parts() []*Entity { return e.parts }

// InsertPart puts part before the i-th part, or at the end when i is the number
// of parts, adding a boundary line and leaving the others as they are. It
// returns an error if e is not a multipart or i is out of range.
func (e *Entity) InsertPart(i int, part *Entity) error { return errNotImplemented }

// RemovePart removes the i-th part and the boundary line before it.
func (e *Entity) RemovePart(i int) error { return errNotImplemented }

// Boundary returns the boundary a multipart is split by, or "".
func (e *Entity) Boundary() string { return "" }

// Closed reports whether a multipart ends with its closing boundary line.
func (e *Entity) Closed() bool { return false }

// Preamble returns the bytes of a multipart before its first boundary line,
// nil for other kinds.
func (e *Entity) Preamble() item.Content { return nil }

// Epilogue returns the bytes of a multipart after its closing boundary line,
// nil for other kinds.
func (e *Entity) Epilogue() item.Content { return nil }

// Embedded returns the message entity inside a KindMessage entity, else nil.
func (e *Entity) Embedded() *Entity { return e.embedded }

// All returns e and every entity inside it, embedded messages included, each
// before its children and in the order they appear. It does not recurse.
func (e *Entity) All() iter.Seq[*Entity] {
	return func(yield func(*Entity) bool) {}
}

// WriteTo writes the entity: unchanged pieces byte for byte as they were read,
// changed and new ones freshly. It implements io.WriterTo.
func (e *Entity) WriteTo(w io.Writer) (int64, error) { return 0, errNotImplemented }
