package eml

// The tree keeps each entity as ranges of the input, so that writing an
// unchanged message copies the input back.

import (
	"bytes"
	"io"

	"recursiveai.org/go/onemail/item"
)

// source is the input of a parsed message: data, or else ra.
type source struct {
	data []byte
	ra   io.ReaderAt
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

func (e *Entity) content(s span) *spanContent { return &spanContent{e.src, s} }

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

func (c *decodedContent) Open() (io.ReadCloser, error) {
	r, err := c.raw.Open()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{NewDecoder(r, c.encoding), r}, nil
}

func (c *decodedContent) Size() (int64, error) { return contentSize(c, &c.size) }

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

func (c treeContent) Open() (io.ReadCloser, error) {
	var readers []io.Reader
	err := c.e.walk(func(data []byte, rest *spanContent) error {
		if rest != nil {
			readers = append(readers, rest.reader())
		} else {
			readers = append(readers, bytes.NewReader(data))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return io.NopCloser(io.MultiReader(readers...)), nil
}

func (c treeContent) Size() (int64, error) {
	var n int64
	err := c.e.walk(func(data []byte, rest *spanContent) error {
		n += int64(len(data))
		if rest != nil {
			n += rest.n
		}
		return nil
	})
	return n, err
}

// walk yields the pieces of e in the order they are written: bytes in memory, or
// a range that stays in the source. It does not recurse.
func (e *Entity) walk(yield func([]byte, *spanContent) error) error {
	type step struct {
		e    *Entity
		src  *source
		span span
	}
	var err error
	emit := func(src *source, s span) {
		switch {
		case err != nil || s.n == 0:
		case src.data != nil:
			err = yield(src.data[s.off:s.off+s.n], nil)
		default:
			err = yield(nil, &spanContent{src, s})
		}
	}
	stack := []step{{e: e}}
	for len(stack) > 0 && err == nil {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		x := next.e
		if x == nil {
			emit(next.src, next.span)
			continue
		}
		emit(x.src, x.envelope)
		for _, f := range x.Header.fields {
			if err == nil {
				err = yield(f.line, nil)
			}
		}
		emit(x.src, x.separator)
		switch x.kind {
		case KindLeaf:
			emit(x.src, x.body)
		case KindMessage:
			if x.embedded != nil {
				stack = append(stack, step{e: x.embedded})
			}
		case KindMultipart:
			emit(x.src, x.preamble)
			stack = append(stack, step{src: x.src, span: x.epilogue}, step{src: x.src, span: x.closing})
			for i := len(x.parts) - 1; i >= 0; i-- {
				stack = append(stack, step{e: x.parts[i]}, step{src: x.src, span: x.delims[i]})
			}
		}
	}
	return err
}

func writeEntity(w io.Writer, e *Entity) (int64, error) {
	var total int64
	err := e.walk(func(data []byte, rest *spanContent) error {
		if rest != nil {
			n, err := io.Copy(w, rest.reader())
			total += n
			if err == nil && n < rest.n {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		n, err := w.Write(data)
		total += int64(n)
		return err
	})
	return total, err
}

// build reads the whole of s into a tree.
func build(s *scanner, src *source) (*Entity, error) {
	var root *Entity
	var stack []*Entity
	defects := 0
	for {
		ev, err := s.next()
		if err == io.EOF {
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
			line := span{ev.Start, ev.End - ev.Start}
			// Two delimiter lines in a row hold no part between them
			// (RFC 2046 section 5.1.1): keep them as one delimiter.
			if n := len(e.parts); n > 0 && len(e.delims) == n {
				if p, prev := e.parts[n-1], e.delims[n-1]; p.start == p.end && prev.off+prev.n == p.start {
					e.parts, e.delims = e.parts[:n-1], e.delims[:n-1]
					line = span{prev.off, ev.End - prev.off}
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
				d.Code = DefectDefectLimitExceeded
				e.defects = append(e.defects, d)
			}
			defects++
		}
	}
}
