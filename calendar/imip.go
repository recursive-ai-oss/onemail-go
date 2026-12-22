package calendar

import (
	"bytes"
	"io"
	"strings"

	"recursiveai.org/go/onemail/charset"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/eml"
)

// MessagePart is a calendar carried by a message (RFC 6047).
type MessagePart struct {
	// Entity is the MIME part, the message itself for a single-part one.
	Entity *eml.Entity
	// MediaType is the part's type in lower case, usually "text/calendar".
	MediaType string
	// Method is the method parameter of Content-Type, or "". RFC 6047
	// requires it to agree with the calendar's METHOD, which real mail does not
	// always do; see [Calendar.Method].
	Method string
	// Disposition and FileName are as the part states them.
	Disposition, FileName string
	// Content is the part with its transfer encoding removed, in its charset.
	Content []byte
}

// Calendar parses the part, converting it from the charset the part names.
// Without a conversion the calendar keeps Content's bytes.
func (p MessagePart) Calendar(opts ...cl.Option) (*Calendar, error) {
	data := p.Content
	_, params := p.Entity.ContentType()
	for _, q := range params {
		if !strings.EqualFold(q.Name, "charset") {
			continue
		}
		if e, ok := charset.Lookup(q.Value); ok && e != charset.UTF8 && !strings.EqualFold(q.Value, "us-ascii") {
			text, _ := e.Decode(data)
			data = []byte(text)
		}
	}
	return Parse(data, opts...)
}

// MessageParts returns the calendar parts of a message in document order:
// those of type text/calendar or application/ics and those whose file name
// ends in ".ics", alternatives and attachments alike. Parts of attached
// messages are not searched. The error is from reading the content.
func MessageParts(m *eml.Message) ([]MessagePart, error) {
	var out []MessagePart
	stack := []*eml.Entity{m.Root}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		parts := e.Parts()
		for i := len(parts) - 1; i >= 0; i-- {
			stack = append(stack, parts[i])
		}
		mediaType, params := e.ContentType()
		name := e.FileName()
		if e.Kind() != eml.KindLeaf || mediaType != "text/calendar" && mediaType != "application/ics" &&
			!strings.HasSuffix(strings.ToLower(name), ".ics") {
			continue
		}
		p := MessagePart{Entity: e, MediaType: mediaType, FileName: name}
		for _, q := range params {
			if strings.EqualFold(q.Name, "method") {
				p.Method = q.Value
				break
			}
		}
		p.Disposition, _ = e.Disposition()
		if c := e.Content(); c != nil {
			r, err := c.Open()
			if err != nil {
				return out, err
			}
			var b bytes.Buffer
			_, err = io.Copy(&b, r)
			r.Close()
			if err != nil {
				return out, err
			}
			p.Content = b.Bytes()
		}
		out = append(out, p)
	}
	return out, nil
}
