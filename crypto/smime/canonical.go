package smime

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// canonical splits m into the header fields that stay outside the protection
// and the entity to protect, in canonical form (RFC 8551 section 3.1.1).
func canonical(m *eml.Message) (headers, entity []byte, err error) {
	if m == nil || m.Root == nil {
		return nil, nil, errors.New("smime: no message")
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		return nil, nil, err
	}
	// A copy of the message, edited freely. An mbox envelope line is not part
	// of it.
	data := buf.Bytes()
	// "From : x" is a header field in the obsolete syntax (RFC 5322 section
	// 4.5), not an envelope line.
	if bytes.HasPrefix(data, []byte("From ")) && !looksMIME(data) {
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	c, err := eml.Parse(data)
	if err != nil {
		return nil, nil, err
	}
	for e := range c.Root.All() {
		for f := range e.Header.All() {
			// Made CRLF, a bare CR would start a new field or end the header
			// block.
			if bareCR(f.Raw()) {
				return nil, nil, eml.ErrInvalidHeader
			}
		}
	}
	h := &c.Root.Header
	var outer bytes.Buffer
	for f := range h.All() {
		name := lower(f.Name())
		if name == "" || name == "mime-version" || strings.HasPrefix(name, "content-") || sender.IsBcc(name) {
			continue
		}
		outer.Write(fieldLine(f))
	}
	for i := h.Len() - 1; i >= 0; i-- {
		if !strings.HasPrefix(lower(h.At(i).Name()), "content-") {
			h.Remove(i)
		}
	}
	// A message wrapped to have its header fields protected keeps none of the
	// hidden recipients either.
	if in := signedHeaders(c); in != c.Root {
		for i := in.Header.Len() - 1; i >= 0; i-- {
			if sender.IsBcc(in.Header.At(i).Name()) {
				in.Header.Remove(i)
			}
		}
	}
	buf = bytes.Buffer{}
	if _, err := c.WriteTo(&buf); err != nil {
		return nil, nil, err
	}
	entity = buf.Bytes()
	if !sevenBit(entity) {
		if entity, err = reencode(entity); err != nil {
			return nil, nil, err
		}
	}
	return outer.Bytes(), toCRLF(entity), nil
}

// sevenBit reports whether data can be signed as it is: ASCII without NUL, CRLF
// line endings and lines of at most 998 bytes.
func sevenBit(data []byte) bool {
	line := 0
	for i, c := range data {
		switch {
		case c == 0 || c >= 0x80:
			return false
		case c == '\r' && (i+1 == len(data) || data[i+1] != '\n'):
			return false
		case c == '\n':
			if i == 0 || data[i-1] != '\r' {
				return false
			}
			line = 0
			continue
		}
		if line++; line > 999 {
			return false
		}
	}
	return true
}

// reencode gives every part that is not 7-bit a transfer encoding that is. The
// parts of an inner multipart/signed are left alone, to keep its signature.
func reencode(data []byte) ([]byte, error) {
	m, err := eml.Parse(data)
	if err != nil {
		return nil, err
	}
	stack := []*eml.Entity{m.Root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ct, params := e.ContentType()
		switch e.Kind() {
		case eml.KindMultipart:
			if ct != "multipart/signed" {
				stack = append(stack, e.Parts()...)
			}
		case eml.KindMessage:
			if in := e.Embedded(); in != nil {
				stack = append(stack, in)
			}
		case eml.KindLeaf:
			var raw bytes.Buffer
			if body := e.Body(); body != nil {
				b, _, err := readLimited(body, 1<<62)
				if err != nil {
					return nil, err
				}
				raw.Write(b)
			}
			// Line endings alone are fixed afterwards.
			if e.TransferEncoding() != eml.EncodingBinary && sevenBit(toCRLF(raw.Bytes())) {
				continue
			}
			content, _, err := readLimited(e.Content(), 1<<62)
			if err != nil {
				return nil, err
			}
			charset := lower(params.Get("charset"))
			enc := eml.EncodingBase64
			if strings.HasPrefix(ct, "text/") && !slices.Contains(content, 0) &&
				!strings.HasPrefix(charset, "utf-16") && !strings.HasPrefix(charset, "utf-32") {
				enc, content = eml.EncodingQuotedPrintable, toCRLF(content)
			}
			if err := e.SetContent(item.Bytes(content), enc); err != nil {
				return nil, err
			}
		}
	}
	var out bytes.Buffer
	if _, err := m.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// toCRLF makes every CR, LF and CRLF a CRLF.
func toCRLF(data []byte) []byte {
	out := make([]byte, 0, len(data)+len(data)/32)
	for i := 0; i < len(data); i++ {
		switch c := data[i]; c {
		case '\r':
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			out = append(out, '\r', '\n')
		case '\n':
			out = append(out, '\r', '\n')
		default:
			out = append(out, c)
		}
	}
	return out
}

func bareCR(b []byte) bool {
	for i, c := range b {
		if c == '\r' && (i+1 == len(b) || b[i+1] != '\n') {
			return true
		}
	}
	return false
}

// fieldLine writes a header field as it was, with CRLF line endings.
func fieldLine(f eml.Field) []byte {
	var line []byte
	// Name reads bytes above ASCII as Latin-1; this puts them back.
	for _, r := range f.Name() {
		line = append(line, byte(r))
	}
	line = append(append(line, ':'), toCRLF(f.Raw())...)
	return append(line, '\r', '\n')
}
