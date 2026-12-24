package dbx

import (
	"io"
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// defect makes a defect of this file.
func (s *source) defect(code item.Code, offset int64) item.Defect {
	d := defect(code, offset)
	d.File = s.name
	return d
}

func (s *source) report(code item.Code, offset int64) {
	s.log.add(s.defect(code, offset))
}

// Segment is one piece of a message's text, as [ParseSegment] finds it.
type Segment struct {
	// Deleted reports a segment the file has freed. Freeing overwrites the
	// first four bytes of the text and loses the length.
	Deleted bool
	// TextStart and TextLength are where the text lies, counted from the start
	// of the segment. TextLength never exceeds what a segment holds, but the
	// data given may be shorter.
	TextStart, TextLength int
	// TextLengthKnown is false for a freed segment, whose TextLength is the
	// whole of its space.
	TextLengthKnown bool
	// Next is the file position of the following segment, 0 at the end. A
	// freed segment keeps the value it had.
	Next int64
	// NextDeleted is the file position of the next freed object in the file's
	// list of them; 0 for a segment in use.
	NextDeleted int64
}

// SegmentSize is the number of bytes a segment occupies in a file.
const SegmentSize = segmentSize

// ParseSegment reads a message segment found anywhere. data starts at the
// segment and offset is the file position data was found at, which the segment
// must state about itself. ok is false when data holds no such segment.
func ParseSegment(data []byte, offset int64) (seg Segment, ok bool) {
	if len(data) < segmentHeader || !marked(data, offset) {
		return Segment{}, false
	}
	body, third := le.Uint32(data[4:]), le.Uint32(data[8:])
	next := int64(le.Uint32(data[12:]))
	switch {
	case body == segmentText:
		return Segment{TextStart: segmentHeader, TextLength: int(min(third, segmentText)), TextLengthKnown: true, Next: next}, true
	case body == freedBody && third == segmentSize && len(data) >= segmentHeader+4:
		return Segment{Deleted: true, TextStart: segmentHeader + 4, TextLength: freedBody, Next: next,
			NextDeleted: int64(le.Uint32(data[16:]))}, true
	}
	return Segment{}, false
}

// Chain describes the text of one message as far as it has been followed.
type Chain struct {
	// Length is the number of bytes of text.
	Length int64
	// Segments is the number of segments holding them.
	Segments int
	// Defects says why the text was cut, or what is doubtful about it.
	Defects []item.Defect
}

// chain follows the linked segments of one message.
type chain struct {
	src *source
	// budget is shared by the messages of a file, and message is this one's
	// place in the listing.
	budget   *textBudget
	message  int
	declared int64 // the length the record states, -1 for none
	record   int64 // the record's position, for a length that differs
	next     int64
	// Brent's cycle detection: the mark moves up at each power of two, so a
	// loop is met without remembering the segments passed.
	mark       int64
	power, lap int
	info       Chain
	window     []byte // bytes read ahead, from windowAt
	windowAt   int64
}

// windowSize is how much is read at once; segments usually follow each other.
const windowSize = 8 * segmentSize

func newChain(s *source, first, declared, record int64) chain {
	return chain{src: s, next: first, mark: first, power: 1, declared: declared, record: record}
}

// at returns n bytes of the file from off, which the caller knows are there.
func (c *chain) at(off int64, n int) ([]byte, error) {
	if off < c.windowAt || off+int64(n) > c.windowAt+int64(len(c.window)) {
		size := min(c.src.size-off, windowSize)
		c.window = slices.Grow(c.window[:0], int(size))[:size]
		c.windowAt = off
		if err := c.src.read(c.window, off); err != nil {
			c.window = c.window[:0]
			return nil, err
		}
	}
	i := off - c.windowAt
	return c.window[i : i+int64(n)], nil
}

func (c *chain) report(code item.Code, offset int64) {
	c.info.Defects = append(c.info.Defects, c.src.defect(code, offset))
	c.src.report(code, offset)
}

// stop ends the chain because of a defect.
func (c *chain) stop(code item.Code, offset int64) {
	c.report(code, offset)
	c.next = 0
}

// step returns the next segment's text, valid until the following call, or
// io.EOF after the last.
func (c *chain) step() ([]byte, error) {
	off := c.next
	if off == 0 {
		return nil, io.EOF
	}
	s := c.src
	if !s.inObjects(off, segmentHeader) {
		c.stop(DefectChainBroken, off)
		return nil, io.EOF
	}
	// A sound file holds no more segments than fit in it.
	if int64(c.info.Segments) > s.size/segmentSize {
		c.stop(DefectChainLoop, off)
		return nil, io.EOF
	}
	head, err := c.at(off, segmentHeader)
	if err != nil {
		return nil, err
	}
	body, length := le.Uint32(head[4:]), le.Uint32(head[8:])
	if !marked(head, off) || body == freedBody && length == segmentSize {
		c.stop(DefectChainBroken, off)
		return nil, io.EOF
	}
	next := int64(le.Uint32(head[12:]))
	n := int64(length)
	if held := min(int64(body), segmentText, s.size-off-segmentHeader); n > held {
		n = held
		c.report(DefectBadSegmentLength, off)
	}
	cut := n > s.limits.MaxMessageBytes-c.info.Length
	if cut {
		n = s.limits.MaxMessageBytes - c.info.Length
	}
	over := false
	if c.budget != nil {
		if allowed := c.budget.take(c.message, c.info.Length+n); allowed < c.info.Length+n {
			n, over = allowed-c.info.Length, true
		}
	}
	text, err := c.at(off+segmentHeader, int(n))
	if err != nil {
		return nil, err
	}
	c.info.Length += n
	c.info.Segments++

	if over {
		c.stop(DefectTextLimit, off)
		return text, nil
	}
	if cut {
		c.stop(DefectChainLoop, off)
		return text, nil
	}
	if c.lap == c.power {
		c.mark, c.power, c.lap = off, c.power*2, 0
	}
	c.lap++
	c.next = next
	switch {
	case next != 0 && (next == c.mark || next == off):
		c.stop(DefectChainLoop, next)
	case next == 0 && c.declared >= 0 && c.declared != c.info.Length && len(c.info.Defects) == 0:
		c.report(DefectAmbiguousDeclaredLength, c.record)
	}
	return text, nil
}

// textBudget is what the messages of a file may still read between them. A
// message read again costs nothing more.
type textBudget struct {
	mu      sync.Mutex
	left    int64
	granted map[int]int64 // by the message's place in the listing
}

// take returns how much of length bytes the message may read.
func (b *textBudget) take(message int, length int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	have := b.granted[message]
	if length <= have {
		return length
	}
	more := min(length-have, b.left)
	if more > 0 {
		b.left -= more
		have += more
		b.granted[message] = have
	}
	return have
}

// measure follows the chain to its end without keeping the text.
func (c *chain) measure() (Chain, error) {
	for {
		if _, err := c.step(); err == io.EOF {
			return c.info, nil
		} else if err != nil {
			return c.info, err
		}
	}
}

// TextReader reads the text of one message forward, a segment at a time. It is
// not safe for concurrent use.
type TextReader struct {
	chain  chain
	rest   []byte // unread text of the current segment
	err    error
	closer io.Closer
}

// NewTextReader reads the text whose first segment is at offset in a file of
// size bytes, without reading anything else of the file: for a segment found by
// [ParseSegment], or a [Message.TextOffset] kept from an earlier listing. An
// offset of 0 is an empty text.
func NewTextReader(r io.ReaderAt, size, offset int64, opts ...Option) *TextReader {
	limits := newConfig(opts).limits
	s := &source{r: r, size: size, limits: limits, log: &defectLog{max: limits.MaxDefects}}
	return &TextReader{chain: newChain(s, offset, -1, -1)}
}

// Read implements io.Reader. Damage ends the text early with io.EOF and is
// reported by Chain; other errors are those of the underlying file.
func (t *TextReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if len(t.rest) == 0 {
			if t.err != nil {
				break
			}
			// The text lies in the chain's window, so it is copied out
			// before the next step.
			t.rest, t.err = t.chain.step()
			continue
		}
		m := copy(p[n:], t.rest)
		t.rest = t.rest[m:]
		n += m
	}
	if n == 0 && len(p) > 0 {
		return 0, t.err
	}
	return n, nil
}

// Chain describes what has been read so far; after io.EOF, the whole text.
func (t *TextReader) Chain() Chain {
	c := t.chain.info
	c.Defects = slices.Clone(c.Defects)
	return c
}

// Close releases the file the reader opened, if any.
func (t *TextReader) Close() error {
	if t.closer == nil {
		return nil
	}
	c := t.closer
	t.closer = nil
	return c.Close()
}
