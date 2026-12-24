// Package show builds the message to display for an opened signed or
// encrypted message, the same way for S/MIME and OpenPGP.
package show

import (
	"bytes"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/crypto/internal/bound"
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
// dropped and with those named in replaced taken from the protected entity, over
// the content's MIME fields and body. Other fields the content carries are
// dropped, since nothing vouches for them. The message reads the content where
// it is held, so neither may be modified.
func Message(outer *eml.Entity, content *eml.Message, source *io.SectionReader, protected *eml.Entity, replaced, dropped []string) *eml.Message {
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
	// The content may be large, so what is shown reads it where it is held
	// and copies only the header block.
	body, err := written(root, source)
	if err != nil {
		return nil
	}
	m, err := eml.ParseReaderAt(body, body.Size())
	if err != nil {
		return nil
	}
	m.Root.Header.DeleteFunc(func(f eml.Field) bool { return !strings.HasPrefix(sender.Fold(f.Name()), "content-") })
	prefix, rest, err := over(m, body)
	if err != nil {
		return nil
	}
	head.Write(prefix)
	shown := bound.Join(bound.Section(head.Bytes()), rest)
	out, err := eml.ParseReaderAt(shown, shown.Size())
	if err != nil {
		return nil
	}
	return out
}

// written returns what writing e gives: the bytes of source it was read from
// when they are the same, and a copy otherwise.
func written(e *eml.Entity, source *io.SectionReader) (*io.SectionReader, error) {
	if start, end := e.Range(); source != nil && start >= 0 && end <= source.Size() {
		section := io.NewSectionReader(source, start, end-start)
		c := &compare{with: section}
		if _, err := e.WriteTo(c); err != nil {
			return nil, err
		}
		if c.differs == 0 && c.at == section.Size() {
			return section, nil
		}
	}
	var b bytes.Buffer
	if _, err := e.WriteTo(&b); err != nil {
		return nil, err
	}
	return bound.Section(b.Bytes()), nil
}

// over returns what writing m gives as new bytes followed by the longest end
// of old that it ends in.
func over(m *eml.Message, old *io.SectionReader) (prefix []byte, rest *io.SectionReader, err error) {
	size := &compare{}
	if _, err := m.WriteTo(size); err != nil {
		return nil, nil, err
	}
	// Aligned at the ends, find the last byte that differs.
	shift := old.Size() - size.at
	c := &compare{with: old, at: shift}
	if _, err := m.WriteTo(c); err != nil {
		return nil, nil, err
	}
	first := &head{left: max(c.differs-shift, 0)}
	if _, err := m.WriteTo(first); err != nil {
		return nil, nil, err
	}
	from := shift + int64(len(first.b))
	return first.b, io.NewSectionReader(old, from, old.Size()-from), nil
}

// compare counts what is written and notes where it last differs from with:
// differs is the offset after that byte, 0 if none did.
type compare struct {
	with        io.ReaderAt
	at, differs int64
	buf         []byte
}

func (c *compare) Write(p []byte) (int, error) {
	n := len(p)
	if c.with == nil {
		c.at += int64(n)
		return n, nil
	}
	if c.buf == nil {
		c.buf = make([]byte, 32<<10)
	}
	for len(p) > 0 {
		k := min(len(p), len(c.buf))
		// What lies before the start of with differs from it.
		got := 0
		if c.at >= 0 {
			var err error
			if got, err = c.with.ReadAt(c.buf[:k], c.at); err != nil && err != io.EOF {
				return 0, err
			}
		} else {
			k = int(min(int64(k), -c.at))
		}
		if got != k || !bytes.Equal(c.buf[:k], p[:k]) {
			last := k - 1
			for last >= 0 && last < got && c.buf[last] == p[last] {
				last--
			}
			c.differs = c.at + int64(last) + 1
		}
		c.at += int64(k)
		p = p[k:]
	}
	return n, nil
}

// head keeps the first left bytes written to it.
type head struct {
	b    []byte
	left int64
}

func (h *head) Write(p []byte) (int, error) {
	k := min(int64(len(p)), h.left)
	h.b, h.left = append(h.b, p[:k]...), h.left-k
	return len(p), nil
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
