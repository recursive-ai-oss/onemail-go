package eml

// The scanner splits a message into events. It is the one reading of MIME
// structure in this package: Reader returns its events, and Parse and
// ParseReaderAt build their trees from them.

import (
	"bytes"
	"io"
	"math"
	"slices"

	"recursiveai.org/go/onemail/item"
)

const (
	// maxPadding is the longest run of blanks a delimiter line may end with,
	// the line length limit of RFC 5322 section 2.1.1. It bounds the work of
	// testing one line.
	maxPadding = 998
	readSize   = 32 << 10
)

// frameState is where the scanner stands within one entity.
type frameState uint8

const (
	stateHeader frameState = iota
	stateBody
	statePreamble
	stateEpilogue
	stateMessage // the message inside is on the stack above
)

type frame struct {
	kind  EntityKind
	depth int
	state frameState
	// digest marks a part of a multipart/digest.
	digest bool

	boundary, trimmed []byte
	// childDigest says that the parts default to message/rfc822.
	childDigest bool
	// found is set by the first delimiter line, closed by the closing one.
	found, closed       bool
	likeLine, epilogued bool
}

type scanner struct {
	cfg config
	src io.Reader

	// buf holds input from offset base; pos is the first byte not yet consumed.
	buf       []byte
	base      int64
	pos       int
	eof       bool
	err       error
	truncated bool

	stack []frame
	// open lists the stack indexes of the multiparts still taking delimiters.
	open     []int
	entities int
	// noDelimiters is set when the entity limit is reached.
	noDelimiters bool
	// lineStart reports that pos is at the start of a line. It is false after
	// a header block that gave its last line ending to the delimiter after it.
	lineStart bool
	// ending is the first line ending seen, 'c' for CRLF and 'l' for LF.
	ending byte
	mixed  bool

	queue []Event
	head  int
	// hdr is the header block of the entity most recently started.
	hdr    Header
	fields []lineRange
	done   bool
}

type lineRange struct{ start, end int }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o(&c)
	}
	d := DefaultLimits()
	l := &c.limits
	limit := func(v *int, def int) {
		if *v == 0 {
			*v = def
		} else if *v < 0 {
			*v = math.MaxInt
		}
	}
	limit(&l.MaxDepth, d.MaxDepth)
	limit(&l.MaxEntities, d.MaxEntities)
	limit(&l.MaxHeaderBlockBytes, d.MaxHeaderBlockBytes)
	limit(&l.MaxHeaderFieldBytes, d.MaxHeaderFieldBytes)
	limit(&l.MaxHeadersPerEntity, d.MaxHeadersPerEntity)
	limit(&l.MaxBoundaryLength, d.MaxBoundaryLength)
	limit(&l.MaxDefects, d.MaxDefects)
	limit(&l.MaxReportFields, d.MaxReportFields)
	if l.MaxReportBytes == 0 {
		l.MaxReportBytes = d.MaxReportBytes
	}
	if l.MaxTotalBytes == 0 {
		l.MaxTotalBytes = d.MaxTotalBytes
	} else if l.MaxTotalBytes < 0 {
		l.MaxTotalBytes = math.MaxInt64
	}
	return c
}

func (s *scanner) start() {
	s.stack = append(s.stack[:0], frame{kind: KindLeaf})
	s.entities = 1
	s.lineStart = true
	// Room for the fields of an ordinary header block.
	s.fields = make([]lineRange, 0, 16)
}

// fill reads more input, discarding what has been consumed. It must not be
// called while events that cover bytes are waiting.
func (s *scanner) fill() {
	if s.eof {
		return
	}
	// Moving the rest down only when it is the smaller half keeps the copying
	// linear in the input.
	if s.pos > 0 && s.pos >= len(s.buf)-s.pos {
		s.base += int64(s.pos)
		s.buf = s.buf[:copy(s.buf, s.buf[s.pos:])]
		s.pos = 0
	}
	if cap(s.buf)-len(s.buf) < readSize/4 {
		s.buf = slices.Grow(s.buf, max(readSize, len(s.buf)))
	}
	room := s.buf[len(s.buf):cap(s.buf)]
	// One byte past the limit shows that there is more.
	if left := s.cfg.limits.MaxTotalBytes - s.base - int64(len(s.buf)); left < int64(len(room)) {
		room = room[:left+1]
	}
	var n int
	var err error
	for tries := 0; n == 0 && err == nil; tries++ {
		if tries == 100 {
			err = io.ErrNoProgress
			break
		}
		n, err = s.src.Read(room)
	}
	s.buf = s.buf[:len(s.buf)+n]
	if err != nil {
		s.eof = true
		if err != io.EOF {
			s.err = err
		}
	}
	if over := s.base + int64(len(s.buf)) - s.cfg.limits.MaxTotalBytes; over > 0 {
		s.buf = s.buf[:len(s.buf)-int(over)]
		s.truncated, s.eof, s.err = true, true, nil
	}
}

// next returns the next event, or io.EOF.
func (s *scanner) next() (Event, error) {
	for s.head == len(s.queue) {
		if s.err != nil {
			return Event{}, s.err
		}
		if s.done {
			return Event{}, io.EOF
		}
		s.queue, s.head = s.queue[:0], 0
		s.step()
	}
	e := s.queue[s.head]
	s.head++
	if e.End > e.Start {
		i, j := int(e.Start-s.base), int(e.End-s.base)
		e.data = s.buf[i:j:j]
	}
	return e, nil
}

// emit queues an event of the entity on top of the stack, covering n bytes from
// the offset at.
func (s *scanner) emit(kind EventKind, at int64, n int) *Event {
	f := &s.stack[len(s.stack)-1]
	s.queue = append(s.queue, Event{Kind: kind, Entity: f.kind, Depth: f.depth, Start: at, End: at + int64(n)})
	return &s.queue[len(s.queue)-1]
}

func (s *scanner) defect(code item.Code, at int64) {
	s.emit(EventDefect, at, 0).Defect = item.Defect{Family: Family, Code: code, Offset: at}
}

func (s *scanner) offset() int64 { return s.base + int64(s.pos) }

// lineEnding records the line ending that closes line and reports the first one
// that differs.
func (s *scanner) lineEnding(line []byte, at int64) {
	n := len(line)
	if n == 0 || line[n-1] != '\n' {
		return
	}
	kind, i := byte('l'), n-1
	if n > 1 && line[n-2] == '\r' {
		kind, i = 'c', n-2
	}
	if s.ending == 0 {
		s.ending = kind
	} else if s.ending != kind && !s.mixed {
		s.mixed = true
		s.defect(DefectMixedLineEndings, at+int64(i))
	}
}

func (s *scanner) step() {
	if len(s.stack) == 0 {
		s.done = true
		return
	}
	switch s.stack[len(s.stack)-1].state {
	case stateHeader:
		s.header()
	default:
		s.text()
	}
}

// matchResult says how a line compares with the open boundaries.
type matchResult uint8

const (
	noMatch matchResult = iota
	isDelimiter
	// likeDelimiter starts with "--" and a boundary but goes on with other text.
	likeDelimiter
	// needMore cannot be told until more has been read.
	needMore
)

type delimiter struct {
	frame   int
	closing bool
	// length counts the line and its ending.
	length int
}

// matchLine tests the start of b against one boundary.
func matchLine(b, boundary []byte, eof bool) (matchResult, delimiter) {
	var d delimiter
	n := 2 + len(boundary)
	for i := 0; i < n; i++ {
		if i == len(b) {
			if eof {
				return noMatch, d
			}
			return needMore, d
		}
		if i < 2 && b[i] != '-' || i >= 2 && b[i] != boundary[i-2] {
			return noMatch, d
		}
	}
	i := n
	if i < len(b) && b[i] == '-' {
		if i+1 == len(b) {
			if eof {
				return likeDelimiter, d
			}
			return needMore, d
		}
		if b[i+1] != '-' {
			return likeDelimiter, d
		}
		d.closing = true
		i += 2
	}
	for pad := i; i < len(b) && (b[i] == ' ' || b[i] == '\t'); i++ {
		if i-pad >= maxPadding {
			return likeDelimiter, d
		}
	}
	switch {
	case i == len(b):
		if !eof {
			return needMore, d
		}
		d.length = i
	case b[i] == '\n':
		d.length = i + 1
	case b[i] != '\r':
		return likeDelimiter, d
	case i+1 == len(b):
		if eof {
			return likeDelimiter, d
		}
		return needMore, d
	case b[i+1] != '\n':
		return likeDelimiter, d
	default:
		d.length = i + 2
	}
	return isDelimiter, d
}

// match tests the line at the start of b against every open multipart, the
// innermost first and each boundary as written before without its trailing
// space.
func (s *scanner) match(b []byte) (matchResult, delimiter) {
	if s.noDelimiters || len(b) >= 2 && (b[0] != '-' || b[1] != '-') {
		return noMatch, delimiter{}
	}
	result := noMatch
	for i := len(s.open) - 1; i >= 0; i-- {
		f := &s.stack[s.open[i]]
		for _, boundary := range [2][]byte{f.boundary, f.trimmed} {
			if boundary == nil {
				continue
			}
			r, d := matchLine(b, boundary, s.eof)
			switch r {
			case isDelimiter, needMore:
				d.frame = s.open[i]
				return r, d
			case likeDelimiter:
				result = likeDelimiter
			}
		}
	}
	return result, delimiter{}
}

// lineBreak returns how many bytes of b before i are the line ending there.
func lineBreak(b []byte, i int) int {
	switch {
	case i == 0 || b[i-1] != '\n':
		return 0
	case i > 1 && b[i-2] == '\r':
		return 2
	}
	return 1
}

var newlineDashes = []byte("\n--")

// text emits the next piece of a body, preamble or epilogue, or what ends it.
func (s *scanner) text() {
	for {
		top := len(s.stack) - 1
		f := &s.stack[top]
		kind := EventBody
		switch f.state {
		case statePreamble:
			kind = EventPreamble
		case stateEpilogue:
			kind = EventEpilogue
		}
		b := s.buf[s.pos:]
		// own is set while a closed multipart is watched for further lines
		// that look like its delimiters.
		own := f.closed && !f.epilogued && !s.noDelimiters
		if (len(s.open) == 0 || s.noDelimiters) && !own {
			if len(b) > 0 {
				s.chunk(kind, len(b))
				return
			}
			if s.eof {
				s.finish()
				return
			}
			s.fill()
			continue
		}

		at := 0
		if !s.lineStart {
			at = -1
			if i := bytes.Index(b, newlineDashes); i >= 0 {
				at = i + 1
			}
		}
		likeAt, ownAt := -1, -1
		wait := false
		for at >= 0 {
			end := at - lineBreak(b, at)
			r, d := s.match(b[at:])
			if r == isDelimiter || r == needMore {
				if end > 0 {
					s.chunk(kind, end)
					s.textDefects(likeAt, ownAt, end)
					return
				}
				if r == needMore {
					wait = true
					break
				}
				s.delimit(d, at)
				return
			}
			if r == likeDelimiter && !f.likeLine && likeAt < 0 {
				likeAt = at
			}
			if own && ownAt < 0 {
				if r, _ := matchLine(b[at:], f.boundary, s.eof); r == isDelimiter {
					ownAt = at
				} else if r == needMore {
					if end > 0 {
						s.chunk(kind, end)
						s.textDefects(likeAt, ownAt, end)
						return
					}
					wait = true
					break
				}
			}
			i := bytes.Index(b[at:], newlineDashes)
			if i < 0 {
				break
			}
			at += i + 1
		}
		if !wait {
			// Keep back what may be the start of a delimiter.
			end := len(b)
			if !s.eof {
				if end >= 2 && b[end-1] == '-' && b[end-2] == '\n' {
					end--
				}
				if end >= 1 && b[end-1] == '\n' {
					end--
				}
				if end >= 1 && b[end-1] == '\r' {
					end--
				}
			}
			if end > 0 {
				s.chunk(kind, end)
				s.textDefects(likeAt, ownAt, end)
				return
			}
			if s.eof {
				s.finish()
				return
			}
		}
		s.fill()
	}
}

func (s *scanner) chunk(kind EventKind, n int) {
	s.emit(kind, s.offset(), n)
	s.pos += n
	s.lineStart = s.buf[s.pos-1] == '\n'
}

// textDefects reports the odd lines at likeAt and ownAt, counted from the start
// of the chunk of n bytes just emitted.
func (s *scanner) textDefects(likeAt, ownAt, n int) {
	f := &s.stack[len(s.stack)-1]
	start := s.offset() - int64(n)
	if likeAt >= 0 && likeAt < n {
		f.likeLine = true
		s.defect(DefectAmbiguousBoundaryLikeLine, start+int64(likeAt))
	}
	if ownAt >= 0 && ownAt < n {
		f.epilogued = true
		s.defect(DefectEpilogueHasDelimiter, start+int64(ownAt))
	}
}

// delimit handles the delimiter line that starts skip bytes after pos.
func (s *scanner) delimit(d delimiter, skip int) {
	start := s.offset()
	if !d.closing && s.entities >= s.cfg.limits.MaxEntities {
		s.noDelimiters = true
		s.defect(DefectEntityLimitExceeded, start+int64(skip))
		return
	}
	for len(s.stack)-1 > d.frame {
		s.pop(start)
	}
	n := skip + d.length
	line := s.buf[s.pos : s.pos+n]
	e := s.emit(EventDelimiter, start, n)
	e.Closing = d.closing
	s.lineEnding(line[:skip], start)
	s.lineEnding(line[skip:], start+int64(skip))
	s.pos += n
	s.lineStart = true
	f := &s.stack[d.frame]
	f.found = true
	if d.closing {
		f.closed, f.state = true, stateEpilogue
		s.open = s.open[:len(s.open)-1]
		return
	}
	s.entities++
	s.stack = append(s.stack, frame{kind: KindLeaf, depth: f.depth + 1, digest: f.childDigest})
}

// pop ends the entity on top of the stack.
func (s *scanner) pop(at int64) {
	f := &s.stack[len(s.stack)-1]
	if f.kind == KindMultipart && !f.closed && f.state != stateHeader {
		s.open = s.open[:len(s.open)-1]
		code := DefectMissingFinalBoundary
		if !f.found {
			code = DefectMissingStartBoundary
		}
		s.defect(code, at)
	}
	s.emit(EventEntityEnd, at, 0)
	s.stack = s.stack[:len(s.stack)-1]
}

// finish ends every entity at the end of the input.
func (s *scanner) finish() {
	at := s.offset()
	if s.truncated {
		s.defect(DefectTotalSizeLimitExceeded, at)
	}
	for len(s.stack) > 0 {
		s.pop(at)
	}
	s.done = true
}

// line returns the length of the line that starts rel bytes after pos, its
// ending included, reading as needed. A line longer than limit is returned cut,
// with a length above limit.
func (s *scanner) line(rel, limit int) int {
	searched := 0
	for {
		b := s.buf[s.pos+rel:]
		if i := bytes.IndexByte(b[searched:], '\n'); i >= 0 {
			return searched + i + 1
		}
		if s.eof || len(b) > limit {
			return len(b)
		}
		searched = len(b)
		s.fill()
	}
}

// header reads the header block of the entity on top of the stack and decides
// what its body is.
func (s *scanner) header() {
	limits := &s.cfg.limits
	depth := s.stack[len(s.stack)-1].depth
	s.fields = s.fields[:0]
	// All offsets are relative to pos, which filling may move in buf.
	var (
		rel, envelope, separator int
		stop                     item.Code
		stopAt                   int
		byDelimiter, clean       bool
		lineStart                = s.lineStart
	)
	for {
		for s.pos+rel+1 >= len(s.buf) && !s.eof {
			s.fill()
		}
		if s.pos+rel == len(s.buf) {
			break
		}
		if !lineStart && rel == 0 {
			// The delimiter that ended the block before stands here.
			byDelimiter = true
			break
		}
		room := min(limits.MaxHeaderFieldBytes, limits.MaxHeaderBlockBytes-rel)
		n := s.line(rel, max(room, maxPadding+limits.MaxBoundaryLength+8))
		b := s.buf[s.pos+rel:]
		line := b[:n]
		if line[0] == '\n' || n == 2 && line[0] == '\r' && line[1] == '\n' {
			separator, clean = n, true
			break
		}
		if len(s.open) > 0 && line[0] == '-' {
			r, _ := s.match(b)
			for r == needMore {
				s.fill()
				b = s.buf[s.pos+rel:]
				r, _ = s.match(b)
			}
			if r == isDelimiter {
				byDelimiter = true
				break
			}
			n = s.line(rel, max(room, maxPadding+limits.MaxBoundaryLength+8))
			line = s.buf[s.pos+rel : s.pos+rel+n]
		}
		continuation := line[0] == ' ' || line[0] == '\t'
		if rel == 0 && depth == 0 && s.offset() == 0 && n <= room &&
			isEnvelopeLine(line) {
			envelope, rel = n, n
			continue
		}
		if continuation && len(s.fields) == 0 {
			stop, stopAt = DefectHeaderContinuationWithoutHeader, rel
			break
		}
		// A line over a limit may not have been read to its end, so what it
		// lacks is judged only when it is within them.
		if !continuation && n <= room && bytes.IndexByte(line, ':') < 0 {
			stop, stopAt = DefectMissingHeaderBodySeparator, rel
			break
		}
		size, fieldStart := n, rel
		if continuation {
			fieldStart = s.fields[len(s.fields)-1].start
			size += rel - fieldStart
		}
		var over item.Code
		switch {
		case size > limits.MaxHeaderFieldBytes:
			over = DefectHeaderFieldLimitExceeded
		case n > limits.MaxHeaderBlockBytes-rel,
			!continuation && len(s.fields) >= limits.MaxHeadersPerEntity:
			over = DefectHeaderLimitExceeded
		}
		if over != "" {
			stop, stopAt = over, fieldStart
			if continuation {
				// The whole field goes to the body.
				s.fields = s.fields[:len(s.fields)-1]
				rel = fieldStart
			}
			break
		}
		if continuation {
			s.fields[len(s.fields)-1].end = rel + n
		} else {
			s.fields = append(s.fields, lineRange{rel, rel + n})
		}
		rel += n
	}

	block := s.buf[s.pos : s.pos+rel+separator]
	s.lineStart = true
	trimmed := 0
	if byDelimiter && rel > 0 {
		// The line ending before a boundary line belongs to the boundary.
		trimmed = lineBreak(block, rel)
		if trimmed > 0 {
			s.lineStart = false
			if n := len(s.fields); n > 0 {
				s.fields[n-1].end -= trimmed
			} else {
				envelope -= trimmed
			}
			rel -= trimmed
			block = block[:rel]
		}
	} else if byDelimiter && !lineStart {
		s.lineStart = false
	}
	if stop == "" && !clean && (len(s.fields) > 0 || envelope > 0) {
		stop, stopAt = DefectMissingHeaderBodySeparator, rel+trimmed
		if byDelimiter {
			stopAt = rel
		}
	}
	s.block(block, envelope, separator, stop, stopAt)
}

// block emits the header block and sets up the body after it.
func (s *scanner) block(block []byte, envelope, separator int, stop item.Code, stopAt int) {
	at := s.offset()
	// One event for each field and a few around them: make room once.
	s.queue = slices.Grow(s.queue, len(s.fields)+6)
	if s.src != nil {
		// The fields stay valid after the buffer has moved on.
		block = bytes.Clone(block)
	}
	var fields []Field
	if len(s.fields) > 0 {
		fields = make([]Field, len(s.fields))
		for i, r := range s.fields {
			line := block[r.start:r.end:r.end]
			fields[i] = Field{line: line, colon: bytes.IndexByte(line, ':'),
				start: at + int64(r.start), end: at + int64(r.end)}
		}
	}
	s.hdr = Header{fields: fields}
	if i := bytes.IndexByte(block, '\n'); i == 0 || i > 0 && block[i-1] != '\r' || i < 0 && s.ending == 'l' {
		s.hdr.eol = "\n"
	}

	top := len(s.stack) - 1
	f := &s.stack[top]
	var kindDefects found
	child := s.entityKind(f, &kindDefects)

	s.emit(EventEntityStart, at, 0)
	if envelope > 0 {
		s.emit(EventEnvelopeLine, at, envelope)
		s.lineEnding(block[:envelope], at)
	}
	for i := range fields {
		field := &fields[i]
		s.emit(EventHeader, field.start, int(field.end-field.start)).field = field
		for _, d := range field.byteDefects() {
			s.defect(d.Code, d.Offset)
		}
		s.lineEnding(field.line, field.start)
	}
	end := at + int64(len(block)-separator)
	s.emit(EventHeadersEnd, end, separator)
	s.lineEnding(block[len(block)-separator:], end)
	if stop != "" {
		s.defect(stop, at+int64(stopAt))
	}
	for _, d := range kindDefects {
		s.defect(d.Code, d.Offset)
	}
	s.pos += len(block)
	if child {
		s.entities++
		f.state = stateMessage
		s.stack = append(s.stack, frame{kind: KindLeaf, depth: f.depth + 1})
	}
}

// entityKind decides from the header block what the body of f holds, and
// reports whether a message starts inside it.
func (s *scanner) entityKind(f *frame, d *found) (message bool) {
	var contentType, encoding *Field
	for i := range s.hdr.fields {
		field := &s.hdr.fields[i]
		switch name := field.name(); {
		case isName(name, "content-type"):
			if contentType == nil {
				contentType = field
			} else {
				d.add(DefectAmbiguousDuplicateContentType, int(field.start))
			}
		case isName(name, "content-transfer-encoding"):
			if encoding == nil {
				encoding = field
			} else {
				d.add(DefectAmbiguousDuplicateTransferEncoding, int(field.start))
			}
		}
	}
	f.kind, f.state = KindLeaf, stateBody
	mediaType := "text/plain"
	if f.digest {
		mediaType = "message/rfc822"
	}
	var boundary []byte
	var hasBoundary bool
	if contentType != nil {
		v := parseValue(contentType.Raw())
		if t, ok := parseMediaType(v.value); ok {
			mediaType = t
			boundary, hasBoundary = v.boundary()
		} else {
			mediaType = "text/plain"
			d.add(DefectInvalidContentType, int(contentType.start))
		}
	}
	encoded := false
	if encoding != nil {
		e, known := parseEncoding(encoding.Raw())
		if !known {
			d.add(DefectUnknownTransferEncoding, int(encoding.start))
		}
		encoded = e == EncodingBase64 || e == EncodingQuotedPrintable
	}
	at := int(s.offset())
	if contentType != nil {
		at = int(contentType.start)
	}
	switch {
	case len(mediaType) > 10 && mediaType[:10] == "multipart/":
		switch {
		case !hasBoundary:
			d.add(DefectMultipartWithoutBoundary, at)
		case len(boundary) == 0:
			d.add(DefectEmptyBoundary, at)
		case len(boundary) > s.cfg.limits.MaxBoundaryLength:
			d.add(DefectBoundaryTooLong, at)
		case f.depth >= s.cfg.limits.MaxDepth:
			d.add(DefectDepthLimitExceeded, at)
		default:
			f.kind, f.state = KindMultipart, statePreamble
			f.boundary = boundary
			if t := bytes.TrimRight(boundary, " \t"); len(t) != len(boundary) {
				d.add(DefectBoundaryHasTrailingSpace, at)
				if len(t) > 0 {
					f.trimmed = t
				}
			}
			for _, i := range s.open {
				if bytes.Equal(s.stack[i].boundary, boundary) {
					d.add(DefectAmbiguousDuplicateBoundary, at)
					break
				}
			}
			if encoded {
				d.add(DefectAmbiguousEncodedComposite, at)
			}
			f.childDigest = mediaType == "multipart/digest"
			s.open = append(s.open, len(s.stack)-1)
		}
	case mediaType == "message/rfc822" || mediaType == "message/global":
		switch {
		case encoded:
			d.add(DefectAmbiguousEncodedComposite, at)
		case s.cfg.noEmbedded:
		case f.depth >= s.cfg.limits.MaxDepth:
			d.add(DefectDepthLimitExceeded, at)
		case s.entities >= s.cfg.limits.MaxEntities:
			d.add(DefectEntityLimitExceeded, at)
		default:
			f.kind = KindMessage
			return true
		}
	}
	return false
}

// isEnvelopeLine reports an mbox "From " line. "From : a@b" is not one: it is
// a header field in the obsolete syntax (RFC 5322 section 4.5).
func isEnvelopeLine(line []byte) bool {
	rest, ok := bytes.CutPrefix(line, []byte("From "))
	return ok && !bytes.HasPrefix(bytes.TrimLeft(rest, " \t"), []byte(":"))
}
