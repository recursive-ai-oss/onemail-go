package smtp

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Message is the content to send, in one of three forms. Bcc and Resent-Bcc
// fields of its header are not sent, whatever the form; their addresses are
// among the recipients taken from the header.
type Message struct {
	tree *eml.Message
	data []byte

	stream *bufio.Reader
	size   int64   // of the stream, -1 unknown
	head   *header // of the stream, once read
	spent  bool    // the stream's body has been taken
}

// FromMessage sends a MIME message, which is not changed. It is written as it
// is sent, so large attachments are not held in memory, unless it has to be
// re-encoded for the server.
func FromMessage(m *eml.Message) *Message { return &Message{tree: m} }

// FromBytes sends a message held in memory. data must not be changed while it
// is in use.
func FromBytes(data []byte) *Message { return &Message{data: data} }

// FromReader sends a message read from r, never holding it whole. size is its
// length in bytes, or -1 when unknown. It can be sent once. Being read only
// once, it cannot be re-encoded for a server without 8BITMIME: 8-bit content
// for such a server ends the session with ErrDowngradeRefused.
//
// Binary content is never rewritten: a message whose header says
// Content-Transfer-Encoding: binary is sent unaltered with BINARYMIME, and
// refused without it. A part that says so inside a message whose header does
// not is only met after the body has been declared, and ends the session with
// ErrDowngradeRefused; a multipart that holds binary parts should say so in its
// own header (RFC 2045 section 6.4).
func FromReader(r io.Reader, size int64) *Message {
	return &Message{stream: bufio.NewReaderSize(r, 4096), size: max(size, -1)}
}

// header is a message's header block.
type header struct {
	all  []byte // as it is, for the envelope
	sent []byte // without the blind copy fields
}

// maxHeader bounds the header block, which is read whole to take the blind
// copy fields out.
const maxHeader = 1 << 20

// readHeader reads up to the empty line that ends a header. Lines end at CRLF,
// LF or a bare CR, so that no blind copy field hides behind a line end that
// becomes CRLF on the way.
func readHeader(r *bufio.Reader) (*header, error) {
	// Room for an ordinary header block.
	h := &header{all: make([]byte, 0, 1024), sent: make([]byte, 0, 1024)}
	hidden := false
	for {
		start := len(h.all)
		var end byte
		for end != '\r' && end != '\n' {
			c, err := r.ReadByte()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if len(h.all) >= maxHeader {
				return nil, &item.LimitError{Limit: "header block", Max: maxHeader}
			}
			h.all, end = append(h.all, c), c
		}
		if end == '\r' {
			if next, err := r.Peek(1); err == nil && next[0] == '\n' {
				r.ReadByte()
				h.all = append(h.all, '\n')
			}
		}
		line := h.all[start:]
		if len(line) == 0 {
			return h, nil
		}
		if line[0] != ' ' && line[0] != '\t' {
			name, _, found := bytes.Cut(line, []byte(":"))
			hidden = found && isBlindCopy(string(bytes.TrimRight(name, " \t")))
		}
		empty := line[0] == '\r' || line[0] == '\n'
		if !hidden || empty {
			h.sent = append(h.sent, line...)
		}
		if empty {
			return h, nil
		}
	}
}

func isBlindCopy(name string) bool {
	return strings.EqualFold(name, "Bcc") || strings.EqualFold(name, "Resent-Bcc")
}

// open returns the header and a reader of what follows it.
func (m *Message) open() (*header, io.ReadCloser, error) {
	switch {
	case m.stream != nil:
		if m.spent {
			return nil, nil, argumentError("a message from a reader can be sent once")
		}
		if m.head == nil {
			h, err := readHeader(m.stream)
			if err != nil {
				return nil, nil, err
			}
			m.head = h
		}
		return m.head, io.NopCloser(m.stream), nil
	}
	var body io.ReadCloser
	var r *bufio.Reader
	if m.tree != nil {
		p := newTreeReader(m.tree)
		r = bufio.NewReader(p)
		body = readCloser{r, p}
	} else {
		// Only the header is read through the buffer: longer reads pass it by.
		r = bufio.NewReaderSize(bytes.NewReader(m.data), int(min(int64(len(m.data))+1, 512)))
		body = io.NopCloser(r)
	}
	h, err := readHeader(r)
	if err != nil {
		body.Close()
		return nil, nil, err
	}
	return h, body, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// renderedMax is the largest message built as a tree that is written once into
// memory and sent from there.
const renderedMax = 64 << 10

var errTooLarge = errors.New("smtp: too large to hold")

type boundedBuffer []byte

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > renderedMax-len(*b) {
		return 0, errTooLarge
	}
	*b = append(*b, p...)
	return len(p), nil
}

// rendered returns a small tree as a message of bytes, so that it is written
// once and not once to measure it and again to send it. It returns m itself for
// any other message, and for a tree that is large or cannot be written, which
// the ordinary way then reports.
func (m *Message) rendered() *Message {
	if m.tree == nil {
		return m
	}
	// Content that was added and is known to be too large is not encoded just
	// to find that out.
	var added int64
	for e := range m.tree.Root.All() {
		if start, _ := e.Range(); start >= 0 || e.Kind() != eml.KindLeaf {
			continue
		}
		if c := e.Content(); c != nil {
			n, err := c.Size()
			if added += n; err != nil || added > renderedMax {
				return m
			}
		}
	}
	var b boundedBuffer
	if _, err := m.tree.WriteTo(&b); err != nil || b == nil {
		return m
	}
	return &Message{data: b}
}

// treeReader reads a message as it is written.
type treeReader struct {
	*io.PipeReader
	done chan struct{}
}

func newTreeReader(m *eml.Message) *treeReader {
	r, w := io.Pipe()
	t := &treeReader{r, make(chan struct{})}
	go func() {
		defer close(t.done)
		_, err := m.WriteTo(w)
		w.CloseWithError(err)
	}()
	return t
}

// Close stops the writing and waits for it, so that the message is no longer
// read when Close returns.
func (t *treeReader) Close() error {
	t.PipeReader.CloseWithError(errors.New("smtp: abandoned"))
	<-t.done
	return nil
}
