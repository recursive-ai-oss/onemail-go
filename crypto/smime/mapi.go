package smime

import (
	"bytes"
	"errors"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// ErrNotSMIME is returned for an Outlook item that holds no S/MIME message.
var ErrNotSMIME = errors.New("smime: not an S/MIME item")

// IsSMIMEClass reports whether a message class is that of an S/MIME item: one
// ending in ".SMIME" or ".SMIME.MultipartSigned" (MS-OXOSMIME section 2.1.3).
func IsSMIMEClass(class string) bool {
	c := lower(class)
	return strings.HasSuffix(c, ".smime") || strings.HasSuffix(c, ".smime.multipartsigned")
}

// Entity rebuilds the Internet message an Outlook S/MIME item holds in its
// first attachment with data (MS-OXOSMIME section 2.1.3), with a From field
// naming the item's sender. A clear-signed item keeps the signed bytes as they
// were, so its signature still verifies.
//
// The sender is the item's own property, which no signature covers.
func Entity(m *mapi.Message, opts ...OpenOption) (*eml.Message, error) {
	var cfg openConfig
	for _, o := range opts {
		o(&cfg)
	}
	if m == nil || !IsSMIMEClass(m.Class()) {
		return nil, ErrNotSMIME
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		return nil, err
	}
	for _, a := range attachments {
		content := a.Data()
		if content == nil {
			continue
		}
		limit := cfg.limits.content()
		data, over, err := readLimited(content, limit+min(maxOverhead, 1<<62-limit))
		if err != nil {
			return nil, err
		}
		if over {
			return nil, item.ErrLimit
		}
		if len(data) == 0 {
			continue
		}
		var out bytes.Buffer
		if from := sender(m); from != "" {
			out.WriteString(from)
		}
		out.WriteString("MIME-Version: 1.0\r\n")
		if strings.HasSuffix(lower(m.Class()), ".multipartsigned") {
			out.Write(data)
		} else {
			out.WriteString("Content-Type: " + contentType(m, a) + "\r\nContent-Transfer-Encoding: base64\r\n\r\n")
			writeBase64(&out, data)
		}
		return eml.Parse(out.Bytes())
	}
	return nil, ErrNotSMIME
}

// sender returns a From field for the item's sender, or "".
func sender(m *mapi.Message) string {
	var h eml.Header
	for _, a := range m.From() {
		if a.Addr == "" || h.SetAddresses("From", eml.Address{Name: a.Name, Addr: a.Addr}) != nil {
			continue
		}
		if f, ok := h.Lookup("From"); ok {
			if !bareCR(f.Raw()) {
				return string(fieldLine(f))
			}
		}
	}
	return ""
}

// contentType is the Content-Type the item stored as an Internet header
// (MS-OXOSMIME section 2.1.3.2), when it is that of an S/MIME entity.
func contentType(m *mapi.Message, a *mapi.Attachment) string {
	if v, ok := m.String(mapi.PidNameContentType); ok && !strings.ContainsFunc(v, func(r rune) bool { return r < ' ' && r != '\t' || r > '~' }) {
		media, _, _ := eml.ParseParameters([]byte(v))
		if t := lower(media); t == "application/pkcs7-mime" || t == "application/x-pkcs7-mime" {
			return v
		}
	}
	if t := lower(a.MIMEType()); t == "application/x-pkcs7-mime" {
		return t + `; name="smime.p7m"`
	}
	return `application/pkcs7-mime; name="smime.p7m"`
}

// OpenMAPI opens the S/MIME message of an Outlook item, from a MSG, PST or OST
// file, as [Open] does the message [Entity] rebuilds. Show the result's content,
// not the item's own body properties, which no signature covers.
func OpenMAPI(m *mapi.Message, opts ...OpenOption) (*Result, error) {
	msg, err := Entity(m, opts...)
	if err != nil {
		return nil, err
	}
	r, err := Open(msg, opts...)
	if err != nil {
		return nil, err
	}
	// Only the first attachment with data is the signed or encrypted message
	// (MS-OXOSMIME section 2.1.3); any other is outside its protection.
	if a, err := m.AttachmentTable(); err != nil {
		return nil, err
	} else if len(a) > 1 && r.IsSMIME() && !r.has(DefectUnprotectedWrapper) {
		r.Defects = append(r.Defects, defect(DefectUnprotectedWrapper))
	}
	return r, nil
}
