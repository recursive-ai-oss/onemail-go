package eml

// Building and editing entities.

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
)

// ErrBoundaryInContent is returned when writing a multipart would put a line
// that could be taken for its delimiter inside a part, the preamble or the
// epilogue, and its boundary has to stay: the caller fixed it with
// [Entity.SetBoundary], or it is being written by a [Writer], which cannot go
// back. RFC 2046 section 5.1.1 has a reader compare the boundary with the start
// of a line, so any line of new content starting "--" and the boundary counts,
// whatever follows.
//
// A multipart with a boundary this package or a caller's function chose is
// given another one instead. So is a multipart that was read: its Content-Type
// parameter and delimiter lines change, and no other byte.
var ErrBoundaryInContent = errors.New("eml: content holds the multipart's boundary")

var (
	errNotMultipart = errors.New("eml: not a multipart")
	errNotMessage   = errors.New("eml: not a message entity")
	errCycle        = errors.New("eml: an entity cannot hold itself")
	errNilEntity    = errors.New("eml: nil entity")
)

// NewPart returns a leaf with the given Content-Type value and decoded content.
// The transfer encoding is chosen when the content is written: 7bit for text
// in ASCII with CRLF line endings and lines of at most 998 bytes,
// quoted-printable for other text whose line breaks are all CRLF, base64 for
// everything else, so that no byte of the content changes. A message/* type is
// written as it is, as 7bit, 8bit or binary. The content is read then, not
// before.
func NewPart(contentType string, content item.Content) (*Entity, error) {
	if !safeValue(contentType) {
		return nil, ErrInvalidHeader
	}
	value, _, _ := ParseParameters([]byte(contentType))
	mediaType, ok := parseMediaType(value)
	if !ok || strings.HasPrefix(mediaType, "multipart/") {
		return nil, fmt.Errorf("%w: %q is not the type of a part", ErrInvalidHeader, contentType)
	}
	if content == nil {
		content = item.Bytes(nil)
	}
	e := &Entity{kind: KindLeaf, content: content}
	if err := e.Header.Set("Content-Type", contentType); err != nil {
		return nil, err
	}
	return e, nil
}

// NewMultipart returns a multipart/subtype entity holding parts, with a
// boundary that is chosen at random.
func NewMultipart(subtype string, parts ...*Entity) (*Entity, error) {
	if !isToken(subtype) {
		return nil, ErrInvalidHeader
	}
	if slices.Contains(parts, nil) {
		return nil, errNilEntity
	}
	e := &Entity{kind: KindMultipart, parts: slices.Clone(parts), delims: make([]delimLine, len(parts)),
		closing: delimLine{generated: true}, chooser: randomBoundary}
	for i := range e.delims {
		e.delims[i].generated = true
	}
	for _, p := range parts {
		p.fresh = true
	}
	e.setBoundary("multipart/"+strings.ToLower(subtype), randomBoundary())
	return e, nil
}

// randomBoundary holds "=_", which neither base64 nor quoted-printable output
// can, so encoded parts never need to be searched for it.
func randomBoundary() string {
	var b [16]byte
	rand.Read(b[:]) // It never fails on the platforms Go supports.
	return "=_" + hex.EncodeToString(b[:])
}

// setBoundary writes a Content-Type of mediaType with the boundary, keeping
// its other parameters.
func (e *Entity) setBoundary(mediaType, boundary string) {
	params := Params{{Name: "boundary", Value: boundary}}
	if t, old := e.ContentType(); strings.HasPrefix(t, "multipart/") {
		for _, p := range old {
			if p.Name != "boundary" {
				params = append(params, p)
			}
		}
	}
	value, err := FormatParameters(mediaType, params)
	if err != nil {
		// Only an unreadable parameter name read from input gets here.
		value, _ = FormatParameters(mediaType, params[:1])
	}
	if err := e.Header.Set("Content-Type", value); err != nil {
		return
	}
	e.boundary = boundary
}

// SetBoundary gives a multipart made by [NewMultipart] the boundary to use
// instead of its random one.
func (e *Entity) SetBoundary(boundary string) error {
	if e.kind != KindMultipart || e.src != nil {
		return errors.New("eml: the boundary of a multipart that was read cannot be changed")
	}
	if !validBoundary(boundary) {
		return fmt.Errorf("%w: boundary %q", ErrInvalidHeader, boundary)
	}
	t := e.mediaType()
	e.chooser = nil
	e.setBoundary(t, boundary)
	return nil
}

// validBoundary follows RFC 2046 section 5.1.1.
func validBoundary(b string) bool {
	if len(b) < 1 || len(b) > 70 || b[len(b)-1] == ' ' {
		return false
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		if base64Value(c) < 0 && strings.IndexByte("'()_,-.:=? ", c) < 0 {
			return false
		}
	}
	return true
}

// NewMessagePart returns a message/rfc822 entity holding m.
func NewMessagePart(m *Message) (*Entity, error) {
	if m == nil || m.Root == nil {
		return nil, errNilEntity
	}
	e := &Entity{kind: KindMessage, embedded: m.Root}
	m.Root.fresh = true
	return e, e.Header.Set("Content-Type", "message/rfc822")
}

// holds reports that x is e or lies inside it.
func (e *Entity) holds(x *Entity) bool {
	// Each entity is looked at once: one that is held in several places would
	// otherwise be walked as many times as there are ways to it.
	seen := map[*Entity]bool{}
	for stack := []*Entity{e}; len(stack) > 0; {
		y := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if y == x {
			return true
		}
		if seen[y] {
			continue
		}
		seen[y] = true
		if y.embedded != nil {
			stack = append(stack, y.embedded)
		}
		stack = append(stack, y.parts...)
	}
	return false
}

// SetEmbedded replaces the message of a message entity.
func (e *Entity) SetEmbedded(m *Message) error {
	switch {
	case e.kind != KindMessage:
		return errNotMessage
	case m == nil || m.Root == nil:
		return errNilEntity
	case m.Root.holds(e):
		return errCycle
	}
	e.embedded, m.Root.fresh, e.changed = m.Root, true, true
	return nil
}

// SetContent replaces a leaf's content with decoded bytes and sets its
// Content-Transfer-Encoding to match: enc, or one chosen as for [NewPart] when
// enc is empty. The content is read when the message is written. It returns an
// error if e is not a leaf.
func (e *Entity) SetContent(content item.Content, enc TransferEncoding) error {
	if e.kind != KindLeaf {
		return errNotLeaf
	}
	if content == nil {
		content = item.Bytes(nil)
	}
	switch enc {
	case "", Encoding7Bit, Encoding8Bit, EncodingBinary, EncodingBase64, EncodingQuotedPrintable, EncodingUUEncode:
	default:
		return fmt.Errorf("eml: cannot write the transfer encoding %q", enc)
	}
	e.content, e.raw, e.encoding, e.changed = content, nil, enc, true
	if enc != "" {
		return e.Header.Set("Content-Transfer-Encoding", string(enc))
	}
	return nil
}

// SetBody replaces a leaf's body with bytes that are already in its transfer
// encoding. The header is left as it is.
func (e *Entity) SetBody(content item.Content) error {
	if e.kind != KindLeaf {
		return errNotLeaf
	}
	if content == nil {
		content = item.Bytes(nil)
	}
	e.raw, e.content, e.encoding, e.changed = content, nil, "", true
	return nil
}

// SetPreamble replaces the text before a multipart's first boundary line.
func (e *Entity) SetPreamble(content item.Content) error {
	if e.kind != KindMultipart {
		return errNotMultipart
	}
	if content == nil {
		content = item.Bytes(nil)
	}
	e.newPreamble, e.changed = content, true
	return nil
}

// SetEpilogue replaces the text after a multipart's closing boundary line,
// adding that line if the multipart has none.
func (e *Entity) SetEpilogue(content item.Content) error {
	if e.kind != KindMultipart {
		return errNotMultipart
	}
	if content == nil {
		content = item.Bytes(nil)
	}
	if !e.Closed() {
		e.closing = delimLine{generated: true}
	}
	e.newEpilogue, e.changed = content, true
	return nil
}

// AddPart adds part after the last part of a multipart, as [Entity.InsertPart]
// at the end does, with the same errors.
func (e *Entity) AddPart(part *Entity) error { return e.InsertPart(len(e.parts), part) }

// InsertPart puts part before the i-th part, or at the end when i is the number
// of parts, adding a boundary line and leaving the others as they are. It
// returns an error if e is not a multipart or i is out of range.
func (e *Entity) InsertPart(i int, part *Entity) error {
	switch {
	case e.kind != KindMultipart:
		return errNotMultipart
	case part == nil:
		return errNilEntity
	case i < 0 || i > len(e.parts):
		return errIndex
	case part.holds(e):
		return errCycle
	}
	// The first delimiter line keeps its place, at the head of the body.
	at := i
	if i == 0 && len(e.parts) > 0 {
		at = 1
	}
	// A multipart without any delimiter line gets a closing one too.
	if len(e.parts) == 0 && !e.Closed() {
		e.closing = delimLine{generated: true}
	}
	e.delims = slices.Insert(slices.Clip(e.delims), at, delimLine{generated: true})
	e.parts = slices.Insert(slices.Clip(e.parts), i, part)
	part.fresh, e.changed = true, true
	return nil
}

// RemovePart removes the i-th part and the boundary line before it.
func (e *Entity) RemovePart(i int) error {
	switch {
	case e.kind != KindMultipart:
		return errNotMultipart
	case i < 0 || i >= len(e.parts):
		return errIndex
	}
	at := i
	if i == 0 && len(e.parts) > 1 {
		at = 1
	}
	e.delims = slices.Delete(slices.Clone(e.delims), at, at+1)
	e.parts = slices.Delete(slices.Clone(e.parts), i, i+1)
	e.changed = true
	return nil
}

// Modified reports that the entity, or one inside it, was built or has been
// changed since it was read.
func (e *Entity) Modified() bool {
	for x := range e.All() {
		if x.src == nil || x.changed || x.Header.changed {
			return true
		}
	}
	return false
}

// prepare settles what building left open before anything is written: the
// transfer encodings, and boundaries that no content holds.
func (e *Entity) prepare() error {
	// What was read and not changed is written as it was, whatever it holds.
	if !e.Modified() {
		return nil
	}
	// A single part, the common new message, has nothing to share or to list.
	var entities []*Entity
	if e.embedded == nil && len(e.parts) == 0 {
		var one [1]*Entity
		one[0] = e
		entities = one[:]
	} else {
		if err := e.checkShared(); err != nil {
			return err
		}
		entities = slices.Collect(e.All())
	}
	for _, x := range entities {
		if x.kind == KindLeaf && x.content != nil && x.encoding == "" {
			if err := x.resolve(); err != nil {
				return err
			}
		}
	}
	// Inner multiparts first: an outer one must be searched as it will be.
	for i := len(entities) - 1; i >= 0; i-- {
		if x := entities[i]; x.kind == KindMultipart {
			if err := x.checkBoundary(); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolve chooses the transfer encoding of new content.
func (e *Entity) resolve() error {
	text, inMemory := e.content.(textContent)
	var r io.ReadCloser
	if !inMemory {
		var err error
		if r, err = e.content.Open(); err != nil {
			return err
		}
		defer r.Close()
	}
	mediaType := e.mediaType()
	// Only text and embedded messages are written in a form that depends on
	// what they hold.
	var shape textShape
	if strings.HasPrefix(mediaType, "text/") || strings.HasPrefix(mediaType, "message/") {
		if inMemory {
			shape.Write(text)
		} else {
			// Copied into its own variable, so that only this path puts one on
			// the heap.
			var read textShape
			if _, err := io.Copy(&read, r); err != nil {
				return err
			}
			shape = read
		}
	}
	if shape.cr {
		shape.bare = true
	}
	enc := EncodingBase64
	switch {
	case strings.HasPrefix(mediaType, "message/"):
		switch {
		case shape.nul || shape.long:
			enc = EncodingBinary
		case shape.eight:
			enc = Encoding8Bit
		default:
			enc = Encoding7Bit
		}
	case strings.HasPrefix(mediaType, "text/") && !shape.bare:
		if shape.nul || shape.long || shape.eight || shape.control {
			enc = EncodingQuotedPrintable
		} else {
			enc = Encoding7Bit
		}
	}
	e.encoding = enc
	if _, ok := e.Header.Lookup("Content-Transfer-Encoding"); ok || enc != Encoding7Bit {
		f, err := newField("Content-Transfer-Encoding", string(enc), e.Header.lineEnding(), foldWidth)
		if err != nil {
			return err
		}
		if ok {
			e.Header.put(f)
			return nil
		}
		at := e.Header.Len()
		for i, g := range e.Header.fields {
			if isName(g.name(), "content-type") {
				at = i + 1
				break
			}
		}
		return e.Header.Insert(at, f)
	}
	return nil
}

// textShape notes what in some content bears on its transfer encoding.
type textShape struct {
	nul, long, eight, control, bare, cr bool
	line                                int
}

func (s *textShape) Write(p []byte) (int, error) {
	for i := 0; i < len(p); i++ {
		// Eight printable ASCII characters at a time: they change nothing but
		// the length of the line.
		for !s.cr && i+8 <= len(p) {
			n := printablePrefix(binary.LittleEndian.Uint64(p[i:]))
			if s.line += n; s.line > maxLine {
				s.long = true
			}
			i += n
			if n < 8 {
				break
			}
		}
		if i >= len(p) {
			break
		}
		c := p[i]
		if s.cr && c != '\n' {
			s.bare = true
		}
		if c == '\n' {
			if !s.cr {
				s.bare = true
			}
			s.cr, s.line = false, 0
			continue
		}
		if s.cr = c == '\r'; s.cr {
			continue
		}
		switch {
		case c == 0:
			s.nul = true
		case c >= 0x80:
			s.eight = true
		case c < ' ' && c != '\t' || c == 0x7F:
			s.control = true
		}
		if s.line++; s.line > maxLine {
			s.long = true
		}
	}
	return len(p), nil
}

// allPrintable reports whether each byte of x is from 0x20 to 0x7E.
func allPrintable(x uint64) bool { return unprintable(x) == 0 }

// printablePrefix returns how many of the first bytes of x, the low byte first,
// are from 0x20 to 0x7E.
func printablePrefix(x uint64) int { return bits.TrailingZeros64(unprintable(x)) / 8 }

// unprintable marks, with its high bit, a byte of x outside that range. A
// subtraction borrows only upwards from a byte that is out of range, so the
// lowest mark is exact; those above it need not be.
func unprintable(x uint64) uint64 {
	const ones, high = 0x0101010101010101, 0x8080808080808080
	del := x ^ 0x7F*ones
	return (x | (x-0x20*ones)&^x | (del-ones)&^del) & high
}

// finder looks for a line that reads as a delimiter of a boundary, across
// writes. In content it is a line starting with the mark, "--" and the
// boundary. In the lines of the structure it is a whole delimiter line: the
// mark, "--" or not, blanks and the end of the line, so that the delimiters of
// a multipart inside, with boundary "b10" inside "b1", do not count.
type finder struct {
	mark    []byte
	content bool
	// n is how much of the mark the current line has matched, or -1; tail is
	// where it stands after the whole mark.
	n, tail int
	found   bool
}

const (
	tailStart = iota
	tailDash
	tailBlank
	tailReturn
)

func (f *finder) Write(p []byte) (int, error) {
	for i := 0; i < len(p); i++ {
		if f.n < 0 {
			// Nothing matters until the next line.
			n := bytes.IndexByte(p[i:], '\n')
			if n < 0 {
				break
			}
			i, f.n = i+n, 0
			continue
		}
		c := p[i]
		switch {
		case f.n < len(f.mark):
			if c == f.mark[f.n] {
				f.n, f.tail = f.n+1, tailStart
				f.found = f.found || f.content && f.n == len(f.mark)
			} else {
				f.n = -1
			}
		case c == '\n':
			f.end()
		case c == '-' && f.tail == tailStart:
			f.tail = tailDash
		case c == '-' && f.tail == tailDash:
			f.tail = tailBlank
		case (c == ' ' || c == '\t') && (f.tail == tailStart || f.tail == tailBlank):
			f.tail = tailBlank
		case c == '\r' && (f.tail == tailStart || f.tail == tailBlank):
			f.tail = tailReturn
		default:
			f.n = -1
		}
		if c == '\n' {
			f.n = 0
		}
	}
	return len(p), nil
}

// end closes the current line, as the end of a text does.
func (f *finder) end() {
	if len(f.mark) > 0 && f.n == len(f.mark) && f.tail != tailDash {
		f.found = true
	}
}

// newContent lists what was put into a multipart since it was read or built:
// whole entities, and pieces of text. Only these can bring in a delimiter.
func (e *Entity) newContent() (entities []*Entity, texts []item.Content) {
	for _, t := range []item.Content{e.newPreamble, e.newEpilogue} {
		if t != nil {
			texts = append(texts, t)
		}
	}
	stack := slices.Clone(e.parts)
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.fresh || x.src == nil {
			entities = append(entities, x)
			continue
		}
		for _, t := range []item.Content{x.content, x.raw, x.newPreamble, x.newEpilogue} {
			if t != nil {
				texts = append(texts, t)
			}
		}
		stack = append(stack, x.parts...)
		if x.embedded != nil {
			stack = append(stack, x.embedded)
		}
	}
	return entities, texts
}

// boundaryIn reports whether new content of e holds a delimiter of e.
func (e *Entity) boundaryIn() (bool, error) {
	entities, texts := e.newContent()
	// A reader also takes a delimiter without the trailing blanks that a
	// boundary read from input can have.
	mark := []byte("--" + strings.TrimRight(e.boundary, " \t"))
	encodedSafe := strings.Contains(e.boundary, "=_")
	search := func(c item.Content, f *finder) error {
		if ec, ok := c.(*encodedContent); ok && encodedSafe &&
			(ec.encoding == EncodingBase64 || ec.encoding == EncodingQuotedPrintable) {
			return nil
		}
		r, err := c.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(f, r)
		return err
	}
	for _, t := range texts {
		f := &finder{mark: mark, content: true}
		err := search(t, f)
		if f.end(); err != nil || f.found {
			return f.found, err
		}
	}
	for _, x := range entities {
		f := &finder{mark: mark}
		err := x.walk(x.lineEnding(), false, func(data []byte, c item.Content, body bool) error {
			f.content = body
			if c != nil {
				return search(c, f)
			}
			f.Write(data)
			return nil
		})
		if f.end(); err != nil || f.found {
			return f.found, err
		}
	}
	return false, nil
}

func (e *Entity) checkBoundary() error {
	for try := 0; ; try++ {
		found, err := e.boundaryIn()
		if err != nil || !found {
			return err
		}
		if e.src == nil && e.chooser == nil || try == 8 {
			return fmt.Errorf("%w %q", ErrBoundaryInContent, e.boundary)
		}
		if e.src != nil {
			e.rename(randomBoundary())
			continue
		}
		next := e.chooser()
		if !validBoundary(next) {
			return fmt.Errorf("%w: boundary %q", ErrInvalidHeader, next)
		}
		t := e.mediaType()
		e.setBoundary(t, next)
	}
}

// rename gives a multipart that was read another boundary. Only the value of
// the parameter changes in its Content-Type, unless that value is written in a
// way (split or escaped) that cannot be replaced where it stands; then the
// field is written anew.
func (e *Entity) rename(boundary string) {
	old := e.boundary
	if e.readBoundary == "" {
		e.readBoundary = old
	}
	at := slices.IndexFunc(e.Header.fields, func(f Field) bool { return isName(f.name(), "content-type") })
	if at >= 0 {
		f := e.Header.fields[at]
		_, before, _ := ParseParameters(f.Raw())
		tries := 0
		for from := f.colon + 1; tries < 8; {
			i := bytes.Index(f.line[from:], []byte(old))
			if i < 0 {
				break
			}
			i += from
			from = i + 1
			// A value follows "=", with perhaps a quote and white space.
			j := i - 1
			for j > f.colon && i-j < 80 && strings.IndexByte("\" \t\r\n", f.line[j]) >= 0 {
				j--
			}
			if f.line[j] != '=' {
				continue
			}
			tries++
			value := boundary
			if f.line[i-1] != '"' {
				value = `"` + boundary + `"`
			}
			changed := f
			changed.line = slices.Concat(f.line[:i], []byte(value), f.line[i+len(old):])
			parsed := parseValue(changed.Raw())
			if got, ok := parsed.boundary(); !ok || string(got) != boundary {
				continue
			}
			_, after, _ := ParseParameters(changed.Raw())
			if !slices.EqualFunc(before, after, func(a, b Param) bool {
				return a.Name == b.Name && (a.Name == "boundary" || a == b)
			}) {
				continue
			}
			fields := e.Header.edit()
			fields[at] = changed
			e.Header.fields, e.boundary = fields, boundary
			return
		}
	}
	e.setBoundary(e.mediaType(), boundary)
}

// renamedDelimiter returns the delimiter lines read at s, under the boundary
// the multipart has now. Line endings and the blanks after a boundary stay.
func (e *Entity) renamedDelimiter(s span) ([]byte, error) {
	var lines []byte
	if e.src.data != nil {
		lines = e.src.data[s.off : s.off+s.n]
	} else {
		lines = make([]byte, s.n)
		if n, err := e.src.ra.ReadAt(lines, s.off); n < len(lines) {
			if err == nil || err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	// A reader also takes a delimiter without the boundary's trailing blanks.
	marks := [][]byte{[]byte("--" + e.readBoundary), []byte("--" + strings.TrimRight(e.readBoundary, " \t"))}
	var out []byte
	for line := range bytes.Lines(lines) {
		for _, mark := range marks {
			if rest, ok := bytes.CutPrefix(line, mark); ok {
				out = append(append(out, "--"...), e.boundary...)
				line = rest
				break
			}
		}
		out = append(out, line...)
	}
	return out, nil
}

// lineEnding is the line ending of what is generated around the entity.
func (e *Entity) lineEnding() string {
	if e.src != nil && e.src.eol != "" {
		return e.src.eol
	}
	return "\r\n"
}
