package eml

import (
	"bytes"
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// found collects the defects of one value, each code once.
type found []item.Defect

func (f *found) add(code item.Code, offset int) {
	for _, d := range *f {
		if d.Code == code {
			return
		}
	}
	*f = append(*f, item.Defect{Family: Family, Code: code, Offset: int64(offset)})
}

// merge adds the defects of a value that starts at base.
func (f *found) merge(list []item.Defect, base int) {
	for _, d := range list {
		f.add(d.Code, base+int(d.Offset))
	}
}

func (f *found) charset(issues []charset.Issue, base int) {
	for _, i := range issues {
		// Decoding a set the label does not name loses nothing.
		if i.Kind != charset.AmbiguousISO2022Repertoire {
			f.add(DefectInvalidCharsetBytes, base)
		}
	}
}

// eightBit decodes bytes of a header that are not in an encoded word: UTF-8
// (RFC 6532), else windows-1252.
func eightBit(b []byte, offset int, f *found) string {
	if utf8.Valid(b) {
		return string(b)
	}
	f.add(DefectAmbiguousEightBitHeader, offset)
	return charset.DecodeUnknown(b)
}

type encodedWord struct {
	charset string
	data    []byte
	length  int
}

// unfold removes each line ending that is followed by a space or tab
// (RFC 5322 section 2.2.3).
func unfold(b []byte) []byte {
	if bytes.IndexByte(b, '\r') < 0 && bytes.IndexByte(b, '\n') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if c := b[i]; c == '\r' || c == '\n' {
			j := i + 1
			if c == '\r' && j < len(b) && b[j] == '\n' {
				j++
			}
			if j < len(b) && (b[j] == ' ' || b[j] == '\t') {
				i = j - 1
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}

// parseWord reads the encoded word at the start of b, which begins with "=?".
// A length of 0 means there is none, and the characters are literal text.
func parseWord(b []byte, at int, f *found) (w encodedWord) {
	q := bytes.IndexByte(b[2:], '?')
	if q <= 0 || bytes.ContainsAny(b[2:2+q], " \t\r\n") {
		return w
	}
	rest := b[q+3:]
	if len(rest) < 2 || rest[1] != '?' {
		return w
	}
	encoding := rest[0] | 0x20
	end := bytes.Index(rest[2:], []byte("?="))
	if encoding != 'b' && encoding != 'q' || end < 0 {
		f.add(DefectMalformedEncodedWord, at)
		return w
	}
	// A fold inside a word leaves the white space after it; any other line
	// ending means there is no word.
	text := unfold(rest[2 : 2+end])
	if bytes.ContainsAny(text, "\r\n") {
		f.add(DefectMalformedEncodedWord, at)
		return w
	}
	if bytes.ContainsAny(text, " \t") {
		f.add(DefectMalformedEncodedWord, at)
	}
	if encoding == 'b' {
		data, ok := wordBase64(text)
		if !ok {
			f.add(DefectInvalidEncodedWordBase64, at)
			// Nothing can be read from it: it stays as written.
			if len(data) == 0 {
				return w
			}
		}
		w.data = data
	} else {
		w.data = wordQ(text, at, f)
	}
	w.length = q + 3 + 2 + end + 2
	if w.length > 75 {
		f.add(DefectEncodedWordTooLong, at)
	}
	// RFC 2231 section 5 adds a language after "*".
	name, _, _ := strings.Cut(string(b[2:2+q]), "*")
	w.charset = strings.ToLower(name)
	return w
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

// wordBase64 decodes the B encoding, skipping what is not of the alphabet and
// whatever follows the padding.
func wordBase64(text []byte) (data []byte, ok bool) {
	clean := make([]byte, 0, len(text))
	pad := 0
	ok = true
	for _, c := range text {
		switch {
		case c == '=':
			pad++
		case base64Value(c) < 0 || pad > 0:
			ok = false
		default:
			clean = append(clean, c)
		}
	}
	if len(clean)%4 == 1 {
		ok = false
		clean = clean[:len(clean)-1]
	}
	if (len(clean)+pad)%4 != 0 {
		ok = false
	}
	data, _ = base64.RawStdEncoding.AppendDecode(nil, clean)
	return data, ok
}

func wordQ(text []byte, at int, f *found) []byte {
	data := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '_':
			c = ' '
		case c == '=':
			if v, ok := hexByte(text[i+1:]); ok {
				c = v
				i += 2
			} else {
				f.add(DefectInvalidEncodedWordQuotedPrintable, at)
			}
		}
		data = append(data, c)
	}
	return data
}

func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return -1
}

func hexByte(b []byte) (byte, bool) {
	if len(b) < 2 || hexDigit(b[0]) < 0 || hexDigit(b[1]) < 0 {
		return 0, false
	}
	return byte(hexDigit(b[0])<<4 | hexDigit(b[1])), true
}

// decodeLabel decodes text in the charset a message names.
func decodeLabel(label string, data []byte, at int, f *found) string {
	e, ok := charset.Lookup(label)
	if !ok {
		f.add(DefectAmbiguousUnknownCharset, at)
		return charset.DecodeUnknown(data)
	}
	text, issues := e.Decode(data)
	f.charset(issues, at)
	return text
}

func decodeWords(b []byte, f *found) string {
	if bytes.IndexByte(b, '\r') < 0 && bytes.IndexByte(b, '\n') < 0 && !bytes.Contains(b, []byte("=?")) {
		return eightBit(b, 0, f)
	}
	var out strings.Builder
	var literal []byte
	// Adjacent words of one charset are decoded together, so that a character
	// split between them survives.
	var run encodedWord
	runAt := -1
	flush := func() {
		if runAt >= 0 {
			out.WriteString(decodeLabel(run.charset, run.data, runAt, f))
			runAt = -1
		}
	}
	literalAt := 0
	put := func() {
		if len(literal) > 0 {
			flush()
			out.WriteString(eightBit(literal, literalAt, f))
			literal = literal[:0]
		}
	}
	for i := 0; i < len(b); {
		if b[i] == '=' && i+1 < len(b) && b[i+1] == '?' {
			if w := parseWord(b[i:], i, f); w.length > 0 {
				if runAt < 0 || len(bytes.TrimLeft(literal, " \t")) > 0 {
					put()
				}
				literal = literal[:0]
				if runAt >= 0 && run.charset != w.charset {
					flush()
				}
				if (w.charset == "utf-8" || w.charset == "utf8") && !utf8.Valid(w.data) {
					f.add(DefectAmbiguousSplitMultibyte, i)
				}
				if runAt < 0 {
					run, runAt = w, i
				} else {
					run.data = append(run.data, w.data...)
				}
				i += w.length
				continue
			}
			literal = append(literal, '=', '?')
			i += 2
			continue
		}
		if b[i] != '\r' && b[i] != '\n' {
			if len(literal) == 0 {
				literalAt = i
			}
			literal = append(literal, b[i])
		}
		i++
	}
	put()
	flush()
	return out.String()
}

// DecodeWords decodes header text: it removes folds and decodes encoded words
// (RFC 2047), dropping the white space between adjacent ones. Bytes outside
// encoded words are read as UTF-8, or as windows-1252 when they are not valid
// UTF-8. A word of which nothing can be decoded stays as written.
func DecodeWords(b []byte) (string, []item.Defect) {
	var f found
	text := decodeWords(b, &f)
	return text, f
}

func needsEncoding(token string) bool {
	for i := 0; i < len(token); i++ {
		if c := token[i]; c < 0x20 && c != '\t' || c >= 0x7F {
			return true
		}
	}
	return strings.Contains(token, "=?")
}

func qSafe(c byte) bool {
	return base64Value(c) >= 0 || c == '!' || c == '*' || c == '-'
}

// appendWords writes s as encoded words of at most 75 characters each,
// separated by spaces, never cutting a character.
func appendWords(out []byte, s string) []byte {
	const room = 75 - len("=?utf-8?q??=")
	q := 0
	for i := 0; i < len(s); i++ {
		if qSafe(s[i]) && s[i] != '+' && s[i] != '/' || s[i] == ' ' {
			q++
		} else {
			q += 3
		}
	}
	useQ := q <= (len(s)+2)/3*4
	for first := true; len(s) > 0; first = false {
		n, size := 0, 0
		for n < len(s) {
			_, w := utf8.DecodeRuneInString(s[n:])
			cost := 0
			for _, c := range []byte(s[n : n+w]) {
				switch {
				case !useQ:
					cost++
				case qSafe(c) || c == ' ':
					cost++
				default:
					cost += 3
				}
			}
			if useQ && size+cost > room || !useQ && (size+cost+2)/3*4 > room {
				break
			}
			n, size = n+w, size+cost
		}
		if !first {
			out = append(out, ' ')
		}
		if useQ {
			out = append(out, "=?utf-8?q?"...)
			for _, c := range []byte(s[:n]) {
				switch {
				case c == ' ':
					out = append(out, '_')
				case qSafe(c) && c != '+' && c != '/':
					out = append(out, c)
				default:
					out = append(out, '=', "0123456789ABCDEF"[c>>4], "0123456789ABCDEF"[c&15])
				}
			}
		} else {
			out = append(out, "=?utf-8?b?"...)
			out = base64.StdEncoding.AppendEncode(out, []byte(s[:n]))
		}
		out = append(out, "?="...)
		s = s[n:]
	}
	return out
}

// EncodeWords returns s with encoded words of UTF-8 wherever it holds
// characters outside printable ASCII, or text that would be read as an encoded
// word. Other text is unchanged.
func EncodeWords(s string) string {
	if !needsEncoding(s) {
		return s
	}
	tokens := strings.Split(s, " ")
	var out []byte
	for i := 0; i < len(tokens); {
		if i > 0 {
			out = append(out, ' ')
		}
		if !needsEncoding(tokens[i]) {
			out = append(out, tokens[i]...)
			i++
			continue
		}
		// A decoder drops the space between two words, so a stretch of
		// tokens that need encoding goes into one run, spaces and all.
		j := i + 1
		for j < len(tokens) && (needsEncoding(tokens[j]) || tokens[j] == "") {
			j++
		}
		for j > i+1 && tokens[j-1] == "" {
			j--
		}
		out = appendWords(out, strings.Join(tokens[i:j], " "))
		i = j
	}
	return string(out)
}
