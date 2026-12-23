package contentline

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
)

type writeConfig struct {
	width    int
	newline  string
	noCaret  bool
	charset  charset.Encoding
	recoding bool
}

// WriteOption changes how new and changed lines are written. Stored lines are
// always written as they are.
type WriteOption func(*writeConfig)

// WithFoldWidth folds lines longer than n octets. Zero keeps the default of 75
// (RFC 5545 section 3.1); a negative width never folds. A character is never
// split, so a very narrow width gives lines that exceed it.
func WithFoldWidth(n int) WriteOption {
	return func(c *writeConfig) {
		if n != 0 {
			c.width = n
		}
	}
}

// WithNewLine sets the line ending of new lines instead of the document's.
func WithNewLine(s string) WriteOption { return func(c *writeConfig) { c.newline = s } }

// WithoutCaretEncoding writes parameter values without the RFC 6868 carets: a
// double quote becomes an apostrophe and a line break a space.
func WithoutCaretEncoding() WriteOption { return func(c *writeConfig) { c.noCaret = true } }

// WithCharset writes new lines that name no charset in e instead of UTF-8.
func WithCharset(e charset.Encoding) WriteOption {
	return func(c *writeConfig) { c.charset, c.recoding = e, true }
}

type writer struct {
	w     io.Writer
	cfg   writeConfig
	n     int64
	err   error
	ended bool // the output so far ends a line
	// The line being written and its folded form, kept from one line to the
	// next so that writing does not allocate for each.
	text, folded []byte
}

func (w *writer) write(b []byte) {
	if w.err != nil || len(b) == 0 {
		return
	}
	n, err := w.w.Write(b)
	w.n += int64(n)
	w.err = err
	w.ended = b[len(b)-1] == '\n' || b[len(b)-1] == '\r'
}

func (w *writer) line(p *Property) {
	// A stored last line may have no line end; more cannot follow it unbroken.
	if !w.ended {
		w.newline()
	}
	if p.raw != nil {
		w.write(p.raw)
		return
	}
	if p.kind != LineProperty {
		w.newline()
		return
	}
	w.format(p)
}

func (w *writer) newline() {
	w.text = append(w.text[:0], w.cfg.newline...)
	w.write(w.text)
}

var plainCaret = strings.NewReplacer(`"`, `'`, "\r\n", " ", "\r", " ", "\n", " ")

// format writes a line from its parts, folded.
func (w *writer) format(p *Property) {
	cfg := &w.cfg
	b := w.text[:0]
	if p.group != "" {
		b = append(append(b, p.group...), '.')
	}
	b = append(b, p.name...)
	for _, q := range p.params {
		b = append(append(b, ';'), q.Name...)
		for i, v := range q.Values {
			if i == 0 {
				b = append(b, '=')
			} else {
				b = append(b, ',')
			}
			if cfg.noCaret {
				v = plainCaret.Replace(v)
			} else {
				v = EncodeCaret(v)
			}
			if strings.ContainsAny(v, ",;:") {
				b = append(append(append(b, '"'), v...), '"')
			} else {
				b = append(b, v...)
			}
		}
	}
	b = append(append(b, ':'), p.value...)
	w.text = b

	enc, encoded := charset.UTF8, false
	if name := p.Charset(); name != "" {
		if e, ok := charset.Lookup(name); ok {
			enc, encoded = e, true
		}
	} else if cfg.recoding {
		enc, encoded = cfg.charset, true
	}
	recode := encoded && enc != charset.UTF8
	// A line that fits is written as it is.
	if !recode && (cfg.width <= 0 || len(b) <= cfg.width) {
		w.text = append(b, cfg.newline...)
		w.write(w.text)
		return
	}
	qp := encodingName(p.Encoding()) == encQP
	if !recode && !qp && cfg.width >= utf8.UTFMax*2 && utf8.Valid(b) {
		w.folded = foldUTF8(w.folded[:0], b, cfg)
	} else {
		w.folded = fold(w.folded[:0], b, enc, recode, qp, cfg)
	}
	w.write(w.folded)
}

// foldUTF8 does what fold does for a line of valid UTF-8 that is written as it
// is, at a width that holds any character: it goes from fold to fold.
func foldUTF8(out, text []byte, cfg *writeConfig) []byte {
	for room := cfg.width; len(text) > room; room = cfg.width - 1 {
		cut := room
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		out = append(append(append(out, text[:cut]...), cfg.newline...), ' ')
		text = text[cut:]
	}
	return append(append(out, text...), cfg.newline...)
}

// fold appends a UTF-8 line to out, encoded and folded without splitting a
// character.
func fold(out, text []byte, enc charset.Encoding, recode, qp bool, cfg *writeConfig) []byte {
	width := cfg.width
	used := 0
	copied := 0 // text before this is in out
	for i := 0; i < len(text); {
		size := 1
		if text[i] >= utf8.RuneSelf {
			_, size = utf8.DecodeRune(text[i:])
		}
		need := size
		var unit []byte
		if recode {
			unit, _ = enc.Encode(string(text[i : i+size]))
			need = len(unit)
		}
		n := need
		// A fold right after "=" would read as a soft break to a vCard 2.1
		// reader, so quoted-printable is folded earlier.
		if qp && text[i] == '=' && i+2 < len(text) {
			need = 3
		}
		inEscape := qp && (i > 0 && text[i-1] == '=' || i > 1 && text[i-2] == '=')
		if width > 0 && used > 1 && used+need > width && !inEscape {
			if !recode {
				out = append(out, text[copied:i]...)
				copied = i
			}
			out = append(append(out, cfg.newline...), ' ')
			used = 1
		}
		if recode {
			out = append(out, unit...)
		}
		used += n
		i += size
	}
	if !recode {
		out = append(out, text[copied:]...)
	}
	return append(out, cfg.newline...)
}

// sizeHint is roughly what write gives: stored lines by their length, others
// by their parts, parameters and folds left out.
func (d *Document) sizeHint() int {
	n := 0
	line := func(p *Property) {
		if p == nil {
			return
		}
		if p.raw != nil {
			n += len(p.raw)
		} else {
			n += len(p.group) + len(p.name) + len(p.value) + 8
		}
	}
	var buf [8]*Component
	stack := append(buf[:0], d.Root)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		line(c.begin)
		line(c.end)
		for _, it := range c.items {
			switch x := it.(type) {
			case *Property:
				line(x)
			case *Component:
				stack = append(stack, x)
			}
		}
	}
	return n + n/16
}

// WriteTo writes the document. An unchanged document is written byte for byte
// as read.
func (d *Document) WriteTo(dst io.Writer) (int64, error) { return d.write(dst, nil) }

// Encode returns the document as bytes, writing new and changed lines as the
// options say.
func (d *Document) Encode(opts ...WriteOption) []byte {
	var b bytes.Buffer
	_, _ = d.write(&b, opts)
	return b.Bytes()
}

func (d *Document) write(dst io.Writer, opts []WriteOption) (int64, error) {
	w := &writer{w: dst, ended: true, cfg: writeConfig{width: 75, newline: d.newline}}
	for _, o := range opts {
		o(&w.cfg)
	}
	// A buffer grown once to about the right size is not copied as it fills.
	if b, ok := dst.(*bytes.Buffer); ok {
		b.Grow(d.sizeHint())
	}
	if d.bom {
		w.write(bom)
		w.ended = true
	}
	// An explicit stack: nesting depth comes from the input or the caller.
	type frame struct {
		c *Component
		i int
	}
	stack := []frame{{c: d.Root}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.c.items) {
			if f.c.end != nil {
				w.line(f.c.end)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		it := f.c.items[f.i]
		f.i++
		switch x := it.(type) {
		case *Property:
			w.line(x)
		case *Component:
			w.line(x.begin)
			stack = append(stack, frame{c: x})
		}
	}
	return w.n, w.err
}
