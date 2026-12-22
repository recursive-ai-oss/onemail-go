package contentline

import (
	"bytes"
	"iter"

	"recursiveai.org/go/onemail/item"
)

// LineKind says what a logical line is.
type LineKind uint8

// The kinds of line.
const (
	LineProperty LineKind = iota + 1
	LineBlank
	LineMalformed
)

// String returns "property", "blank" or "malformed".
func (k LineKind) String() string {
	switch k {
	case LineProperty:
		return "property"
	case LineBlank:
		return "blank"
	case LineMalformed:
		return "malformed"
	}
	return "unknown"
}

// Param is one parameter of a property.
type Param struct {
	Name string
	// Values are the values with quoting and RFC 6868 carets resolved. It is
	// nil for a bare parameter, as vCard 2.1 writes "TEL;HOME".
	Values []string
}

// Line is one logical line: folds are removed, and BEGIN and END are ordinary
// lines. The byte slices point into the input or into a buffer of the line's
// own and must not be modified.
type Line struct {
	Kind LineKind
	// Offset is where the line starts in the input.
	Offset int64
	// Raw is the line as stored: all its physical lines and their line ends.
	Raw []byte
	// Group, Name and Value are the parts of a property. Value keeps its
	// escapes, transfer encoding and charset.
	Group, Name, Value []byte
	// Folded reports that the line was stored as several physical lines.
	Folded bool
	// Truncated reports that the line was longer than the limit.
	Truncated bool

	params []byte // from the ";" after the name up to the ":"
	text   []byte // the line unfolded, which the parts above point into
}

// Params returns the parameters in the order written. Their names and values
// are the stored bytes, not converted from any charset.
func (l Line) Params() []Param {
	var out []Param
	scanParams(l.params, 0, nil, func(name []byte, values [][]byte) {
		p := Param{Name: string(name)}
		for _, v := range values {
			p.Values = append(p.Values, decodeCaretBytes(v, nil, 0))
		}
		out = append(out, p)
	})
	return out
}

// Reader reads logical lines from a document held in memory.
type Reader struct {
	data    []byte
	pos     int
	cfg     config
	defects defectList
	lf, cr  finder
}

// finder remembers where a byte next occurs, so that a file which ends its
// lines with only one of CR and LF is not searched over again for the other.
type finder struct {
	from, at int // at is the first occurrence from from on, or the length
	set      bool
}

func (f *finder) next(d []byte, pos int, c byte) int {
	if !f.set || pos < f.from || pos > f.at {
		f.from, f.at, f.set = pos, len(d), true
		if i := bytes.IndexByte(d[pos:], c); i >= 0 {
			f.at = pos + i
		}
	}
	return f.at
}

// NewReader returns a reader of data, which is retained and must not be
// modified while the reader or its lines are in use.
func NewReader(data []byte, opts ...Option) *Reader {
	r := &Reader{data: data, cfg: newConfig(opts)}
	r.start()
	return r
}

var bom = []byte{0xEF, 0xBB, 0xBF}

func (r *Reader) start() {
	if bytes.HasPrefix(r.data, bom) {
		r.defects.add(DefectByteOrderMark, 0)
		r.pos = len(bom)
	}
}

// Defects returns what has been repaired or guessed in the lines read so far.
func (r *Reader) Defects() []item.Defect { return r.defects.list }

// Lines returns the remaining lines.
func (r *Reader) Lines() iter.Seq[Line] {
	return func(yield func(Line) bool) {
		for {
			l, ok := r.Next()
			if !ok || !yield(l) {
				return
			}
		}
	}
}

// physical returns the end of the physical line at pos without its line end,
// and the position after the line end. A run of carriage returns before a line
// feed is one line end.
func (r *Reader) physical(pos int) (end, next int) {
	d := r.data
	end = min(r.lf.next(d, pos, '\n'), r.cr.next(d, pos, '\r'))
	if end == len(d) {
		return len(d), len(d)
	}
	if d[end] == '\n' {
		r.defects.addOnce(DefectBareLineFeed, end)
		return end, end + 1
	}
	j := end + 1
	// Runs longer than this are read as separate line ends, which keeps a file
	// of nothing but carriage returns linear.
	for j < len(d) && j-end < 16 && d[j] == '\r' {
		j++
	}
	if j < len(d) && d[j] == '\n' {
		if j-end > 1 {
			r.defects.addOnce(DefectAmbiguousDoubleCarriageReturn, end)
		}
		return end, j + 1
	}
	r.defects.addOnce(DefectBareCarriageReturn, end)
	return end, end + 1
}

func isWSP(c byte) bool { return c == ' ' || c == '\t' }

// logical collects the text of one line.
type logical struct {
	first []byte // the only segment, while there is one
	buf   []byte
	n     int
	max   int
	cut   bool
}

func (g *logical) add(b []byte) {
	if len(b) > g.max-g.n {
		b = b[:g.max-g.n]
		g.cut = true
	}
	g.n += len(b)
	switch {
	case g.buf != nil:
		g.buf = append(g.buf, b...)
	case g.first == nil:
		g.first = b
	case len(b) > 0:
		g.buf = append(append(make([]byte, 0, 2*(len(g.first)+len(b))), g.first...), b...)
	}
}

func (g *logical) bytes() []byte {
	if g.buf != nil {
		return g.buf
	}
	return g.first
}

// trimLast removes a trailing "=" for a soft break.
func (g *logical) trimLast() {
	g.n--
	if g.buf != nil {
		g.buf = g.buf[:len(g.buf)-1]
	} else {
		g.first = g.first[:len(g.first)-1]
	}
}

// Next returns the next line, and false at the end of the input.
func (r *Reader) Next() (Line, bool) {
	if r.pos >= len(r.data) {
		return Line{}, false
	}
	start := r.pos
	end, next := r.physical(start)
	l := Line{Offset: int64(start)}
	if end == start {
		r.pos = next
		l.Kind, l.Raw = LineBlank, r.data[start:next]
		return l, true
	}
	orphan := isWSP(r.data[start])
	g := logical{max: r.cfg.limits.MaxLineBytes}
	g.add(r.data[start:end])
	qp, looked := false, 0
	for next < len(r.data) {
		// vCard 2.1 ends a quoted-printable line with "=" to continue it, on a
		// line whose leading space, if any, is part of the value.
		if !orphan && !r.cfg.noQP && !g.cut && g.n > 0 && g.bytes()[g.n-1] == '=' {
			// The parameters are early in the line; looking no further keeps
			// this linear.
			if !qp && g.n != looked && g.n < 4096 {
				looked = g.n
				head := scanLine(g.bytes())
				qp = head.colon >= 0 && g.n > head.colon+1 && encodingOf(head.params) == encQP
			}
			if qp {
				r.defects.add(DefectQuotedPrintableSoftBreak, start)
				g.trimLast()
				e, n := r.physical(next)
				g.add(r.data[next:e])
				next = n
				l.Folded = true
				continue
			}
		}
		if !isWSP(r.data[next]) {
			break
		}
		e, n := r.physical(next)
		g.add(r.data[next+1 : e])
		next = n
		l.Folded = true
	}
	var scan lineScan
	if !orphan {
		scan = scanLine(g.bytes())
		enc := encodingOf(scan.params)
		// vCard 2.1 writers also continue base64 data without indenting it.
		if enc == encBase64 && !r.cfg.noB64 && scan.colon >= 0 {
			joined := false
			for next < len(r.data) {
				e, n := r.peek(next)
				if e == next || !isBase64Line(r.data[next:e]) {
					break
				}
				r.physical(next)
				g.add(r.data[next:e])
				next = n
				joined = true
				for next < len(r.data) && isWSP(r.data[next]) {
					e, n := r.physical(next)
					g.add(r.data[next+1 : e])
					next = n
				}
			}
			if joined {
				r.defects.add(DefectBase64ContinuationWithoutFold, start)
				l.Folded = true
				if next < len(r.data) {
					if e, n := r.peek(next); e == next {
						r.physical(next)
						next = n
					}
				}
			}
		}
	}
	r.pos = next
	l.Raw = r.data[start:next]
	if g.cut {
		l.Truncated = true
		r.defects.add(DefectLineTooLong, start)
	}
	text := g.bytes()
	if orphan {
		r.defects.add(DefectOrphanContinuation, start)
		l.Kind = LineMalformed
		return l, true
	}
	if g.buf != nil || g.cut {
		scan = scanLine(text)
	}
	r.finish(&l, text, scan, start)
	return l, true
}

// peek is physical without recording defects.
func (r *Reader) peek(pos int) (end, next int) {
	q := Reader{data: r.data, lf: r.lf, cr: r.cr}
	q.defects.full = true
	return q.physical(pos)
}

func (r *Reader) finish(l *Line, text []byte, scan lineScan, start int) {
	if scan.colon < 0 {
		l.Kind = LineMalformed
		r.defects.add(DefectMissingColon, start)
		return
	}
	head := text[:scan.nameEnd]
	trimmed := bytes.Trim(head, " \t")
	if len(trimmed) != len(head) {
		r.defects.add(DefectWhitespaceAroundDelimiter, start)
	}
	if dot := bytes.LastIndexByte(trimmed, '.'); dot >= 0 {
		l.Group, l.Name = trimmed[:dot], trimmed[dot+1:]
	} else {
		l.Name = trimmed
	}
	if len(l.Name) == 0 {
		l.Group, l.Name = nil, nil
		l.Kind = LineMalformed
		r.defects.add(DefectEmptyName, start)
		return
	}
	if !validName(l.Name) || (l.Group != nil && !validName(l.Group)) {
		r.defects.add(DefectInvalidNameCharacter, start)
	}
	l.Kind = LineProperty
	l.text = text
	l.params = text[scan.nameEnd:scan.colon]
	l.Value = text[scan.colon+1:]
	scanParams(l.params, start, &r.defects, nil)
}

func validName[T []byte | string](b T) bool {
	for i := 0; i < len(b); i++ {
		c := b[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return len(b) > 0
}

// lineScan locates the parts of a line.
type lineScan struct {
	nameEnd int
	colon   int // -1 when there is none
	params  []byte
}

func scanLine(text []byte) lineScan {
	i := 0
	for i < len(text) && text[i] != ';' && text[i] != ':' {
		i++
	}
	s := lineScan{nameEnd: i, colon: -1}
	n := scanParams(text[i:], 0, nil, nil)
	if i+n < len(text) && text[i+n] == ':' {
		s.colon = i + n
		s.params = text[i : i+n]
	}
	return s
}

// scanParams walks ";name=value,value" groups at the start of b and returns how
// many bytes they take. It reports to d and fn when they are given.
func scanParams(b []byte, offset int, d *defectList, fn func(name []byte, values [][]byte)) int {
	i := 0
	noQuote := false // no closing quote remains, so later ones need no search
	var values [][]byte
	for i < len(b) && b[i] == ';' {
		i++
		j := i
		for i < len(b) && b[i] != '=' && b[i] != ';' && b[i] != ':' {
			i++
		}
		name := bytes.Trim(b[j:i], " \t")
		spaced := len(name) != i-j
		values = values[:0]
		if i < len(b) && b[i] == '=' {
			for {
				i++
				k := i
				for i < len(b) && isWSP(b[i]) {
					i++
				}
				if i < len(b) && b[i] == '"' {
					q := -1
					if !noQuote {
						q = bytes.IndexByte(b[i+1:], '"')
					}
					if q >= 0 {
						spaced = spaced || i != k
						v := b[i+1 : i+1+q]
						i += q + 2
						t := i
						for i < len(b) && b[i] != ',' && b[i] != ';' && b[i] != ':' {
							i++
						}
						if i > t {
							v = append(append([]byte{}, v...), b[t:i]...)
						}
						if fn != nil {
							values = append(values, v)
						}
						if d != nil && bytes.IndexByte(v, '^') >= 0 {
							decodeCaretBytes(v, d, offset)
						}
						if i < len(b) && b[i] == ',' {
							continue
						}
						break
					}
					noQuote = true
					d.add(DefectUnterminatedQuote, offset)
				}
				i = k
				for i < len(b) && b[i] != ',' && b[i] != ';' && b[i] != ':' {
					i++
				}
				v := b[k:i]
				if len(v) > 0 && (isWSP(v[0]) || isWSP(v[len(v)-1])) {
					spaced = true
					v = bytes.Trim(v, " \t")
				}
				if fn != nil {
					values = append(values, v)
				}
				if d != nil && bytes.IndexByte(v, '^') >= 0 {
					decodeCaretBytes(v, d, offset)
				}
				if i < len(b) && b[i] == ',' {
					continue
				}
				break
			}
		}
		if spaced {
			d.add(DefectWhitespaceAroundDelimiter, offset)
		}
		if len(name) == 0 {
			d.add(DefectEmptyParameterName, offset)
		}
		if fn != nil {
			var vs [][]byte
			if len(values) > 0 {
				vs = values
			}
			fn(name, vs)
		}
	}
	return i
}

type transferEncoding uint8

const (
	encNone transferEncoding = iota
	encQP
	encBase64
)

func encodingName(name string) transferEncoding {
	switch {
	case equalFold(name, "QUOTED-PRINTABLE"):
		return encQP
	case equalFold(name, "BASE64"), equalFold(name, "B"):
		return encBase64
	}
	return encNone
}

// encodingOf finds the transfer encoding among raw parameters.
func encodingOf(params []byte) transferEncoding {
	if len(params) == 0 {
		return encNone
	}
	var enc transferEncoding
	scanParams(params, 0, nil, func(name []byte, values [][]byte) {
		if enc != encNone {
			return
		}
		switch {
		case values == nil:
			// A bare "B" is more likely a type than an encoding.
			if !equalFold(string(name), "B") {
				enc = encodingName(string(name))
			}
		case equalFold(string(name), "ENCODING"):
			enc = encodingName(string(values[0]))
		}
	})
	return enc
}

func isBase64Line(b []byte) bool {
	b = bytes.TrimRight(b, " \t")
	for _, c := range b {
		if base64Value(c) < 0 && c != '=' {
			return false
		}
	}
	return len(b) > 0
}

// equalFold compares ASCII letters without case, as the specifications do.
func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if upper(a[i]) != upper(b[i]) {
			return false
		}
	}
	return true
}

func upper(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - 32
	}
	return c
}
