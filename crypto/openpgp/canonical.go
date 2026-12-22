package openpgp

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// split divides m into the header fields that stay outside the protection and
// a copy holding only the MIME entity to protect.
func split(m *eml.Message) (outer []eml.Field, entity *eml.Message, err error) {
	if m == nil || m.Root == nil {
		return nil, nil, errors.New("openpgp: no message")
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		return nil, nil, err
	}
	// An mbox envelope line is not part of the message.
	data := buf.Bytes()
	if len(m.Root.EnvelopeLine()) > 0 {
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
	for f := range h.All() {
		name := lower(f.Name())
		if name != "" && name != "mime-version" && !strings.HasPrefix(name, "content-") && !sender.IsBcc(name) {
			outer = append(outer, f)
		}
	}
	for i := h.Len() - 1; i >= 0; i-- {
		if !strings.HasPrefix(lower(h.At(i).Name()), "content-") {
			h.Remove(i)
		}
	}
	// A message wrapped to have its header fields protected keeps none of the
	// hidden recipients either.
	if in := headerEntity(c); in != c.Root {
		for i := in.Header.Len() - 1; i >= 0; i-- {
			if sender.IsBcc(in.Header.At(i).Name()) {
				in.Header.Remove(i)
			}
		}
	}
	return outer, c, nil
}

// canonical writes the entity in the form that is protected: CRLF line endings
// and, for signing, nothing that a transport may change (RFC 3156 sections 3
// and 5): no byte above 0x7F, no white space at line ends and no line starting
// "From ". An entity that already is so keeps every byte. The parts of an
// inner multipart/signed are left alone, to keep its signature.
func canonical(c *eml.Message, signing bool) ([]byte, error) {
	var buf bytes.Buffer
	if _, err := c.WriteTo(&buf); err != nil {
		return nil, err
	}
	m, err := eml.Parse(bytes.Clone(buf.Bytes()))
	if err != nil {
		return nil, err
	}
	var boundaries []string
	signed := false
	stack := []*eml.Entity{m.Root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ct, params := e.ContentType()
		switch e.Kind() {
		case eml.KindMultipart:
			boundaries = append(boundaries, "--"+e.Boundary())
			if ct == "multipart/signed" {
				signed = true
			} else {
				stack = append(stack, e.Parts()...)
			}
		case eml.KindMessage:
			if in := e.Embedded(); in != nil {
				stack = append(stack, in)
			}
		case eml.KindLeaf:
			if err := reencode(e, ct, lower(params.Get("charset")), signing); err != nil {
				return nil, err
			}
		}
	}
	var out bytes.Buffer
	if _, err := m.WriteTo(&out); err != nil {
		return nil, err
	}
	data := toCRLF(out.Bytes())
	if signing && !signed {
		data = trimLines(data, boundaries)
	}
	// A part is a header block, an empty line and a body. A message with no
	// body may come without the empty line, which would leave the signed bytes
	// ending inside the header block.
	if !bytes.HasPrefix(data, []byte("\r\n")) && !bytes.Contains(data, []byte("\r\n\r\n")) {
		if len(data) > 0 && !bytes.HasSuffix(data, []byte("\r\n")) {
			data = append(data, '\r', '\n')
		}
		if len(data) == 0 || !looksMIME(data) {
			data = append([]byte("\r\n"), data...)
		} else {
			data = append(data, '\r', '\n')
		}
	}
	return data, nil
}

func reencode(e *eml.Entity, ct, charset string, signing bool) error {
	var raw []byte
	if body := e.Body(); body != nil {
		var err error
		if raw, _, err = readLimited(body, 1<<62); err != nil {
			return err
		}
	}
	// Line endings alone are fixed afterwards.
	if e.TransferEncoding() != eml.EncodingBinary && (!signing || safe(toCRLF(raw))) {
		return nil
	}
	content, _, err := readLimited(e.Content(), 1<<62)
	if err != nil {
		return err
	}
	enc := eml.EncodingBase64
	if signing && strings.HasPrefix(ct, "text/") && !slices.Contains(content, 0) &&
		!strings.HasPrefix(charset, "utf-16") && !strings.HasPrefix(charset, "utf-32") {
		// Quoted-printable leaves a "From " at the start of a line as it is.
		if t := toCRLF(content); !bytes.HasPrefix(t, []byte("From ")) && !bytes.Contains(t, []byte("\nFrom ")) {
			enc, content = eml.EncodingQuotedPrintable, t
		}
	}
	return e.SetContent(item.Bytes(content), enc)
}

// safe reports a body that no transport needs to change.
func safe(data []byte) bool {
	return sevenBit(data) && bytes.Equal(data, stripTrailing(data)) &&
		!bytes.HasPrefix(data, []byte("From ")) && !bytes.Contains(data, []byte("\nFrom "))
}

// sevenBit reports ASCII without NUL, CRLF line endings and lines of at most
// 998 bytes.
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

// stripTrailing removes spaces and tabs at the ends of CRLF lines.
func stripTrailing(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for len(data) > 0 {
		line, rest := nextLine(data)
		body := bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		out = append(out, bytes.TrimRight(body, " \t")...)
		out = append(out, line[len(body):]...)
		data = rest
	}
	return out
}

// trimLines strips trailing white space. A header line of white space alone is
// removed, since stripped it would end the header block.
func trimLines(data []byte, boundaries []string) []byte {
	out := make([]byte, 0, len(data))
	header := true
	for len(data) > 0 {
		line, rest := nextLine(data)
		data = rest
		body := bytes.TrimSuffix(line, []byte("\r\n"))
		trimmed := bytes.TrimRight(body, " \t")
		switch {
		case len(body) == 0:
			header = false
		case len(trimmed) == 0 && header:
			continue
		case slices.Contains(boundaries, string(trimmed)):
			header = true
		}
		out = append(out, trimmed...)
		out = append(out, line[len(body):]...)
	}
	return out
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
