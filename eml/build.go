package eml

// Writing header fields: validation, encoded words, folding and the parameter
// forms of RFC 2231.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
)

const (
	foldWidth = 78
	// maxLine is the longest line RFC 5322 section 2.1.1 allows.
	maxLine = 998
	// wordLine is the longest header line holding an encoded word (RFC 2047
	// section 2).
	wordLine = 76
)

// structuredFields have a syntax of their own, so their values are written as
// given. Any other field holds free text.
var structuredFields = []string{"date", "resent-date", "message-id", "resent-message-id", "content-id",
	"in-reply-to", "references", "content-type", "content-disposition", "content-transfer-encoding",
	"content-location", "content-language", "content-md5", "mime-version", "received", "return-path",
	"dkim-signature", "arc-seal", "arc-message-signature", "arc-authentication-results",
	"authentication-results", "received-spf", "thread-index", "list-help", "list-unsubscribe",
	"list-subscribe", "list-post", "list-owner", "list-archive", "list-id"}

func validName(name string) bool {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c <= ' ' || c >= 0x7F || c == ':' {
			return false
		}
	}
	return name != "" && len(name) < maxLine-1
}

// safeValue reports that s cannot start a field of its own.
func safeValue(s string) bool { return !strings.ContainsAny(s, "\r\n\x00") }

// NewField builds a field from text, encoding and folding it as [Header.Set]
// does, with CRLF line endings.
func NewField(name, value string) (Field, error) {
	return newField(name, value, "\r\n", foldWidth)
}

func newField(name, value, eol string, width int) (Field, error) {
	value, err := wireValue(name, value)
	if err != nil {
		return Field{}, err
	}
	return buildField(name, value, eol, width)
}

// wireValue is the text of a field as it is written, before folding.
func wireValue(name, value string) (string, error) {
	if !validName(name) || !safeValue(value) {
		return "", ErrInvalidHeader
	}
	value = strings.Trim(value, " \t")
	switch {
	case isName([]byte(name), addressFields...):
	case isName([]byte(name), structuredFields...):
	default:
		value = encodeText(value, name)
	}
	return value, nil
}

// buildField folds a value that is already in wire form.
func buildField(name, value, eol string, width int) (Field, error) {
	return fieldBuf(nil).field(name, value, eol, width)
}

// fieldBuf is room that the lines of several fields are written into, one after
// another, so that a whole header is allocated once. Each line keeps to its own
// part of it.
type fieldBuf []byte

func (b fieldBuf) field(name, value, eol string, width int) (Field, error) {
	_, f, err := b.add(name, value, eol, width)
	return f, err
}

// add is field, returning the room that is left as well.
func (b fieldBuf) add(name, value, eol string, width int) (fieldBuf, Field, error) {
	start := len(b)
	if need := len(name) + len(value) + len(value)/32 + 8; cap(b)-start < need {
		b, start = make(fieldBuf, 0, need), 0
	}
	out, ok := appendFold(b, name, value, eol, width)
	if !ok {
		return b, Field{}, fmt.Errorf("%w: a word too long for one line", ErrInvalidHeader)
	}
	line := out[start:len(out):len(out)]
	return out, Field{line: line, colon: len(name), start: -1, end: -1}, nil
}

// fold writes "name: value" broken before white space so that lines stay within
// width. ok is false when a line is still longer than RFC 5322 allows.
func fold(name, value, eol string, width int) (line []byte, ok bool) {
	return appendFold(make([]byte, 0, len(name)+len(value)+len(value)/32+8), name, value, eol, width)
}

// appendFold is fold, appending the line to out.
func appendFold(out []byte, name, value, eol string, width int) (line []byte, ok bool) {
	// Most fields fit one line, encoded words or not, and need no look at their
	// words.
	if size := len(name) + 2 + len(value); value != "" && size <= min(width, wordLine) {
		out = append(append(out, name...), ':', ' ')
		return append(append(out, value...), eol...), true
	}
	out = append(out, name...)
	out = append(out, ':')
	ok = true
	n, words, first := len(name)+1, false, true
	// One space follows the colon. It is counted with the first word rather than
	// joined to the value, which would copy the value.
	lead := 0
	if value != "" {
		lead = 1
	}
	for i := 0; i < len(value); {
		// One run of blanks and the word after it: a line may break before it.
		j := i
		for j < len(value) && (value[j] == ' ' || value[j] == '\t') {
			j++
		}
		for j < len(value) && value[j] != ' ' && value[j] != '\t' {
			j++
		}
		part := value[i:j]
		i = j
		encoded := strings.Contains(part, "=?")
		limit := width
		if words || encoded {
			limit = min(width, wordLine)
		}
		// After the colon a break is only worth it if the word then fits.
		size := lead + len(part)
		// A first word that would pass the line limit beside the name goes on
		// a line of its own however long it is.
		if n+size > limit && (!first || size <= limit || n+size > maxLine) {
			out = append(out, eol...)
			n, words = 0, false
		}
		if lead > 0 {
			out, lead = append(out, ' '), 0
		}
		out = append(out, part...)
		n += size
		words = words || encoded
		first = false
		if n > maxLine {
			ok = false
		}
	}
	return append(out, eol...), ok
}

// encodeText writes free text with encoded words where it needs them: for
// characters outside printable ASCII, text that looks like an encoded word, and
// words too long for any line.
func encodeText(s, name string) string {
	return encodeWords(s, charset.UTF8, wordLine-len(name)-2, maxLine-len(name)-2)
}

// encodeWords encodes the stretches of s that need it. first is the room for a
// word at the start, and longest the longest plain word left as it is.
func encodeWords(s string, c charset.Encoding, first, longest int) string {
	need := func(token string) bool { return needsEncoding(token) || len(token) > longest }
	if first < 30 || first > 75 {
		first = 75
	}
	if !need(s) && len(s) <= longest {
		return s
	}
	// next is where the token that starts at i ends. Tokens are what single
	// spaces separate, so some are empty.
	next := func(i int) int {
		if n := strings.IndexByte(s[i:], ' '); n >= 0 {
			return i + n
		}
		return len(s)
	}
	// Most values fit here, so only the result is allocated.
	var buf [384]byte
	out := buf[:0]
	for start := 0; start <= len(s); {
		if start > 0 {
			out = append(out, ' ')
		}
		end := next(start)
		if !need(s[start:end]) {
			out = append(out, s[start:end]...)
			start = end + 1
			continue
		}
		// A decoder drops the space between two words, so a stretch of
		// tokens that need encoding goes into one run, spaces and all. The
		// run ends at the last of them, not at the spaces that follow.
		for k := end; k < len(s); {
			e := next(k + 1)
			if t := s[k+1 : e]; t != "" {
				if !need(t) {
					break
				}
				end = e
			}
			k = e
		}
		room := 75
		if start == 0 {
			room = first
		}
		out = appendWords(out, s[start:end], c, room)
		start = end + 1
	}
	return string(out)
}

// appendWords writes s as encoded words of at most 75 characters each, the
// first at most first, separated by spaces, never cutting a character.
func appendWords(out []byte, s string, c charset.Encoding, first int) []byte {
	encode := func(t string) []byte {
		if c == charset.UTF8 {
			return []byte(t)
		}
		b, _ := c.Encode(t)
		return b
	}
	name := c.Name()
	overhead := len("=??q??=") + len(name)
	qLength := func(b []byte) (q int) {
		for _, x := range b {
			if x == ' ' || qSafe(x) && x != '+' && x != '/' {
				q++
			} else {
				q += 3
			}
		}
		return q
	}
	// UTF-8 is the string's own bytes, which for a short one stay on the stack.
	var scratch [128]byte
	var all []byte
	if c == charset.UTF8 {
		all = append(scratch[:0], s...)
	} else {
		all = encode(s)
	}
	useQ := qLength(all) <= (len(all)+2)/3*4
	for room := first - overhead; len(s) > 0; room = 75 - overhead {
		n := 0
		var data []byte
		for q := 0; n < len(s); {
			_, w := utf8.DecodeRuneInString(s[n:])
			// UTF-8 is counted a character at a time. Another charset may keep
			// state, so the whole word is encoded again.
			var next []byte
			nextQ, length := q, n+w
			if c == charset.UTF8 {
				for i := n; i < n+w; i++ {
					one := [1]byte{s[i]}
					nextQ += qLength(one[:])
				}
			} else {
				next = encode(s[:n+w])
				nextQ, length = qLength(next), len(next)
			}
			size := (length + 2) / 3 * 4
			if useQ {
				size = nextQ
			}
			// A word holds at least one character.
			if size > room && n > 0 {
				break
			}
			n, q, data = n+w, nextQ, next
		}
		if c == charset.UTF8 {
			data = all[len(all)-len(s):][:n]
		}
		if len(out) > 0 && out[len(out)-1] != ' ' {
			out = append(out, ' ')
		}
		out = append(out, '=', '?')
		out = append(out, name...)
		if useQ {
			out = append(out, "?q?"...)
			for _, x := range data {
				switch {
				case x == ' ':
					out = append(out, '_')
				case qSafe(x) && x != '+' && x != '/':
					out = append(out, x)
				default:
					out = append(out, '=', hexDigits[x>>4], hexDigits[x&15])
				}
			}
		} else {
			out = append(out, "?b?"...)
			out = base64.StdEncoding.AppendEncode(out, data)
		}
		out = append(out, "?="...)
		s = s[n:]
	}
	return out
}

const hexDigits = "0123456789ABCDEF"

// EncodeWordsIn is [EncodeWords] in another charset. The issues say what the
// charset could not write.
func EncodeWordsIn(s string, c charset.Encoding) (string, []charset.Issue) {
	var issues []charset.Issue
	if needsEncoding(s) && c != charset.UTF8 {
		_, issues = c.Encode(s)
	}
	return encodeWords(s, c, 75, len(s)), issues
}

// lineEnding is the ending new fields of h take.
func (h *Header) lineEnding() string {
	if h.eol == "" {
		return "\r\n"
	}
	return h.eol
}

// adapt gives a built field the line ending of h.
func (h *Header) adapt(f Field) Field {
	if f.start >= 0 || h.lineEnding() == "\r\n" {
		return f
	}
	f.line = []byte(strings.ReplaceAll(string(f.line), "\r\n", h.eol))
	return f
}

// edit returns the fields ready to be changed: a copy, so that other copies of
// the Header stay as they are.
func (h *Header) edit() []Field {
	h.changed = true
	// Room for one more, so that adding a field copies the list once.
	return append(make([]Field, 0, len(h.fields)+1), h.fields...)
}

// push appends f. The list grows by doubling, so that a block built field by
// field costs in proportion to its size.
func (h *Header) push(f Field) {
	h.changed = true
	n := len(h.fields)
	if h.self != h || n == 0 || len(h.grown) == 0 || &h.grown[0] != &h.fields[0] || n >= len(h.grown) {
		h.grown = make([]Field, 2*n+4)
		h.self = h
		copy(h.grown, h.fields)
	}
	h.grown[n] = f
	h.fields = h.grown[: n+1 : n+1]
}

// Set gives the field a new value: the first field of that name is replaced
// where it stands and any others are removed; with none, one is appended.
//
// The value is text, not wire form. Free-text fields (Subject, Comments,
// Keywords, Content-Description and names this package does not know) get
// encoded words where they are needed. Fields with a syntax of their own
// (addresses, identifiers, dates, Content-*) are written as given, non-ASCII
// as UTF-8 (RFC 6532); SetAddresses, SetDate and [FormatParameters] build
// those safely. Long values are folded at white space.
//
// It returns [ErrInvalidHeader] and changes nothing when the name or value
// cannot be written.
func (h *Header) Set(name, value string) error {
	f, err := newField(name, value, h.lineEnding(), foldWidth)
	if err != nil {
		return err
	}
	h.put(f)
	return nil
}

// put replaces the fields of f's name with f, or appends it.
func (h *Header) put(f Field) {
	name := string(f.name())
	fields := h.edit()
	at := -1
	out := fields[:0]
	for _, g := range fields {
		if !isName(g.name(), name) {
			out = append(out, g)
		} else if at < 0 {
			at = len(out)
			// The line keeps the ending it had.
			if ending := lineBreak(g.line, len(g.line)); ending > 0 {
				body := f.line[:len(f.line)-lineBreak(f.line, len(f.line))]
				f.line = append(body[:len(body):len(body)], g.line[len(g.line)-ending:]...)
			}
			out = append(out, f)
		}
	}
	if at < 0 {
		out = append(out, f)
	}
	h.fields = out
}

// Add appends a field, written as Set writes it, keeping any of the same name.
func (h *Header) Add(name, value string) error {
	f, err := newField(name, value, h.lineEnding(), foldWidth)
	if err != nil {
		return err
	}
	h.push(f)
	return nil
}

// Insert puts f before the i-th field, or at the end when i is Len. A field
// built by [NewField] takes the line ending of the block.
func (h *Header) Insert(i int, f Field) error {
	if f.line == nil {
		return ErrInvalidHeader
	}
	if i < 0 || i > len(h.fields) {
		return errIndex
	}
	if i == len(h.fields) {
		h.push(h.adapt(f))
		return nil
	}
	h.fields = slices.Insert(h.edit(), i, h.adapt(f))
	return nil
}

// InsertAll is [Header.Insert] of several fields in their order, at the cost
// of one insertion. It leaves the block as it was when it returns an error.
func (h *Header) InsertAll(i int, fields ...Field) error {
	if slices.ContainsFunc(fields, func(f Field) bool { return f.line == nil }) {
		return ErrInvalidHeader
	}
	if i < 0 || i > len(h.fields) {
		return errIndex
	}
	if len(fields) == 0 {
		return nil
	}
	added := make([]Field, len(fields))
	for j, f := range fields {
		added[j] = h.adapt(f)
	}
	h.fields = slices.Insert(h.edit(), i, added...)
	return nil
}

// Replace puts f in place of the i-th field.
func (h *Header) Replace(i int, f Field) error {
	if f.line == nil {
		return ErrInvalidHeader
	}
	if i < 0 || i >= len(h.fields) {
		return errIndex
	}
	fields := h.edit()
	fields[i] = h.adapt(f)
	h.fields = fields
	return nil
}

// Remove removes the i-th field. It panics if i is out of range.
func (h *Header) Remove(i int) {
	h.fields = slices.Delete(h.edit(), i, i+1)
}

// Del removes every field with the name, ignoring ASCII case.
func (h *Header) Del(name string) {
	if _, ok := h.Lookup(name); !ok {
		return
	}
	h.fields = slices.DeleteFunc(h.edit(), func(f Field) bool { return isName(f.name(), name) })
}

// DeleteFunc removes every field for which del returns true, keeping the
// others in their order, as [slices.DeleteFunc] does. del is called once for
// each field. Removing many fields this way costs one pass over the block,
// where each call to Remove copies it. With nothing to remove, the block is
// left as it is.
func (h *Header) DeleteFunc(del func(Field) bool) {
	i := slices.IndexFunc(h.fields, del)
	if i < 0 {
		return
	}
	fields := h.edit()
	out := fields[:i]
	for _, f := range fields[i+1:] {
		if !del(f) {
			out = append(out, f)
		}
	}
	h.fields = out
}

// SetAddresses sets an address field such as To. Display names are quoted or
// encoded as needed. With no addresses the field is removed.
func (h *Header) SetAddresses(name string, list ...Address) error {
	if len(list) == 0 {
		h.Del(name)
		return nil
	}
	f, err := addressField(name, list, false, h.lineEnding())
	if err != nil {
		return err
	}
	h.put(f)
	return nil
}

// SetDate sets a date field, written as [FormatDate] writes it.
func (h *Header) SetDate(name string, t time.Time) error { return h.Set(name, FormatDate(t)) }

var errIndex = errors.New("eml: index out of range")

func addressField(name string, list []Address, raw bool, eol string) (Field, error) {
	_, f, err := fieldBuf(nil).addresses(name, list, raw, eol)
	return f, err
}

// addresses adds an address field to b.
func (b fieldBuf) addresses(name string, list []Address, raw bool, eol string) (fieldBuf, Field, error) {
	if !validName(name) {
		return b, Field{}, ErrInvalidHeader
	}
	// Room for a few mailboxes without growing.
	var buf [256]byte
	out := buf[:0]
	first := wordLine - len(name) - 2
	mailbox := func(n, addr string) error {
		if !validAddr(addr) || !safeValue(n) {
			return fmt.Errorf("%w: address %q", ErrInvalidHeader, addr)
		}
		if n == "" {
			out = append(out, addr...)
			return nil
		}
		room := 75
		if len(out) == 0 {
			room = first
		}
		out = appendPhrase(out, n, raw, room)
		out = append(out, " <"...)
		out = append(out, addr...)
		out = append(out, '>')
		return nil
	}
	for i, a := range list {
		if i > 0 {
			out = append(out, ", "...)
		}
		if !a.Group {
			if err := mailbox(a.Name, a.Addr); err != nil {
				return b, Field{}, err
			}
			continue
		}
		if !safeValue(a.Name) {
			return b, Field{}, ErrInvalidHeader
		}
		out = appendPhrase(out, a.Name, raw, first)
		out = append(out, ':')
		for j, m := range a.Members {
			if j > 0 {
				out = append(out, ',')
			}
			out = append(out, ' ')
			if err := mailbox(m.Name, m.Addr); err != nil {
				return b, Field{}, err
			}
		}
		out = append(out, ';')
	}
	// A short list is one line, written without being made a string first.
	if size := len(name) + 2 + len(out); len(out) > 0 && size <= wordLine {
		if need := size + len(eol); cap(b)-len(b) < need {
			b = make(fieldBuf, 0, need)
		}
		start := len(b)
		b = append(append(append(append(b, name...), ':', ' '), out...), eol...)
		return b, Field{line: b[start:len(b):len(b)], colon: len(name), start: -1, end: -1}, nil
	}
	return b.add(name, string(out), eol, foldWidth)
}

// validAddr accepts an address that stays one address when written: no line
// breaks, and no separator outside quotes and domain literals.
func validAddr(addr string) bool {
	if addr == "" || !safeValue(addr) {
		return false
	}
	quoted, literal := false, false
	for i := 0; i < len(addr); i++ {
		switch c := addr[i]; {
		case c == '\\' && quoted:
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '[':
			literal = true
		case c == ']':
			literal = false
		case !literal && strings.IndexByte(" \t<>(),;:", c) >= 0:
			return false
		}
	}
	return !quoted
}

// appendPhrase writes a display name as atoms, a quoted string or, as a whole,
// encoded words (RFC 2047 section 5).
func appendPhrase(out []byte, name string, utf8Header bool, room int) []byte {
	plain, encode := true, strings.Contains(name, "=?")
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c >= 0x80:
			encode = encode || !utf8Header
		case c < ' ' && c != '\t' || c == 0x7F:
			encode = true
		case c == ' ':
			plain = plain && i > 0 && i < len(name)-1 && name[i-1] != ' '
		case strings.IndexByte("()<>[]:;@\\,.\"\t", c) >= 0:
			plain = false
		}
	}
	switch {
	case encode || len(name) > maxLine/2:
		if room < 30 {
			room = 75
		}
		return appendWords(out, name, charset.UTF8, room)
	case plain:
		return append(out, name...)
	}
	// Quoting can double the length. A quoted string that may not fit a line
	// after its leading space is written as encoded words.
	if quoted := appendQuoted(out, name); len(quoted)-len(out) < maxLine-1 || strings.IndexByte(name, ' ') >= 0 {
		return quoted
	}
	return appendWords(out, name, charset.UTF8, 75)
}

func appendQuoted(out []byte, s string) []byte {
	out = append(out, '"')
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return append(out, '"')
}

// segmentLength is the default for [WithSegmentLength].
const segmentLength = 50

// FormatOption configures [FormatParameters] and [EncodeParameter].
type FormatOption func(*formatConfig)

type formatConfig struct{ segment int }

// WithSegmentLength sets how many characters of a parameter value are written
// before it is continued in another segment (RFC 2231 section 3), quoting not
// counted. The default is 50.
func WithSegmentLength(n int) FormatOption {
	return func(c *formatConfig) { c.segment = n }
}

// FormatParameters writes a value and its parameters, each split and encoded
// as [EncodeParameter] does, ready to be a field value. It returns
// [ErrInvalidHeader] if value or a parameter name is not a valid token, or a
// parameter value holds a line break.
func FormatParameters(value string, params Params, opts ...FormatOption) (string, error) {
	if t, sub, ok := strings.Cut(value, "/"); !isToken(t) || ok && !isToken(sub) {
		return "", ErrInvalidHeader
	}
	out := []byte(value)
	for _, p := range params {
		if strings.ContainsAny(p.Value, "\r\n") {
			return "", fmt.Errorf("%w: line break in parameter %q", ErrInvalidHeader, p.Name)
		}
		segments, err := EncodeParameter(p, opts...)
		if err != nil {
			return "", err
		}
		for _, s := range segments {
			out = append(out, "; "...)
			out = append(out, s.Name...)
			out = append(out, '=')
			if s.Quoted {
				out = appendQuoted(out, s.Value)
			} else {
				out = append(out, s.Value...)
			}
		}
	}
	return string(out), nil
}

// Segment is one name=value pair as a parameter is written.
type Segment struct {
	// Name carries the RFC 2231 marks, such as "filename*0*".
	Name string
	// Value is what follows "=", without the quotes of a quoted string.
	Value string
	// Quoted says that the value is written as a quoted string.
	Quoted bool
}

// EncodeParameter returns the pairs that write one parameter. A value that is
// not printable ASCII, that looks like an encoded word, or that states a
// charset or language, takes the extended form of RFC 2231, so that it reads
// back as it was given; a long one is continued in several pairs.
func EncodeParameter(p Param, opts ...FormatOption) ([]Segment, error) {
	cfg := formatConfig{segment: segmentLength}
	for _, o := range opts {
		o(&cfg)
	}
	if !isToken(p.Name) || strings.ContainsAny(p.Name, "*'%") ||
		p.Charset != "" && !isToken(p.Charset) || p.Language != "" && !isToken(p.Language) {
		return nil, ErrInvalidHeader
	}
	limit := max(cfg.segment, 1)
	plain := p.Charset == "" && p.Language == "" && !p.Extended && !strings.Contains(p.Value, "=?")
	for i := 0; plain && i < len(p.Value); i++ {
		plain = p.Value[i] >= ' ' && p.Value[i] < 0x7F
	}
	// The reader takes a bounded number of segments.
	limit = max(limit, len(p.Value)/80)
	var out []Segment
	add := func(n int, value string, extended, quoted bool) {
		name := p.Name
		if n >= 0 {
			name += "*" + strconv.Itoa(n)
		}
		if extended {
			name += "*"
		}
		out = append(out, Segment{name, value, quoted})
	}
	if plain {
		quoted := !isToken(p.Value)
		if len(p.Value) <= limit {
			add(-1, p.Value, false, quoted)
			return out, nil
		}
		for n, v := 0, p.Value; len(v) > 0; n++ {
			c := min(limit, len(v))
			add(n, v[:c], false, quoted)
			v = v[c:]
		}
		return out, nil
	}

	label, data := p.Charset, []byte(p.Value)
	if label == "" {
		label = "utf-8"
	}
	c, ok := charset.Lookup(label)
	if !ok {
		return nil, fmt.Errorf("%w: unknown charset %q", ErrInvalidHeader, label)
	}
	if c != charset.UTF8 {
		data, _ = c.Encode(p.Value)
	}
	// Each piece is one character, escaped, so that no segment cuts one.
	var pieces []string
	for i := 0; i < len(data); {
		w := 1
		if c == charset.UTF8 {
			_, w = utf8.DecodeRune(data[i:])
		}
		var piece []byte
		for _, x := range data[i : i+w] {
			if isAttributeChar(x) {
				piece = append(piece, x)
			} else {
				piece = append(piece, '%', hexDigits[x>>4], hexDigits[x&15])
			}
		}
		pieces = append(pieces, string(piece))
		i += w
	}
	prefix := label + "'" + p.Language + "'"
	if whole := prefix + strings.Join(pieces, ""); len(whole) <= limit {
		add(-1, whole, true, false)
		return out, nil
	}
	current := []byte(prefix)
	n := 0
	for _, piece := range pieces {
		if len(current) > 0 && len(current)+len(piece) > limit {
			add(n, string(current), true, false)
			current, n = current[:0], n+1
		}
		current = append(current, piece...)
	}
	add(n, string(current), true, false)
	return out, nil
}

// isAttributeChar is the attribute-char of RFC 2231 section 7.
func isAttributeChar(c byte) bool {
	return c > ' ' && c < 0x7F && strings.IndexByte("*'%()<>@,;:\\\"/[]?=", c) < 0
}
