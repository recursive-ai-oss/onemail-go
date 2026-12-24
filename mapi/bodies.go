package mapi

import (
	"io"
	"slices"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/rtf"
)

// textBody returns a body held as a string property.
func (m *Message) textBody(k Key, contentType string) *item.Body {
	p, ok := m.Props.Find(k, TypeUnicode, TypeString8)
	if !ok {
		return nil
	}
	body := &item.Body{ContentType: contentType, Charset: "utf-16le", Content: p.Value(0), Decode: utf16String}
	if p.Type() == TypeString8 {
		e := m.Encoding()
		body.Charset = e.Name()
		body.Decode = func(b []byte) string { return narrowString(b, e) }
	}
	return body
}

// TextBody returns PidTagBody, or else the plain text that the rich text body
// wraps (MS-OXRTFEX), or nil when there is neither. An error means the rich
// text could not be read.
func (m *Message) TextBody() (*item.Body, error) {
	if b := m.textBody(PidTagBody, "text/plain"); b != nil {
		return b, nil
	}
	data, err := m.rtf()
	if data == nil || rtf.Detect(data) != rtf.KindText {
		return nil, err
	}
	inner, err := rtf.Deencapsulate(data)
	if err != nil || inner.Kind != rtf.KindText {
		return nil, err
	}
	return decodedBody("text/plain", inner.Text), nil
}

// HTMLBody returns PidTagHtml, held as bytes in the charset of
// PidTagInternetCodepage, or else PidTagBodyHtml, or else the HTML that the rich
// text body wraps, or, for a body written as rich text, the HTML that
// [rtf.ToHTML] makes of it.
func (m *Message) HTMLBody() (*item.Body, error) {
	p, ok := m.Props.Find(PidTagHtml, TypeBinary)
	if !ok {
		if b := m.textBody(PidTagBodyHtml, "text/html"); b != nil {
			return b, nil
		}
		return m.htmlFromRTF()
	}
	body := &item.Body{ContentType: "text/html", Content: p.Value(0)}
	if n, ok := m.Int32(PidTagInternetCodepage); ok && n == 1200 {
		body.Charset, body.Decode = "utf-16le", utf16String
		return body, nil
	}
	var e charset.Encoding
	if n, ok := m.Int32(PidTagInternetCodepage); ok {
		if found, ok := lookupCodePage(int(n)); ok {
			e = found
		} else {
			e = m.Encoding()
		}
	} else {
		e = m.Encoding()
	}
	body.Charset = e.Name()
	body.Decode = func(b []byte) string {
		s, _ := e.Decode(b)
		return s
	}
	return body, nil
}

// RTFCompressed returns PidTagRtfCompressed as stored (MS-OXRTFCP), or nil.
func (m *Message) RTFCompressed() item.Content {
	p, ok := m.Props.Find(PidTagRtfCompressed, TypeBinary)
	if !ok {
		return nil
	}
	return p.Value(0)
}

// rtf returns the rich text body decompressed, or nil when there is none or it
// does not decompress.
func (m *Message) rtf() ([]byte, error) {
	c := m.RTFCompressed()
	if c == nil {
		return nil, nil
	}
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// More compressed data than the decompressor would expand is not read.
	packed, err := io.ReadAll(io.LimitReader(r, maxCompressedRTF))
	if err != nil {
		return nil, err
	}
	out, err := rtf.Decompress(packed)
	if err != nil || len(out.Data) == 0 {
		return nil, nil
	}
	return out.Data, nil
}

const maxCompressedRTF = 64 << 20

func decodedBody(contentType, text string) *item.Body {
	return &item.Body{ContentType: contentType, Charset: "utf-8", Content: item.Bytes([]byte(text))}
}

// cutContent is a body that a limit cut short; see [item.Incomplete].
type cutContent struct{ item.Content }

func (cutContent) Incomplete() bool { return true }

func (m *Message) htmlFromRTF() (*item.Body, error) {
	data, err := m.rtf()
	if data == nil {
		return nil, err
	}
	switch rtf.Detect(data) {
	case rtf.KindHTML:
		inner, err := rtf.Deencapsulate(data)
		if err != nil {
			return nil, err
		}
		return decodedBody("text/html", inner.Text), nil
	case rtf.KindNone:
		page, err := rtf.ToHTML(data)
		if err != nil {
			// Data that is not rich text gives no body.
			return nil, nil
		}
		body := decodedBody("text/html", page.HTML)
		if slices.ContainsFunc(page.Defects, func(d item.Defect) bool { return d.Code == rtf.DefectContentLimitExceeded }) {
			body.Content = cutContent{body.Content}
		}
		return body, nil
	}
	return nil, nil
}

// RTFBody returns PidTagRtfCompressed decompressed, or nil when there is none
// or it does not decompress.
func (m *Message) RTFBody() (*item.Body, error) {
	data, err := m.rtf()
	if data == nil {
		return nil, err
	}
	return &item.Body{ContentType: "application/rtf", Content: item.Bytes(data)}, nil
}
