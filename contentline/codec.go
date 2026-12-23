package contentline

import (
	"strings"
)

// EscapeText escapes a text value as RFC 5545 section 3.3.11 and RFC 6350
// section 3.4 do: backslash, semicolon, comma and line breaks. Carriage
// returns that are not part of a line break are written as line breaks too.
func EscapeText(s string) string {
	// Most text needs no escape and is returned as it is.
	first := 0
	for first < len(s) && !escapedBytes[s[first]] {
		first++
	}
	if first == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/8 + 8)
	copied := 0 // s before this is in b
	for i := first; i < len(s); i++ {
		var escaped string
		from := i
		switch s[i] {
		case '\\':
			escaped = `\\`
		case ';':
			escaped = `\;`
		case ',':
			escaped = `\,`
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			escaped = `\n`
		case '\n':
			escaped = `\n`
		default:
			continue
		}
		b.WriteString(s[copied:from])
		b.WriteString(escaped)
		copied = i + 1
	}
	b.WriteString(s[copied:])
	return b.String()
}

// escapedBytes marks the bytes that EscapeText does not copy as they are.
var escapedBytes = [256]bool{'\\': true, ';': true, ',': true, '\r': true, '\n': true}

// EscapeText21 escapes a text value as vCard 2.1 does, which escapes only the
// semicolon and the backslash. Line breaks need quoted-printable there.
func EscapeText21(s string) string { return escape21.Replace(s) }

var (
	escape21    = strings.NewReplacer(`\`, `\\`, `;`, `\;`)
	caretWriter = strings.NewReplacer("^", "^^", "\r\n", "^n", "\n", "^n", "\r", "^n", `"`, "^'")
)

// UnescapeText resolves the escapes "\\", "\;", "\,", "\n" and "\N". Any other
// backslash is kept, with the character after it.
func UnescapeText(s string) string { return unescape(s, `\;,`, true) }

// UnescapeText21 resolves the escapes of vCard 2.1, "\\" and "\;".
func UnescapeText21(s string) string { return unescape(s, `\;`, false) }

func unescape(s, literal string, newline bool) string {
	i := strings.IndexByte(s, '\\')
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:i])
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			switch n := s[i+1]; {
			case strings.IndexByte(literal, n) >= 0:
				b.WriteByte(n)
				i++
				continue
			case newline && (n == 'n' || n == 'N'):
				b.WriteByte('\n')
				i++
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// SplitEscaped splits s at every sep that no backslash escapes. The parts keep
// their escapes.
func SplitEscaped(s string, sep byte) []string {
	out := make([]string, 0, 1+strings.Count(s, string(rune(sep))))
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// EncodeCaret encodes a parameter value as RFC 6868 does: "^" as "^^", a line
// break as "^n" and a double quote as "^'".
func EncodeCaret(s string) string {
	if !strings.ContainsAny(s, "^\"\r\n") {
		return s
	}
	return caretWriter.Replace(s)
}

// DecodeCaret decodes the RFC 6868 sequences of a parameter value. A caret
// before any other character is kept.
func DecodeCaret(s string) string {
	if strings.IndexByte(s, '^') < 0 {
		return s
	}
	return decodeCaretBytes([]byte(s), nil, 0)
}

func decodeCaretBytes(s []byte, d *defectList, offset int) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '^' && i+1 < len(s) {
			var r byte
			switch s[i+1] {
			case '^':
				r = '^'
			case 'n':
				r = '\n'
			case '\'':
				r = '"'
			}
			if r != 0 {
				d.addOnce(DefectAmbiguousCaretEncoding, offset)
				b.WriteByte(r)
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

const hexDigits = "0123456789ABCDEF"

// EncodeQuotedPrintable encodes b as a quoted-printable value on one line, as
// vCard 2.1 writes it. Line breaks are encoded.
func EncodeQuotedPrintable(b []byte) string {
	var out strings.Builder
	for i, c := range b {
		if c >= 33 && c <= 126 && c != '=' || (c == ' ' || c == '\t') && i+1 < len(b) {
			out.WriteByte(c)
		} else {
			out.WriteByte('=')
			out.WriteByte(hexDigits[c>>4])
			out.WriteByte(hexDigits[c&15])
		}
	}
	return out.String()
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// DecodeQuotedPrintable decodes a quoted-printable value, soft line breaks
// included. An "=" that starts no valid sequence is kept.
func DecodeQuotedPrintable(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' {
			if i+2 < len(s) {
				if h, l := unhex(s[i+1]), unhex(s[i+2]); h >= 0 && l >= 0 {
					out = append(out, byte(h<<4|l))
					i += 2
					continue
				}
			}
			if i+1 == len(s) {
				break
			}
			if s[i+1] == '\n' {
				i++
				continue
			}
			if s[i+1] == '\r' {
				i++
				if i+1 < len(s) && s[i+1] == '\n' {
					i++
				}
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func base64Value(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+':
		return 62
	case c == '/':
		return 63
	}
	return -1
}

// DecodeBase64 decodes base64 data. White space and missing or surplus "="
// padding are accepted; ok is false for any other character outside the
// alphabet.
func DecodeBase64(s string) (data []byte, ok bool) {
	out := make([]byte, 0, len(s)/4*3+3)
	var acc uint32
	bits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ', '\t', '\r', '\n', '=':
			continue
		}
		v := base64Value(c)
		if v < 0 {
			return nil, false
		}
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	return out, true
}
