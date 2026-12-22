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
		w.write([]byte(w.cfg.newline))
	}
	if p.raw != nil {
		w.write(p.raw)
		return
	}
	if p.kind != LineProperty {
		w.write([]byte(w.cfg.newline))
		return
	}
	w.write(formatProperty(p, &w.cfg))
}

// formatProperty writes a line from its parts, folded.
func formatProperty(p *Property, cfg *writeConfig) []byte {
	var b strings.Builder
	if p.group != "" {
		b.WriteString(p.group)
		b.WriteByte('.')
	}
	b.WriteString(p.name)
	for _, q := range p.params {
		b.WriteByte(';')
		b.WriteString(q.Name)
		for i, v := range q.Values {
			if i == 0 {
				b.WriteByte('=')
			} else {
				b.WriteByte(',')
			}
			if cfg.noCaret {
				v = strings.NewReplacer(`"`, `'`, "\r\n", " ", "\r", " ", "\n", " ").Replace(v)
			} else {
				v = EncodeCaret(v)
			}
			if strings.ContainsAny(v, ",;:") {
				b.WriteByte('"')
				b.WriteString(v)
				b.WriteByte('"')
			} else {
				b.WriteString(v)
			}
		}
	}
	b.WriteByte(':')
	b.WriteString(p.value)

	text := []byte(b.String())
	enc, encoded := charset.UTF8, false
	if name := p.Charset(); name != "" {
		if e, ok := charset.Lookup(name); ok {
			enc, encoded = e, true
		}
	} else if cfg.recoding {
		enc, encoded = cfg.charset, true
	}
	qp := encodingName(p.Encoding()) == encQP
	return fold(text, enc, encoded && enc != charset.UTF8, qp, cfg)
}

// fold encodes a UTF-8 line and folds it without splitting a character.
func fold(text []byte, enc charset.Encoding, recode, qp bool, cfg *writeConfig) []byte {
	width := cfg.width
	var out bytes.Buffer
	used := 0
	for i := 0; i < len(text); {
		_, size := utf8.DecodeRune(text[i:])
		unit := text[i : i+size]
		if recode {
			unit, _ = enc.Encode(string(unit))
		}
		// A fold right after "=" would read as a soft break to a vCard 2.1
		// reader, so quoted-printable is folded earlier.
		need := len(unit)
		if qp && text[i] == '=' && i+2 < len(text) {
			need = 3
		}
		inEscape := qp && (i > 0 && text[i-1] == '=' || i > 1 && text[i-2] == '=')
		if width > 0 && used > 1 && used+need > width && !inEscape {
			out.WriteString(cfg.newline)
			out.WriteByte(' ')
			used = 1
		}
		out.Write(unit)
		used += len(unit)
		i += size
	}
	out.WriteString(cfg.newline)
	return out.Bytes()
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
