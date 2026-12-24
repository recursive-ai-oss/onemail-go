package smtp

import (
	"bytes"
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// facts is what sending a message needs to know about its structure.
type facts struct {
	binary        bool // a part is declared binary
	international bool // a header of a part holds non-ASCII bytes
	signed        bool // re-encoding would break a signature or encryption
	composite     bool // the message holds parts or another message
}

func examine(msg *Message, h *header) (facts, error) {
	var f facts
	m := msg.tree
	if m == nil {
		// Of a reader only the header is known.
		data := msg.data
		if msg.stream != nil {
			data = h.all
		}
		var err error
		if m, err = eml.Parse(data); err != nil {
			return f, err
		}
	}
	root, _ := m.Root.ContentType()
	f.composite = strings.HasPrefix(keyword(root), "multipart/") || strings.HasPrefix(keyword(root), "message/")
	for e := range m.Root.All() {
		if strings.EqualFold(string(e.TransferEncoding()), "binary") {
			f.binary = true
		}
		mediaType, _ := e.ContentType()
		switch t := keyword(mediaType); {
		case t == "multipart/signed", t == "multipart/encrypted",
			strings.HasPrefix(t, "application/pkcs7-"), strings.HasPrefix(t, "application/x-pkcs7-"),
			strings.HasPrefix(t, "application/pgp"):
			f.signed = true
		}
		for field := range e.Header.All() {
			name := keyword(field.Name())
			if name == "dkim-signature" || name == "domainkey-signature" || strings.HasPrefix(name, "arc-") {
				f.signed = true
			}
			// The message's own header is judged as it is sent.
			if e != m.Root && !ascii(field.Raw()) {
				f.international = true
			}
		}
	}
	return f, nil
}

// downgrade re-encodes the parts of a copy of a message that a server cannot
// take: binary ones, and with sevenBit 8-bit ones too. 8-bit text becomes
// quoted-printable and everything else base64 (RFC 6152 section 3).
func downgrade(data []byte, sevenBit bool) ([]byte, error) {
	m, err := eml.Parse(data)
	if err != nil {
		return nil, err
	}
	if m.Truncated() {
		return nil, fmt.Errorf("%w: the message is beyond the reading limits", ErrDowngradeRefused)
	}
	for e := range m.Root.All() {
		encoding := keyword(string(e.TransferEncoding()))
		if e.Kind() != eml.KindLeaf {
			if encoding != "binary" && (encoding != "8bit" || !sevenBit) {
				continue
			}
			// RFC 2046 section 5.2.1: an embedded message may not be encoded.
			if mediaType, _ := e.ContentType(); strings.HasPrefix(keyword(mediaType), "message/") {
				return nil, fmt.Errorf("%w: an embedded message holds 8-bit or binary content", ErrDowngradeRefused)
			}
			if err := e.Header.Set("Content-Transfer-Encoding", "7bit"); err != nil {
				return nil, err
			}
			continue
		}
		switch encoding {
		case "quoted-printable", "base64":
			continue
		}
		var body bytes.Buffer
		if _, err := e.Decode(&body); err != nil {
			return nil, err
		}
		if encoding != "binary" && (!sevenBit || ascii(body.Bytes())) {
			continue
		}
		to := eml.EncodingBase64
		// Quoted-printable would rewrite a binary part's line breaks.
		if mediaType, _ := e.ContentType(); encoding != "binary" && strings.HasPrefix(keyword(mediaType), "text/") {
			to = eml.EncodingQuotedPrintable
		}
		if err := e.SetContent(item.Bytes(body.Bytes()), to); err != nil {
			return nil, err
		}
		if m.Root.MIMEVersion() == "" {
			if err := m.Root.Header.Set("MIME-Version", "1.0"); err != nil {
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
