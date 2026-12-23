package eml

// The tree keeps each entity as ranges of the input, so that writing an
// unchanged message copies the input back.

import (
	"bytes"
	"errors"
	"io"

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

// walk yields the pieces of e in the order they are written: bytes in memory, or
// content still to be read. body tells what a part, a preamble or an epilogue
// holds from the lines of the structure around it. eol ends the lines that are
// generated; final says that nothing follows e. It does not recurse.
func (e *Entity) walk(eol string, final bool, yield func(data []byte, rest item.Content, body bool) error) error {
	type step struct {
		e *Entity
		// part is run in place of an entity.
		part func()
	}
	var err error
	// atStart is true until a byte has been written and after a line ending.
	atStart := true
	write := func(data []byte, body bool) {
		if err == nil && len(data) > 0 {
			atStart = data[len(data)-1] == '\n'
			err = yield(data, nil, body)
		}
	}
	text := func(s string) { write([]byte(s), false) }
	ranged := func(src *source, s span, body bool) {
		switch {
		case err != nil || s.n == 0:
		case src.data != nil:
			write(src.data[s.off:s.off+s.n], body)
		default:
			var last [1]byte
			if _, rerr := src.ra.ReadAt(last[:], s.off+s.n-1); rerr != nil && rerr != io.EOF {
				err = rerr
				return
			}
			atStart = last[0] == '\n'
			err = yield(nil, &spanContent{src, s}, body)
		}
	}
	content := func(c item.Content) {
		if err == nil {
			atStart = false
			err = yield(nil, c, true)
		}
	}
	empty := func(set item.Content, read span) bool {
		if set == nil {
			return read.n == 0
		}
		n, serr := set.Size()
		if err == nil {
			err = serr
		}
		return n == 0
	}
	// delimiter writes a delimiter line that was read, under the boundary its
	// multipart has now.
	delimiter := func(x *Entity, s span) {
		if x.readBoundary == "" {
			ranged(x.src, s, false)
			return
		}
		if err == nil {
			var line []byte
			if line, err = x.renamedDelimiter(s); err == nil {
				write(line, false)
			}
		}
	}
	stack := []step{{e: e}}
	for len(stack) > 0 && err == nil {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if next.part != nil {
			next.part()
			continue
		}
		x := next.e
		if x.envelope.n > 0 {
			ranged(x.src, x.envelope, false)
		}
		// ended says that the last header line has its line ending.
		ended := true
		for _, f := range x.Header.fields {
			if !ended {
				text(eol)
			}
			line := f.line
			if f.start < 0 && eol == "\n" {
				line = bytes.ReplaceAll(line, []byte("\r\n"), []byte("\n"))
			}
			write(line, false)
			ended = bytes.HasSuffix(line, []byte("\n"))
		}
		switch {
		case x.separator.n > 0:
			if !ended {
				text(eol)
			}
			ranged(x.src, x.separator, false)
		case x.src == nil:
			if !ended {
				text(eol)
			}
			text(eol)
		case (x.Header.changed || x.content != nil || x.raw != nil) && x.hasBody():
			// An edited block that had no empty line after it needs one.
			if !ended {
				text(eol)
			}
			text(eol)
		}
		switch x.kind {
		case KindLeaf:
			switch {
			case x.raw != nil:
				content(x.raw)
			case x.content != nil:
				content(x.transport(eol))
			case x.body.n > 0:
				ranged(x.src, x.body, true)
			}
		case KindMessage:
			if x.embedded != nil {
				stack = append(stack, step{e: x.embedded})
			}
		case KindMultipart:
			if x.newPreamble != nil {
				content(x.newPreamble)
			} else if x.preamble.n > 0 {
				ranged(x.src, x.preamble, true)
			}
			hasPreamble := !empty(x.newPreamble, x.preamble)
			last := final && x == e
			// The stack is filled from the end.
			stack = append(stack, step{part: func() {
				if x.newEpilogue != nil {
					if !empty(x.newEpilogue, span{}) {
						if !atStart {
							text(eol)
						}
						content(x.newEpilogue)
					}
				} else if x.epilogue.n > 0 {
					ranged(x.src, x.epilogue, true)
				}
			}}, step{part: func() {
				switch c := x.closing; {
				case c.generated:
					if len(x.parts) > 0 || hasPreamble {
						text(eol)
					}
					text("--" + x.boundary + "--")
					if last || x.newEpilogue != nil && !empty(x.newEpilogue, span{}) {
						text(eol)
					}
				case c.n > 0:
					// The line ending before the line may have gone with
					// what stood in front of it.
					if !c.lead && !atStart {
						text(eol)
					}
					delimiter(x, c.span)
					atStart = c.tail
				}
			}})
			for i := len(x.parts) - 1; i >= 0; i-- {
				d := x.delims[i]
				stack = append(stack, step{e: x.parts[i]}, step{part: func() {
					if d.generated {
						if i > 0 || hasPreamble {
							text(eol)
						}
						text("--" + x.boundary + eol)
						return
					}
					if !d.lead && !atStart {
						text(eol)
					}
					delimiter(x, d.span)
					atStart = d.tail
				}})
			}
		}
	}
	return err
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
	var total int64
	put := func(data []byte) error {
		n, err := w.Write(data)
		total += int64(n)
		return err
	}
	// Header and delimiter lines are gathered, so that the destination is not
	// written to once for each.
	var held []byte
	var borrowed *[]byte
	flush := func() error {
		if len(held) == 0 {
			return nil
		}
		err := put(held)
		held = held[:0]
		return err
	}
	err := e.walk(e.lineEnding(), true, func(data []byte, rest item.Content, _ bool) error {
		// A text held in memory is gathered with the lines around it; a short
		// one that has to be encoded goes straight to where they are gathered.
		short := false
		switch c := rest.(type) {
		case textContent:
			data, rest = c, nil
		case *encodedContent:
			t, ok := c.src.(textContent)
			short = ok && len(t) < heldSize
		}
		if short {
			if len(held) >= heldSize {
				if err := flush(); err != nil {
					return err
				}
			}
			if borrowed == nil {
				borrowed = outputs.Get().(*[]byte)
				held = (*borrowed)[:0]
			}
			c := rest.(*encodedContent)
			enc := encoderFor((*appender)(&held), c.encoding, c.eol)
			if _, err := enc.Write(c.src.(textContent)); err != nil {
				return err
			}
			return enc.Close()
		}
		if rest == nil && len(data) < heldSize {
			if len(held)+len(data) > heldSize {
				if err := flush(); err != nil {
					return err
				}
			}
			if borrowed == nil {
				borrowed = outputs.Get().(*[]byte)
				held = (*borrowed)[:0]
			}
			held = append(held, data...)
			return nil
		}
		if err := flush(); err != nil {
			return err
		}
		if rest == nil {
			return put(data)
		}
		r, err := rest.Open()
		if err != nil {
			return err
		}
		n, err := io.Copy(w, r)
		total += n
		if s, ok := rest.(*spanContent); ok && err == nil && n < s.n {
			err = io.ErrUnexpectedEOF
		}
		return errors.Join(err, r.Close())
	})
	// What came before a failure is written all the same.
	if ferr := flush(); err == nil {
		err = ferr
	}
	if borrowed != nil {
		outputs.Put(borrowed)
	}
	return total, err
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
