package eml

// The tree keeps each entity as ranges of the input, so that writing an
// unchanged message copies the input back.

import (
	"bytes"
	"errors"
	"io"
	"slices"

	"recursiveai.org/go/onemail/item"
)

// source is the input of a parsed message: data, or else ra.
type source struct {
	data []byte
	ra   io.ReaderAt
	// eol is the first line ending of the input, "" when it has none.
	eol string
}

// delimLine is a delimiter line: a range of the source, or one to be made.
type delimLine struct {
	span
	generated bool
	// lead and tail report that the range starts and ends with a line ending.
	lead, tail bool
}

// span is a range of the source.
type span struct{ off, n int64 }

// extend adds the bytes from start to end, which follow those of s.
func (s *span) extend(start, end int64) {
	if s.n == 0 {
		s.off = start
	}
	s.n = end - s.off
}

func (e *Entity) ranged(s span) *spanContent { return &spanContent{e.src, s} }

// spanContent is a range of the source as item.Content.
type spanContent struct {
	src *source
	span
}

func (c *spanContent) reader() io.Reader {
	switch {
	case c.n == 0:
		return bytes.NewReader(nil)
	case c.src.data != nil:
		return bytes.NewReader(c.src.data[c.off : c.off+c.n])
	}
	return io.NewSectionReader(c.src.ra, c.off, c.n)
}

func (c *spanContent) Open() (io.ReadCloser, error) { return io.NopCloser(c.reader()), nil }
func (c *spanContent) Size() (int64, error)         { return c.n, nil }

// decodedContent is a body with its transfer encoding removed.
type decodedContent struct {
	raw      item.Content
	encoding TransferEncoding
	size     int64
}

// wholeDecode is the largest body held in memory that is decoded in one step.
const wholeDecode = 64 << 10

// decoded reads a body decoded in one step, and tells its length.
type decoded struct {
	*bytes.Reader
	all []byte
}

func (decoded) Close() error { return nil }

// DecodedBytes is the whole body, which belongs to this reader alone, for a
// caller that would otherwise copy it.
func (d decoded) DecodedBytes() []byte { return d.all }

func (c *decodedContent) Open() (io.ReadCloser, error) {
	if span, ok := c.raw.(*spanContent); ok && span.src.data != nil && span.n <= wholeDecode {
		state := transferState{encoding: c.encoding}
		size := span.n
		if c.encoding == EncodingBase64 {
			size = span.n/4*3 + 3
		}
		out, _ := state.decode(make([]byte, 0, size), span.src.data[span.off:span.off+span.n], true)
		return decoded{bytes.NewReader(out), out}, nil
	}
	r, err := c.raw.Open()
	if err != nil {
		return nil, err
	}
	d := NewDecoder(r, c.encoding)
	if span, ok := c.raw.(*spanContent); ok {
		d.hint = span.n
	}
	return struct {
		io.Reader
		io.Closer
	}{d, r}, nil
}

func (c *decodedContent) Size() (int64, error) { return contentSize(c, &c.size) }

// Prefix copies the first bytes of the decoded body into p without decoding the
// rest, for a caller that looks for a signature. ok is false when that takes
// more than the start of a body held in memory.
func (c *decodedContent) Prefix(p []byte) (n int, ok bool) {
	span, inMemory := c.raw.(*spanContent)
	if !inMemory || span.src.data == nil {
		return 0, false
	}
	// Room for the longest form, escapes and line breaks included.
	limit := min(span.n, int64(8*len(p)+64))
	state := transferState{encoding: c.encoding}
	out, _ := state.decode(make([]byte, 0, limit), span.src.data[span.off:span.off+limit], limit == span.n)
	if len(out) < len(p) && limit < span.n {
		return 0, false
	}
	return copy(p, out), true
}

// contentSize reads c once to count it, and remembers the answer in size.
func contentSize(c item.Content, size *int64) (int64, error) {
	if *size >= 0 {
		return *size, nil
	}
	r, err := c.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return 0, err
	}
	*size = n
	return n, nil
}

// treeContent is the bytes of an entity as it would be written.
type treeContent struct{ e *Entity }

func (c treeContent) pieces() (pieces []item.Content, err error) {
	if err := c.e.prepare(); err != nil {
		return nil, err
	}
	err = c.e.walk(c.e.lineEnding(), false, func(data []byte, rest item.Content, _ bool) error {
		if rest == nil {
			rest = item.Bytes(data)
		}
		pieces = append(pieces, rest)
		return nil
	})
	return pieces, err
}

func (c treeContent) Open() (io.ReadCloser, error) {
	pieces, err := c.pieces()
	if err != nil {
		return nil, err
	}
	return &chain{pieces: pieces}, nil
}

func (c treeContent) Size() (int64, error) {
	pieces, err := c.pieces()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, p := range pieces {
		n, err := p.Size()
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// chain reads pieces one after another, opening each only when reached.
type chain struct {
	pieces []item.Content
	open   io.ReadCloser
}

func (c *chain) Read(p []byte) (int, error) {
	for {
		if c.open == nil {
			if len(c.pieces) == 0 {
				return 0, io.EOF
			}
			r, err := c.pieces[0].Open()
			if err != nil {
				return 0, err
			}
			c.open, c.pieces = r, c.pieces[1:]
		}
		n, err := c.open.Read(p)
		if err == io.EOF {
			err = c.open.Close()
			c.open = nil
			if n == 0 && err == nil {
				continue
			}
		}
		return n, err
	}
}

func (c *chain) Close() error {
	if c.open == nil {
		return nil
	}
	err := c.open.Close()
	c.open, c.pieces = nil, nil
	return err
}

// encodedContent is content with a transfer encoding applied.
type encodedContent struct {
	src      item.Content
	encoding TransferEncoding
	eol      string
	size     int64
}

func (c *encodedContent) Open() (io.ReadCloser, error) {
	r, err := c.src.Open()
	if err != nil {
		return nil, err
	}
	e := &encodingReader{src: r}
	e.enc = encoderFor(&e.out, c.encoding, c.eol)
	return e, nil
}

func (c *encodedContent) Size() (int64, error) { return contentSize(c, &c.size) }

// encodingReader pulls the source through an encoder.
type encodingReader struct {
	src  io.ReadCloser
	enc  io.WriteCloser
	out  bytes.Buffer
	in   []byte
	done bool
	used bool // Read has been called
}

// WriteTo encodes straight into w, without passing through the reader's
// buffers.
func (e *encodingReader) WriteTo(w io.Writer) (int64, error) {
	if e.used {
		return io.Copy(w, struct{ io.Reader }{e})
	}
	e.used, e.done = true, true
	n := &counter{w: w}
	if enc, ok := e.enc.(*encoder); ok {
		enc.w = n
	}
	if _, err := io.Copy(e.enc, e.src); err != nil {
		return n.n, err
	}
	return n.n, e.enc.Close()
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (r *encodingReader) Read(p []byte) (int, error) {
	r.used = true
	if r.in == nil {
		r.in = make([]byte, 16<<10)
	}
	for r.out.Len() == 0 {
		if r.done {
			return 0, io.EOF
		}
		n, err := r.src.Read(r.in)
		if _, werr := r.enc.Write(r.in[:n]); werr != nil {
			return 0, werr
		}
		if err == io.EOF {
			r.done = true
			if err := r.enc.Close(); err != nil {
				return 0, err
			}
		} else if err != nil {
			return 0, err
		}
	}
	return r.out.Read(p)
}

func (r *encodingReader) Close() error { return r.src.Close() }

// lazyBody is new content in its transfer encoding, chosen when first wanted.
type lazyBody struct {
	e *Entity
}

func (b *lazyBody) content() (item.Content, error) {
	if b.e.encoding == "" {
		if err := b.e.resolve(); err != nil {
			return nil, err
		}
	}
	return b.e.transport(b.e.lineEnding()), nil
}

func (b *lazyBody) Open() (io.ReadCloser, error) {
	c, err := b.content()
	if err != nil {
		return nil, err
	}
	return c.Open()
}

func (b *lazyBody) Size() (int64, error) {
	c, err := b.content()
	if err != nil {
		return 0, err
	}
	return c.Size()
}

// transport is a leaf's new content as it is written.
func (e *Entity) transport(eol string) item.Content {
	switch e.encoding {
	case EncodingBase64, EncodingQuotedPrintable, EncodingUUEncode:
		return &encodedContent{src: e.content, encoding: e.encoding, eol: eol, size: -1}
	}
	return e.content
}

type step struct {
	e  *Entity
	do stepKind
	// i is the part a delimiter line stands before. preamble says that the
	// multipart has one, which is asked once.
	i        int
	preamble bool
}

type stepKind int8

const (
	stepEntity stepKind = iota
	stepDelimiter
	stepClosing
	stepEpilogue
)

// walk yields the pieces of e in the order they are written: bytes in memory, or
// content still to be read. body tells what a part, a preamble or an epilogue
// holds from the lines of the structure around it. eol ends the lines that are
// generated; final says that nothing follows e. It does not recurse.
func (e *Entity) walk(eol string, final bool, yield func(data []byte, rest item.Content, body bool) error) error {
	var first [4]step
	stack := append(first[:0], step{e: e})
	w := walker{yield: yield, eol: eol, atStart: true}
	for len(stack) > 0 && w.err == nil {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x := next.e
		switch next.do {
		case stepDelimiter:
			w.partDelimiter(x, next.i, next.preamble)
			continue
		case stepClosing:
			w.closing(x, final && x == e, next.preamble)
			continue
		case stepEpilogue:
			w.epilogue(x)
			continue
		}
		if x.envelope.n > 0 {
			w.ranged(x.src, x.envelope, false)
		}
		// ended says that the last header line has its line ending.
		ended := true
		for _, f := range x.Header.fields {
			if !ended {
				w.newLine()
			}
			line := f.line
			if f.start < 0 && eol == "\n" {
				line = bytes.ReplaceAll(line, []byte("\r\n"), []byte("\n"))
			}
			w.write(line, false)
			ended = bytes.HasSuffix(line, []byte("\n"))
		}
		switch {
		case x.separator.n > 0:
			if !ended {
				w.newLine()
			}
			w.ranged(x.src, x.separator, false)
		case x.src == nil:
			if !ended {
				w.newLine()
			}
			w.newLine()
		case (x.Header.changed || x.content != nil || x.raw != nil) && x.hasBody():
			// An edited block that had no empty line after it needs one.
			if !ended {
				w.newLine()
			}
			w.newLine()
		}
		switch x.kind {
		case KindLeaf:
			switch {
			case x.raw != nil:
				w.content(x.raw)
			case x.content != nil:
				w.content(x.transport(eol))
			case x.body.n > 0:
				w.ranged(x.src, x.body, true)
			}
		case KindMessage:
			if x.embedded != nil {
				stack = append(stack, step{e: x.embedded})
			}
		case KindMultipart:
			if x.newPreamble != nil {
				w.content(x.newPreamble)
			} else if x.preamble.n > 0 {
				w.ranged(x.src, x.preamble, true)
			}
			has := !w.empty(x.newPreamble, x.preamble)
			// The stack is filled from the end.
			stack = append(stack, step{e: x, do: stepEpilogue}, step{e: x, do: stepClosing, preamble: has})
			for i := len(x.parts) - 1; i >= 0; i-- {
				stack = append(stack, step{e: x.parts[i]}, step{e: x, do: stepDelimiter, i: i, preamble: has})
			}
		}
	}
	return w.err
}

// walker writes the pieces that walk goes through.
type walker struct {
	yield func(data []byte, rest item.Content, body bool) error
	eol   string
	err   error
	// atStart is true until a byte has been written and after a line ending.
	atStart bool
}

func (w *walker) write(data []byte, body bool) {
	if w.err == nil && len(data) > 0 {
		w.atStart = data[len(data)-1] == '\n'
		w.err = w.yield(data, nil, body)
	}
}

func (w *walker) text(s string) { w.write([]byte(s), false) }

// The line endings, made once: what is yielded is only read.
var crlfBytes, lfBytes = []byte("\r\n"), []byte("\n")

func (w *walker) newLine() {
	switch w.eol {
	case "\r\n":
		w.write(crlfBytes, false)
	case "\n":
		w.write(lfBytes, false)
	default:
		w.text(w.eol)
	}
}

func (w *walker) ranged(src *source, s span, body bool) {
	switch {
	case w.err != nil || s.n == 0:
	case src.data != nil:
		w.write(src.data[s.off:s.off+s.n], body)
	default:
		var last [1]byte
		if _, err := src.ra.ReadAt(last[:], s.off+s.n-1); err != nil && err != io.EOF {
			w.err = err
			return
		}
		w.atStart = last[0] == '\n'
		w.err = w.yield(nil, &spanContent{src, s}, body)
	}
}

func (w *walker) content(c item.Content) {
	if w.err == nil {
		w.atStart = false
		w.err = w.yield(nil, c, true)
	}
}

func (w *walker) empty(set item.Content, read span) bool {
	if set == nil {
		return read.n == 0
	}
	n, err := set.Size()
	if w.err == nil {
		w.err = err
	}
	return n == 0
}

// delimiter writes a delimiter line that was read, under the boundary its
// multipart has now.
func (w *walker) delimiter(x *Entity, s span) {
	if x.readBoundary == "" {
		w.ranged(x.src, s, false)
		return
	}
	if w.err == nil {
		var line []byte
		if line, w.err = x.renamedDelimiter(s); w.err == nil {
			w.write(line, false)
		}
	}
}

// partDelimiter writes the line before part i of x.
func (w *walker) partDelimiter(x *Entity, i int, hasPreamble bool) {
	d := x.delims[i]
	if d.generated {
		if i > 0 || hasPreamble {
			w.newLine()
		}
		w.text("--" + x.boundary + w.eol)
		return
	}
	if !d.lead && !w.atStart {
		w.newLine()
	}
	w.delimiter(x, d.span)
	w.atStart = d.tail
}

// closing writes the closing delimiter of x; last says that nothing follows it.
func (w *walker) closing(x *Entity, last, hasPreamble bool) {
	switch c := x.closing; {
	case c.generated:
		if len(x.parts) > 0 || hasPreamble {
			w.newLine()
		}
		w.text("--" + x.boundary + "--")
		if last || x.newEpilogue != nil && !w.empty(x.newEpilogue, span{}) {
			w.newLine()
		}
	case c.n > 0:
		// The line ending before the line may have gone with
		// what stood in front of it.
		if !c.lead && !w.atStart {
			w.newLine()
		}
		w.delimiter(x, c.span)
		w.atStart = c.tail
	}
}

func (w *walker) epilogue(x *Entity) {
	if x.newEpilogue != nil {
		if !w.empty(x.newEpilogue, span{}) {
			if !w.atStart {
				w.newLine()
			}
			w.content(x.newEpilogue)
		}
	} else if x.epilogue.n > 0 {
		w.ranged(x.src, x.epilogue, true)
	}
}

// hasBody reports whether anything follows the header block of e.
func (e *Entity) hasBody() bool {
	switch e.kind {
	case KindLeaf:
		return e.body.n > 0 || e.raw != nil || e.content != nil
	case KindMessage:
		return e.embedded != nil
	}
	return true
}

func writeEntity(w io.Writer, e *Entity) (int64, error) {
	if err := e.prepare(); err != nil {
		return 0, err
	}
	g := gatherer{w: w}
	err := e.walk(e.lineEnding(), true, func(data []byte, rest item.Content, _ bool) error {
		// A text held in memory is gathered with the lines around it; a short
		// one that has to be encoded goes straight to where they are gathered.
		switch c := rest.(type) {
		case textContent:
			data, rest = c, nil
		case *encodedContent:
			if t, ok := c.src.(textContent); ok && len(t) < heldSize {
				return g.encode(c, t)
			}
		}
		if rest == nil && len(data) < heldSize {
			return g.hold(data)
		}
		// A short range of the source is gathered too: copied by itself, each
		// would cost a buffer larger than it is.
		if s, ok := rest.(*spanContent); ok && s.n < heldSize {
			return g.span(s)
		}
		if err := g.flush(); err != nil {
			return err
		}
		if rest == nil {
			return g.put(data)
		}
		r, err := rest.Open()
		if err != nil {
			return err
		}
		n, err := io.Copy(g.w, r)
		g.total += n
		if s, ok := rest.(*spanContent); ok && err == nil && n < s.n {
			err = io.ErrUnexpectedEOF
		}
		return errors.Join(err, r.Close())
	})
	// What came before a failure is written all the same.
	if ferr := g.flush(); err == nil {
		err = ferr
	}
	if g.borrowed != nil {
		outputs.Put(g.borrowed)
	}
	return g.total, err
}

// gatherer collects header and delimiter lines, so that the destination is not
// written to once for each.
type gatherer struct {
	w        io.Writer
	total    int64
	held     appender
	borrowed *[]byte
}

func (g *gatherer) put(data []byte) error {
	n, err := g.w.Write(data)
	g.total += int64(n)
	return err
}

func (g *gatherer) flush() error {
	if len(g.held) == 0 {
		return nil
	}
	err := g.put(g.held)
	g.held = g.held[:0]
	return err
}

func (g *gatherer) borrow() {
	if g.borrowed == nil {
		g.borrowed = outputs.Get().(*[]byte)
		g.held = (*g.borrowed)[:0]
	}
}

func (g *gatherer) hold(data []byte) error {
	if len(g.held)+len(data) > heldSize {
		if err := g.flush(); err != nil {
			return err
		}
	}
	g.borrow()
	g.held = append(g.held, data...)
	return nil
}

func (g *gatherer) span(c *spanContent) error {
	n := int(c.n)
	if len(g.held)+n > heldSize {
		if err := g.flush(); err != nil {
			return err
		}
	}
	g.borrow()
	at := len(g.held)
	g.held = slices.Grow(g.held, n)
	read, err := io.ReadFull(c.reader(), g.held[at:at+n])
	g.held = g.held[:at+read]
	// The source ended inside the range.
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return err
}

func (g *gatherer) encode(c *encodedContent, t textContent) error {
	if len(g.held) >= heldSize {
		if err := g.flush(); err != nil {
			return err
		}
	}
	g.borrow()
	g.held = appendEncoded(g.held, t, c.encoding, c.eol)
	return nil
}

// appender gathers what is written to it.
type appender []byte

func (a *appender) Write(p []byte) (int, error) {
	*a = append(*a, p...)
	return len(p), nil
}

// heldSize is how much of a message's small pieces one write takes. It is less
// than the capacity of the buffers in outputs.
const heldSize = 4 << 10

// build reads the whole of s into a tree.
func build(s *scanner, src *source) (*Entity, error) {
	var root *Entity
	var stack []*Entity
	defects := 0
	for {
		ev, err := s.next()
		if err == io.EOF {
			switch s.ending {
			case 'c':
				src.eol = "\r\n"
			case 'l':
				src.eol = "\n"
			}
			return root, nil
		}
		if err != nil {
			return nil, err
		}
		if ev.Kind == EventEntityStart {
			e := &Entity{kind: ev.Entity, src: src, start: ev.Start, Header: s.hdr,
				digest: s.stack[len(stack)].digest}
			if e.kind == KindMultipart {
				e.boundary = string(s.stack[len(stack)].boundary)
			}
			switch {
			case root == nil:
				root = e
			case stack[len(stack)-1].kind == KindMultipart:
				p := stack[len(stack)-1]
				p.parts = append(p.parts, e)
			default:
				stack[len(stack)-1].embedded = e
			}
			stack = append(stack, e)
			continue
		}
		e := stack[len(stack)-1]
		switch ev.Kind {
		case EventEnvelopeLine:
			e.envelope.extend(ev.Start, ev.End)
		case EventHeadersEnd:
			e.separator.extend(ev.Start, ev.End)
		case EventBody:
			e.body.extend(ev.Start, ev.End)
		case EventPreamble:
			e.preamble.extend(ev.Start, ev.End)
		case EventEpilogue:
			e.epilogue.extend(ev.Start, ev.End)
		case EventDelimiter:
			b := ev.Bytes()
			line := delimLine{span: span{ev.Start, ev.End - ev.Start},
				lead: b[0] != '-', tail: b[len(b)-1] == '\n'}
			// Two delimiter lines in a row hold no part between them
			// (RFC 2046 section 5.1.1): keep them as one delimiter.
			if n := len(e.parts); n > 0 && len(e.delims) == n {
				if p, prev := e.parts[n-1], e.delims[n-1]; p.start == p.end && prev.off+prev.n == p.start {
					e.parts, e.delims = e.parts[:n-1], e.delims[:n-1]
					line.span, line.lead = span{prev.off, ev.End - prev.off}, prev.lead
				}
			}
			if ev.Closing {
				e.closing = line
			} else {
				e.delims = append(e.delims, line)
			}
		case EventEntityEnd:
			e.end = ev.Start
			stack = stack[:len(stack)-1]
		case EventDefect:
			switch max := s.cfg.limits.MaxDefects; {
			case defects < max:
				e.defects = append(e.defects, ev.Defect)
			case defects == max:
				d := ev.Defect
				d.Code = item.DefectLimitExceeded
				e.defects = append(e.defects, d)
			}
			defects++
		}
	}
}
