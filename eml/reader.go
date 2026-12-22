package eml

import (
	"errors"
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

	data  []byte
	field *Field
}

// Bytes returns the input the event covers. It is valid until the next call to
// the Reader and must not be modified.
func (e Event) Bytes() []byte { return e.data }

// Field returns the header field of an EventHeader. Unlike Bytes it stays
// valid. For other events it returns the zero Field.
func (e Event) Field() Field {
	if e.field == nil {
		return Field{}
	}
	return *e.field
}

// Reader reads a message forward only, as events, in memory that does not grow
// with the size of the message. It holds at most one entity's header block,
// bounded by [Limits], and a read buffer. A Reader is not safe for concurrent
// use.
type Reader struct {
	s scanner
	// saved are events met while reading a body, still to be returned.
	saved []Event
	// started is the last entity start returned, leaf whether it has a body
	// that has not been read past.
	leaf     bool
	encoding TransferEncoding
	body     *bodyReader
}

// NewReader returns a Reader of r, which may be a network connection. It reads
// ahead of the events it returns, and reads until r reports io.EOF: a protocol
// that ends a message some other way wraps r to end there.
func NewReader(r io.Reader, opts ...Option) *Reader {
	rd := &Reader{s: scanner{cfg: newConfig(opts), src: r}}
	rd.s.start()
	return rd
}

// Next returns the next event, or io.EOF after the last. Other errors come from
// the underlying reader; malformed input is reported by events.
func (r *Reader) Next() (Event, error) {
	r.body = nil
	if len(r.saved) > 0 {
		e := r.saved[0]
		r.saved = r.saved[1:]
		return e, nil
	}
	e, err := r.s.next()
	if err != nil {
		return e, err
	}
	switch e.Kind {
	case EventEntityStart:
		r.leaf = e.Entity == KindLeaf
		if r.leaf {
			r.encoding = transferEncoding(&r.s.hdr)
		}
	case EventEntityEnd:
		r.leaf = false
	}
	return e, nil
}

// Header returns the header block of the entity most recently started. It is
// valid until the next EventEntityStart and must not be modified.
func (r *Reader) Header() *Header { return &r.s.hdr }

// Content returns the body of the leaf just started, with its transfer
// encoding removed. Call it after the leaf's EventEntityStart and before its
// first EventBody. Reading it consumes the leaf's events up to, not including,
// its EventEntityEnd, including any not yet returned by Next; defects among
// them are returned by later calls to Next. Calling Next abandons it.
//
// For an entity that is not a leaf, the returned Decoder fails.
func (r *Reader) Content() *Decoder {
	if !r.leaf {
		return NewDecoder(errReader{errNotLeaf}, EncodingBinary)
	}
	r.body = &bodyReader{r: r}
	return NewDecoder(r.body, r.encoding)
}

// Truncated reports that input beyond Limits.MaxTotalBytes was not read.
func (r *Reader) Truncated() bool { return r.s.truncated }

var (
	errNotLeaf   = errors.New("eml: Content of an entity that is not a leaf")
	errAbandoned = errors.New("eml: Reader.Next was called while its Content was being read")
)

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// bodyReader yields the bytes of the body events of one leaf.
type bodyReader struct {
	r    *Reader
	rest []byte
	done bool
}

func (b *bodyReader) Read(p []byte) (int, error) {
	for len(b.rest) == 0 {
		if b.done {
			return 0, io.EOF
		}
		if b.r.body != b {
			return 0, errAbandoned
		}
		e, err := b.r.s.next()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		switch e.Kind {
		case EventBody:
			b.rest = e.data
		case EventDefect:
			b.r.saved = append(b.r.saved, e)
		case EventEntityEnd:
			// Leave it for Next.
			b.r.s.head--
			b.done = true
		}
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}
