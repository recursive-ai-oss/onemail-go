package eml

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// Defects of reports (RFC 6522 and the machine-readable parts it carries).
// Field blocks also raise invalid-header-name,
// whitespace-before-header-colon and bare-carriage-return-in-header.
const (
	DefectReportMalformedLine           item.Code = "report-malformed-line"
	DefectReportMissingField            item.Code = "report-missing-field"
	DefectReportInvalidFieldValue       item.Code = "report-invalid-field-value"
	DefectAmbiguousReportDuplicateField item.Code = "ambiguous-report-duplicate-field"
	DefectReportMissingGroup            item.Code = "report-missing-group"
	DefectAmbiguousReportExtraBlocks    item.Code = "ambiguous-report-extra-blocks"
	DefectAmbiguousReportBlankLines     item.Code = "ambiguous-report-blank-lines"
	DefectReportStructureInvalid        item.Code = "report-structure-invalid"
	DefectReportLimitExceeded           item.Code = "report-limit-exceeded"
)

// ReportField is one field of the machine-readable part of a report. Such
// fields have the syntax of header fields (RFC 3464 section 2.1), but their
// values are not encoded words.
type ReportField struct {
	// Name is the field name as written, without the colon.
	Name string
	// Value is the value unfolded and trimmed. Bytes that are not UTF-8 are
	// read as windows-1252.
	Value string
	// Raw is what follows the colon, folds included, without the last line
	// ending; nil for a field that was not read. Writing uses Value only.
	Raw []byte
	// Offset is where the field starts in the body it was read from, -1 for a
	// field that was not read.
	Offset int64
}

// ReportBlock is one group of fields, ended by an empty line. Names are
// compared ignoring ASCII case, and repeated fields keep their order.
type ReportBlock []ReportField

// Lookup returns the value of the first field with the name.
func (b ReportBlock) Lookup(name string) (string, bool) {
	for i := range b {
		if isName([]byte(b[i].Name), name) {
			return b[i].Value, true
		}
	}
	return "", false
}

// Get returns the value of the first field with the name, or "".
func (b ReportBlock) Get(name string) string {
	v, _ := b.Lookup(name)
	return v
}

// Values returns the values of every field with the name.
func (b ReportBlock) Values(name string) []string {
	var v []string
	for i := range b {
		if isName([]byte(b[i].Name), name) {
			v = append(v, b[i].Value)
		}
	}
	return v
}

// Add appends a field. It returns ErrInvalidHeader, and adds nothing, when the
// name is not a field name or the value holds CR, LF or NUL.
func (b *ReportBlock) Add(name, value string) error {
	if !validFieldName(name) || !safeValue(value) || !utf8.ValidString(value) {
		return ErrInvalidHeader
	}
	*b = append(*b, ReportField{Name: name, Value: strings.Trim(value, " \t"), Offset: -1})
	return nil
}

func validFieldName(name string) bool {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c <= ' ' || c >= 0x7F || c == ':' {
			return false
		}
	}
	return name != ""
}

// Append appends the block's fields to dst, folded at 78 columns with CRLF line
// endings, without the empty line that ends a block. Non-ASCII text is written
// as UTF-8. A carriage return left in a value that was read becomes a space,
// and a name that was read with characters no name may hold is written as read.
func (b ReportBlock) Append(dst []byte) []byte {
	for _, f := range b {
		value := f.Value
		if strings.ContainsAny(value, "\r\n\x00") {
			value = strings.NewReplacer("\r", " ", "\n", " ", "\x00", " ").Replace(value)
		}
		line, _ := fold(f.Name, strings.Trim(value, " \t"), "\r\n", foldWidth)
		dst = append(dst, line...)
	}
	return dst
}

func (b ReportBlock) nonASCII() bool {
	for _, f := range b {
		if !isASCII(f.Name) || !isASCII(f.Value) {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ReportFields is what ParseReportFields read.
type ReportFields struct {
	Blocks  []ReportBlock
	Defects []item.Defect
}

// WithSingleBlock makes ParseReportFields read a body that should hold one
// block, as a disposition notification and a feedback report do: an empty line
// in front then ends an empty first block. It has no effect elsewhere.
func WithSingleBlock() Option {
	return func(c *config) { c.singleBlock = true }
}

// ParseReportFields reads the blocks of fields in the body of a machine-readable
// report part, transfer encoding removed. It never fails: what it skips or
// repairs is a defect, with offsets into body.
//
// Runs of empty lines separate blocks once. A line of blanks continues the
// field before it. At most Limits.MaxReportBytes bytes and
// Limits.MaxReportFields fields are read.
func ParseReportFields(body []byte, opts ...Option) ReportFields {
	c := newConfig(opts)
	d := found{}
	var out ReportFields
	if max := c.limits.MaxReportBytes; max > 0 && int64(len(body)) > max {
		body = body[:max]
		d.add(DefectReportLimitExceeded, int(max))
	}
	var block ReportBlock
	// The open field: its first byte, its colon and the end of its last line.
	start, colon, end := -1, 0, 0
	var name string
	fields, blanks := 0, 0
	finish := func() {
		if start < 0 {
			return
		}
		raw := body[colon+1 : end]
		block = append(block, ReportField{Name: name, Value: reportValue(raw, start, &d),
			Raw: raw, Offset: int64(start)})
		start = -1
	}
	for pos := 0; pos < len(body); {
		next := len(body)
		if i := bytes.IndexByte(body[pos:], '\n'); i >= 0 {
			next = pos + i + 1
		}
		stop := next
		if stop > pos && body[stop-1] == '\n' {
			stop--
			if stop > pos && body[stop-1] == '\r' {
				stop--
			}
		}
		line := body[pos:stop]
		at := pos
		pos = next
		if len(line) == 0 {
			finish()
			leading := at == 0
			if blanks++; blanks == 2 || leading && !c.singleBlock {
				d.add(DefectAmbiguousReportBlankLines, at)
			}
			if len(block) > 0 || leading && c.singleBlock {
				out.Blocks = append(out.Blocks, block)
				block = nil
			}
			continue
		}
		blanks = 0
		if line[0] == ' ' || line[0] == '\t' {
			if start < 0 {
				d.add(DefectReportMalformedLine, at)
			} else {
				end = stop
			}
			continue
		}
		finish()
		i := bytes.IndexByte(line, ':')
		var n []byte
		if i >= 0 {
			n = bytes.TrimRight(line[:i], " \t")
		}
		if len(n) == 0 {
			d.add(DefectReportMalformedLine, at)
			continue
		}
		if max := c.limits.MaxReportFields; max > 0 && fields >= max {
			d.add(DefectReportLimitExceeded, at)
			break
		}
		fields++
		if len(n) < i {
			d.add(DefectWhitespaceBeforeHeaderColon, at)
		}
		name = decodeReportBytes(n)
		if !validFieldName(name) {
			d.add(DefectInvalidHeaderName, at)
		}
		start, colon, end = at, at+i, stop
	}
	finish()
	if len(block) > 0 {
		out.Blocks = append(out.Blocks, block)
	}
	out.Defects = d
	return out
}

func decodeReportBytes(b []byte) string {
	return charset.DecodeUnknown(b)
}

// reportValue unfolds and trims a raw value.
func reportValue(raw []byte, at int, d *found) string {
	v := make([]byte, 0, len(raw))
	for i, c := range raw {
		switch {
		case c == '\n':
		case c == '\r' && i+1 < len(raw) && raw[i+1] == '\n':
		default:
			if c == '\r' {
				d.add(DefectBareCarriageReturnInHeader, at)
			}
			v = append(v, c)
		}
	}
	return decodeReportBytes(bytes.Trim(v, " \t"))
}

// TypedValue is a value of the form "type; value", which report fields use for
// addresses, server names and diagnostics (RFC 3464 section 2.1.2).
type TypedValue struct {
	// Type is in lower case, such as "rfc822", "dns" or "smtp".
	Type  string
	Value string
}

// ParseTypedValue splits s at its first semicolon. ok is false when there is
// none, or what stands before it is not one word.
func ParseTypedValue(s string) (v TypedValue, ok bool) {
	kind, value, ok := strings.Cut(s, ";")
	kind = strings.Trim(stripCommentString(kind), " \t")
	if !ok || kind == "" || strings.ContainsAny(kind, " \t\r\n") {
		return TypedValue{}, false
	}
	return TypedValue{Type: authLower(kind), Value: strings.Trim(value, " \t")}, true
}

func stripCommentString(s string) string {
	if !strings.Contains(s, "(") {
		return s
	}
	return string(stripComments([]byte(s)))
}

// String returns "type; value".
func (v TypedValue) String() string { return v.Type + "; " + v.Value }

// AddressValue is the typed value naming a mail address: "rfc822" in xtext
// (RFC 3461 section 4) for an ASCII address, else "utf-8" (RFC 6533 section 3).
func AddressValue(addr string) TypedValue {
	if !isASCII(addr) {
		return TypedValue{Type: "utf-8", Value: addr}
	}
	const hex = "0123456789ABCDEF"
	out := make([]byte, 0, len(addr))
	for i := 0; i < len(addr); i++ {
		if c := addr[i]; c <= ' ' || c >= 0x7F || c == '+' || c == '=' {
			out = append(out, '+', hex[c>>4], hex[c&15])
		} else {
			out = append(out, c)
		}
	}
	return TypedValue{Type: "rfc822", Value: string(out)}
}

// Address returns the value as a mail address: xtext is decoded for the type
// "rfc822" and "\x{HEX}" escapes for "utf-8". Escapes that are not well formed,
// and values of other types, are returned as written. The result is untrusted
// text that may hold any character.
func (v TypedValue) Address() string {
	switch v.Type {
	case "rfc822":
		return decodeXtext(v.Value)
	case "utf-8":
		return decodeUnitext(v.Value)
	}
	return v.Value
}

func decodeXtext(s string) string {
	if !strings.Contains(s, "+") {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '+' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(n))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return decodeReportBytes(out)
}

func decodeUnitext(s string) string {
	var out strings.Builder
	for {
		i := strings.Index(s, `\x{`)
		if i < 0 {
			out.WriteString(s)
			return out.String()
		}
		out.WriteString(s[:i])
		s = s[i:]
		// An escape is at most six hex digits.
		if j := strings.IndexByte(s[:min(len(s), 10)], '}'); j > 3 {
			if n, err := strconv.ParseUint(s[3:j], 16, 32); err == nil && utf8.ValidRune(rune(n)) {
				out.WriteRune(rune(n))
				s = s[j+1:]
				continue
			}
		}
		out.WriteString(s[:3])
		s = s[3:]
	}
}

// StatusCode is an enhanced mail system status code, "class.subject.detail"
// (RFC 3463). The zero value is no code.
type StatusCode struct{ Class, Subject, Detail int }

// ParseStatusCode reads a code, comments and blanks around it ignored. The
// class is one digit and the other numbers have at most three.
func ParseStatusCode(s string) (StatusCode, bool) {
	parts := strings.SplitN(strings.Trim(stripCommentString(s), " \t"), ".", 4)
	if len(parts) != 3 || len(parts[0]) != 1 {
		return StatusCode{}, false
	}
	var n [3]int
	for i, p := range parts {
		if len(p) == 0 || len(p) > 3 {
			return StatusCode{}, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return StatusCode{}, false
			}
			n[i] = n[i]*10 + int(p[j]-'0')
		}
	}
	return StatusCode{n[0], n[1], n[2]}, true
}

// String returns "class.subject.detail", or "" for the zero value.
func (c StatusCode) String() string {
	if c == (StatusCode{}) {
		return ""
	}
	return strconv.Itoa(c.Class) + "." + strconv.Itoa(c.Subject) + "." + strconv.Itoa(c.Detail)
}

// DefinedClass reports a class RFC 3463 defines: 2 success, 4 persistent
// transient failure, 5 permanent failure.
func (c StatusCode) DefinedClass() bool { return c.Class == 2 || c.Class == 4 || c.Class == 5 }

// Disposition is the value of a Disposition field of a disposition notification
// (RFC 8098 section 3.2.6). Its words are in lower case.
type Disposition struct {
	// ActionMode is "manual-action" or "automatic-action".
	ActionMode string
	// SendingMode is "mdn-sent-manually" or "mdn-sent-automatically".
	SendingMode string
	// Type is such as "displayed", "deleted", "dispatched" or "processed".
	Type      string
	Modifiers []string
}

// ParseDisposition reads "action-mode/sending-mode; type/modifier,...",
// comments removed. ok is false when a mode or the type is missing.
func ParseDisposition(s string) (Disposition, bool) {
	modes, rest, ok := strings.Cut(authLower(stripCommentString(s)), ";")
	if !ok {
		return Disposition{}, false
	}
	action, sending, ok := strings.Cut(modes, "/")
	kind, modifiers, _ := strings.Cut(rest, "/")
	d := Disposition{ActionMode: strings.Trim(action, " \t"), SendingMode: strings.Trim(sending, " \t"),
		Type: strings.Trim(kind, " \t")}
	for _, m := range strings.Split(modifiers, ",") {
		if m = strings.Trim(m, " \t"); m != "" {
			d.Modifiers = append(d.Modifiers, m)
		}
	}
	for _, w := range []string{d.ActionMode, d.SendingMode, d.Type} {
		if !ok || w == "" || strings.ContainsAny(w, " \t\r\n/;,") {
			return Disposition{}, false
		}
	}
	return d, true
}

// String returns the field value, or "" for the zero value.
func (d Disposition) String() string {
	if d.ActionMode == "" && d.SendingMode == "" && d.Type == "" {
		return ""
	}
	s := d.ActionMode + "/" + d.SendingMode + "; " + d.Type
	if len(d.Modifiers) > 0 {
		s += "/" + strings.Join(d.Modifiers, ",")
	}
	return s
}
