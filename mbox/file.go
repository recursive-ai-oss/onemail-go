package mbox

import (
	"io"
	"iter"
	"os"

	"recursiveai.org/go/onemail/internal/defectlog"
	"recursiveai.org/go/onemail/item"
)

// File is one mbox file. It is safe for concurrent use if its io.ReaderAt is,
// as *os.File and *bytes.Reader are.
type File struct {
	r      io.ReaderAt
	size   int64
	c      config
	log    defectlog.Log
	closer io.Closer
}

// Open opens the named file. Close it when done; messages listed from it can be
// read only until then.
func Open(name string, opts ...Option) (*File, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	file := NewFile(f, info.Size(), opts...)
	file.closer = f
	return file, nil
}

// NewFile reads an mbox of size bytes from r. It reads nothing until asked.
// Any bytes are a valid mbox: what precedes the first envelope line is the
// preamble, which for a file that is no mbox at all is the whole of it. Use
// [Detect] or [DetectVariant] to tell.
func NewFile(r io.ReaderAt, size int64, opts ...Option) *File {
	c := newConfig(opts)
	return &File{r: r, size: max(size, 0), c: c,
		log: defectlog.Log{Max: c.limits.MaxDefects, Family: Family}}
}

// Close closes the file if [Open] opened it.
func (f *File) Close() error {
	if f.closer == nil {
		return nil
	}
	return f.closer.Close()
}

// Size returns the length of the file.
func (f *File) Size() int64 { return f.size }

// Defects returns what listing has found wrong so far, each defect once, in the
// order found.
func (f *File) Defects() []item.Defect { return f.log.List() }

func (f *File) window() *window {
	return &window{r: f.r, size: f.size, chunk: f.c.buffer}
}

// PreambleLength returns the number of bytes before the first envelope line: 0
// for a normal file, the size of the file when it has none.
func (f *File) PreambleLength() (int64, error) {
	p := parser{f: f, w: f.window(), limit: f.size}
	next, err := p.nextEnvelope(0, nil)
	return next.at, err
}

// Messages lists the records in file order. An error is an I/O failure and ends
// the sequence. Listing starts at the beginning of the file every time.
func (f *File) Messages() iter.Seq2[*Message, error] {
	return func(yield func(*Message, error) bool) {
		p := parser{f: f, w: f.window(), limit: f.size}
		if err := p.list(yield); err != nil {
			yield(nil, err)
		}
	}
}

// parser walks the records of a file. limit is where it stops looking for
// envelope lines: the end of the file, except in detection.
type parser struct {
	f     *File
	w     *window
	limit int64
}

// envelopeAt is an envelope line found, or the limit of the search.
type envelopeAt struct {
	at, end  int64
	overlong bool
}

// envelope reports whether the "From " line at off begins a message.
func (p *parser) envelope(off int64) (e envelopeAt, ok bool, err error) {
	c := &p.f.c
	maxLine := c.limits.MaxEnvelopeLineBytes
	end, long, err := p.w.lineEnd(off, maxLine, c.anyFrom)
	e = envelopeAt{at: off, end: end, overlong: long}
	switch {
	case err != nil:
		return e, false, err
	case c.anyFrom:
		return e, true, nil
	case long:
		return e, false, nil
	}
	line, err := p.w.bytes(off, int(end-off))
	if err != nil {
		return e, false, err
	}
	return e, isEnvelope(line), nil
}

// nextEnvelope finds the first envelope line at or after pos. text is called
// with each "From " line passed over.
func (p *parser) nextEnvelope(pos int64, text func(int64)) (envelopeAt, error) {
	for {
		at, err := p.w.findFrom(pos, p.limit)
		if err != nil || at >= p.limit {
			return envelopeAt{at: p.limit, end: p.limit}, err
		}
		e, ok, err := p.envelope(at)
		if err != nil || ok {
			return e, err
		}
		if text != nil {
			text(at)
		}
		pos = at + int64(len(from))
	}
}

func (p *parser) list(yield func(*Message, error) bool) error {
	e, err := p.nextEnvelope(0, nil)
	if err != nil {
		return err
	}
	if e.at > 0 {
		p.f.log.Add(item.Defect{Family: Family, Code: DefectPreamble, Offset: 0})
	}
	for position := 0; e.at < p.limit; position++ {
		m, next, err := p.record(e)
		if err != nil {
			return err
		}
		m.Position = position
		if !yield(m, nil) {
			return nil
		}
		e = next
	}
	return nil
}

// record reads the record starting at the envelope line e and finds the next.
func (p *parser) record(e envelopeAt) (*Message, envelopeAt, error) {
	var none envelopeAt
	c := &p.f.c
	m := &Message{
		Offset: e.at, EnvelopeLength: e.end - e.at, MessageOffset: e.end,
		ContentLength: -1, HeaderContentLength: -1,
		file: p.f,
	}
	report := func(code item.Code, off int64) {
		d := item.Defect{Family: Family, Code: code, Offset: off}
		m.Defects = append(m.Defects, d)
		p.f.log.Add(d)
	}
	if e.overlong {
		report(DefectOverlongEnvelopeLine, e.at)
	}
	line, err := p.w.bytes(e.at, int(min(e.end-e.at, int64(c.limits.MaxEnvelopeLineBytes)+2)))
	if err != nil {
		return nil, none, err
	}
	m.Envelope, _ = ParseEnvelope(line)

	head, err := p.header(m, report)
	if err != nil {
		return nil, none, err
	}
	if head.length >= 0 && c.variant != VariantMboxo && c.variant != VariantMboxrd {
		end, next, ok, err := p.byLength(head.end, head.length)
		if err != nil {
			return nil, none, err
		}
		if ok {
			m.ContentLength = head.length
			m.MessageLength = end - e.end
			m.RecordLength = next.at - e.at
			if next.at == end && next.at < p.f.size {
				report(DefectMissingSeparatorLine, next.at)
			}
			m.quoting = unquoting(c.variant, true)
			if c.keepQuoted {
				m.quoting = nil
			}
			return m, next, nil
		}
		report(DefectContentLengthMismatch, e.at)
	}

	next, err := p.nextEnvelope(e.end, func(at int64) { report(DefectAmbiguousFromLine, at) })
	if err != nil {
		return nil, none, err
	}
	m.RecordLength = next.at - e.at
	m.MessageLength = next.at - e.end
	// The separator is one empty line, if the message ends with one.
	n := int(min(m.MessageLength, 3))
	tail, err := p.w.bytes(next.at-int64(n), n)
	if err != nil {
		return nil, none, err
	}
	switch {
	case isEmptyLine(tail) && int64(n) == m.MessageLength, len(tail) >= 2 && string(tail[len(tail)-2:]) == "\n\n":
		if string(tail) == "\r\n" {
			m.MessageLength -= 2
		} else {
			m.MessageLength--
		}
	case string(tail) == "\n\r\n":
		m.MessageLength -= 2
	case next.at < p.f.size && next.at < p.limit:
		report(DefectMissingSeparatorLine, next.at)
	}
	if !c.keepQuoted {
		m.quoting = unquoting(c.variant, false)
	}
	return m, next, nil
}

// byLength checks a Content-Length: the body of that many bytes must be followed
// by the end of the file or an envelope line, or by one empty line and then
// either.
func (p *parser) byLength(body, length int64) (end int64, next envelopeAt, ok bool, err error) {
	size := p.f.size
	if length > size-body {
		return 0, next, false, nil
	}
	end = body + length
	// at reports whether a record can end at off.
	at := func(off int64) (bool, error) {
		if off == size {
			next = envelopeAt{at: size, end: size}
			return true, nil
		}
		b, err := p.w.bytes(off-1, 1+len(from))
		if err != nil || len(b) <= len(from) || b[0] != '\n' || string(b[1:]) != string(from) {
			return false, err
		}
		var found bool
		next, found, err = p.envelope(off)
		return found, err
	}
	if ok, err = at(end); ok || err != nil {
		return end, next, ok, err
	}
	b, err := p.w.bytes(end-1, 3)
	if err != nil || len(b) < 2 || b[0] != '\n' {
		return end, next, false, err
	}
	switch {
	case b[1] == '\n':
		ok, err = at(end + 1)
	case len(b) == 3 && b[1] == '\r' && b[2] == '\n':
		ok, err = at(end + 2)
	}
	return end, next, ok, err
}
