package eml

import (
	"io"

	"recursiveai.org/go/onemail/item"
)

// EventKind says what an [Event] is.
type EventKind uint8

// The events.
const (
	// EventEntityStart begins an entity and covers no bytes. The entity's
	// header block has been read: Reader.Header returns it.
	EventEntityStart EventKind = iota + 1
	// EventEnvelopeLine is an mbox "From " line in front of a header block.
	EventEnvelopeLine
	// EventHeader is one header field, with its folded lines and line ending.
	EventHeader
	// EventHeadersEnd is the empty line after a header block; it covers no
	// bytes when the input has none.
	EventHeadersEnd
	// EventPreamble, EventBody and EventEpilogue are pieces of text. A run of
	// bytes may arrive in any number of them, and none is empty.
	EventPreamble
	EventBody
	// EventDelimiter is the line ending before a boundary line, the boundary
	// line, its padding and line ending.
	EventDelimiter
	EventEpilogue
	// EventEntityEnd ends an entity and covers no bytes.
	EventEntityEnd
	// EventDefect reports Event.Defect and covers no bytes.
	EventDefect
)

var eventNames = [...]string{"unknown", "entity-start", "envelope-line", "header", "headers-end",
	"preamble", "body", "delimiter", "epilogue", "entity-end", "defect"}

// String returns the lower-case name of the kind, such as "headers-end".
func (k EventKind) String() string {
	if int(k) >= len(eventNames) {
		return eventNames[0]
	}
	return eventNames[k]
}

// Event is one step of a [Reader]. The events that cover bytes cover every byte
// of the input exactly once, in order.
type Event struct {
	Kind EventKind
	// Entity is the kind of the entity the event belongs to.
	Entity EntityKind
	// Depth is how deeply that entity nests; the message is 0.
	Depth int
	// Start and End are the range of input covered, End excluded.
	Start, End int64
	// Closing marks the delimiter that ends a multipart.
	Closing bool
	// Defect is set for EventDefect.
	Defect item.Defect

	data []byte
}

// Bytes returns the input the event covers. It is valid until the next call to
// the Reader and must not be modified.
func (e Event) Bytes() []byte { return e.data }

// Field returns the header field of an EventHeader. Unlike Bytes it stays
// valid. For other events it returns the zero Field.
func (e Event) Field() Field { return Field{} }

// Reader reads a message forward only, as events, in memory that does not grow
// with the size of the message. It holds at most one entity's header block,
// bounded by [Limits], and a read buffer. A Reader is not safe for concurrent
// use.
type Reader struct {
	header Header
}

// NewReader returns a Reader of r, which may be a network connection. It reads
// ahead of the events it returns, and reads until r reports io.EOF: a protocol
// that ends a message some other way wraps r to end there.
func NewReader(r io.Reader, opts ...Option) *Reader { return &Reader{} }

// Next returns the next event, or io.EOF after the last. Other errors come from
// the underlying reader; malformed input is reported by events.
func (r *Reader) Next() (Event, error) { return Event{}, errNotImplemented }

// Header returns the header block of the entity most recently started. It is
// valid until the next EventEntityStart and must not be modified.
func (r *Reader) Header() *Header { return &r.header }

// Content returns the body of the leaf just started, with its transfer
// encoding removed. Call it after the leaf's EventEntityStart and before its
// first EventBody. Reading it consumes the leaf's events up to, not including,
// its EventEntityEnd, including any not yet returned by Next; defects among
// them are returned by later calls to Next. Calling Next abandons it.
//
// For an entity that is not a leaf, the returned Decoder fails.
func (r *Reader) Content() *Decoder { return &Decoder{} }

// Truncated reports that input beyond Limits.MaxTotalBytes was not read.
func (r *Reader) Truncated() bool { return false }
