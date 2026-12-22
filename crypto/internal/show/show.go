// Package show builds the message to display for an opened signed or
// encrypted message, the same way for S/MIME and OpenPGP.
package show

import (
	"bytes"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
)

// Displayed are the fields that, when a message protects its headers, are only
// shown if they are among the protected ones (RFC 9788 section 4).
var Displayed = []string{"from", "sender", "reply-to", "to", "cc", "subject", "date",
	"message-id", "in-reply-to", "references"}

// Marked reports content that says it repeats the message's header fields
// (RFC 9788 section 2, and the drafts before it).
func Marked(m *eml.Message) bool {
	_, params := m.Root.ContentType()
	return params.Get("protected-headers") != "" || params.Get("hp") != "" || m.Root.Kind() == eml.KindMessage
}

// HeaderEntity is the entity whose header fields protected content repeats:
// the content itself, or the message inside a message/rfc822.
func HeaderEntity(m *eml.Message) *eml.Entity {
	if m.Root.Kind() == eml.KindMessage {
		if in := m.Root.Embedded(); in != nil {
			return in
		}
	}
	return m.Root
}

// Message builds the message to display: the outer header fields, without those
// dropped and with those named in replaced taken from the protected entity, over the content's MIME fields and
// body. Other fields the content carries are dropped, since nothing vouches for
// them.
func Message(outer *eml.Entity, content *eml.Message, protected *eml.Entity, replaced, dropped []string) *eml.Message {
	root := content.Root
	if Marked(content) {
		root = HeaderEntity(content)
	}
	var head bytes.Buffer
	fromContent := make(map[string]bool, len(replaced))
	for _, n := range replaced {
		fromContent[n] = true
	}
	for f := range outer.Header.All() {
		name := sender.Fold(f.Name())
		if name == "" || name == "mime-version" || strings.HasPrefix(name, "content-") || fromContent[name] ||
			name == gossip || slices.Contains(dropped, name) {
			continue
		}
		head.Write(sender.FieldLine(f))
	}
	if protected != nil {
		for f := range protected.Header.All() {
			if fromContent[sender.Fold(f.Name())] {
				head.Write(sender.FieldLine(f))
			}
		}
	}
	head.WriteString("MIME-Version: 1.0\r\n")
	var body bytes.Buffer
	if _, err := root.WriteTo(&body); err != nil {
		return nil
	}
	m, err := eml.Parse(body.Bytes())
	if err != nil {
		return nil
	}
	h := &m.Root.Header
	for i := h.Len() - 1; i >= 0; i-- {
		if !strings.HasPrefix(sender.Fold(h.At(i).Name()), "content-") {
			h.Remove(i)
		}
	}
	body.Reset()
	if _, err := m.WriteTo(&body); err != nil {
		return nil
	}
	out, err := eml.Parse(append(head.Bytes(), body.Bytes()...))
	if err != nil {
		return nil
	}
	return out
}

// gossip is believed only from inside the encryption (Autocrypt Level 1), so
// the field outside is never shown.
const gossip = "autocrypt-gossip"

// HeadersOnly is what is shown when there is no content: the message's header
// fields over nothing.
func HeadersOnly(outer *eml.Entity) *eml.Message {
	var head bytes.Buffer
	for f := range outer.Header.All() {
		if name := sender.Fold(f.Name()); name != "" && name != "mime-version" && !strings.HasPrefix(name, "content-") && name != gossip {
			head.Write(sender.FieldLine(f))
		}
	}
	head.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n")
	m, err := eml.Parse(head.Bytes())
	if err != nil {
		return eml.NewMessage(&eml.Entity{})
	}
	return m
}
