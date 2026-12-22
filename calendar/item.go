package calendar

import (
	"slices"
	"strings"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
)

var _ item.Item = (*Component)(nil)

// The methods below make a Component an item.Item. A VCALENDAR answers for
// its first event, to-do or journal.

// subject is the component the item view describes.
func (c *Component) view() *Component {
	if c.Is("VCALENDAR") {
		for _, x := range c.Children() {
			if x.Is("VEVENT") || x.Is("VTODO") || x.Is("VJOURNAL") {
				return x
			}
		}
	}
	return c
}

// Kind is an appointment for VEVENT, a task for VTODO, a journal for VJOURNAL
// and other for the rest.
func (c *Component) Kind() item.Kind {
	switch v := c.view(); {
	case v.Is("VEVENT"):
		return item.KindAppointment
	case v.Is("VTODO"):
		return item.KindTask
	case v.Is("VJOURNAL"):
		return item.KindJournal
	}
	return item.KindOther
}

// Subject returns the SUMMARY.
func (c *Component) Subject() (string, bool) { return c.view().TextOf("SUMMARY") }

func address(a Attendee) item.Address { return item.Address{Name: a.CommonName, Addr: a.Email} }

// From returns the organizer.
func (c *Component) From() []item.Address {
	if a, ok := c.view().Organizer(); ok {
		return []item.Address{address(a)}
	}
	return nil
}

// Sender returns the organizer's SENT-BY address.
func (c *Component) Sender() (item.Address, bool) {
	if a, ok := c.view().Organizer(); ok && a.SentBy != "" {
		return item.Address{Addr: email(a.SentBy)}, true
	}
	return item.Address{}, false
}

func (c *Component) recipients(optional bool) []item.Address {
	var out []item.Address
	for _, a := range c.view().Attendees() {
		if strings.EqualFold(a.Role, "OPT-PARTICIPANT") == optional {
			out = append(out, address(a))
		}
	}
	return out
}

// To returns the attendees that are not optional.
func (c *Component) To() []item.Address { return c.recipients(false) }

// Cc returns the optional attendees.
func (c *Component) Cc() []item.Address { return c.recipients(true) }

// Bcc returns nil.
func (c *Component) Bcc() []item.Address { return nil }

// ReplyTo returns nil.
func (c *Component) ReplyTo() []item.Address { return nil }

func (c *Component) itemDate(t cl.Time) (item.Date, bool) {
	switch t.Kind {
	case 0:
		return item.Date{}, false
	case cl.TimeUTC:
		return item.Date{Time: t.Wall, ZoneKnown: true}, true
	case cl.TimeZoned:
		if z, ok := c.Calendar().Zones().Resolve(t.TZID); ok {
			instant, _ := z.UTC(t.Wall)
			offset := int(t.Wall.Sub(instant) / time.Second)
			return item.Date{Time: instant.In(time.FixedZone("", offset)), ZoneKnown: true}, true
		}
	}
	return item.Date{Time: t.Wall}, true
}

// Sent returns DTSTAMP, or else CREATED.
func (c *Component) Sent() (item.Date, bool) {
	v := c.view()
	if d, ok := c.itemDate(v.Stamp()); ok {
		return d, true
	}
	return c.itemDate(v.Created())
}

// Date answers DateCreation with CREATED; a calendar records no other source.
func (c *Component) Date(source item.DateSource) (item.Date, bool) {
	if source == item.DateCreation {
		return c.itemDate(c.view().Created())
	}
	return item.Date{}, false
}

// MessageID returns "".
func (c *Component) MessageID() string { return "" }

// InReplyTo returns nil.
func (c *Component) InReplyTo() []string { return nil }

// References returns nil.
func (c *Component) References() []string { return nil }

// ConversationTopic reports none.
func (c *Component) ConversationTopic() (string, bool) { return "", false }

// ConversationIndex returns nil.
func (c *Component) ConversationIndex() []byte { return nil }

func textBody(contentType, text string) *item.Body {
	return &item.Body{ContentType: contentType, Charset: "utf-8", Content: item.Bytes([]byte(text))}
}

// TextBody returns the DESCRIPTION.
func (c *Component) TextBody() (*item.Body, error) {
	if s, ok := c.view().TextOf("DESCRIPTION"); ok {
		return textBody("text/plain", s), nil
	}
	return nil, nil
}

// HTMLBody returns the X-ALT-DESC property with an HTML FMTTYPE, as Outlook
// writes it.
func (c *Component) HTMLBody() (*item.Body, error) {
	for _, p := range c.view().Properties("X-ALT-DESC") {
		if t, _ := p.Param("FMTTYPE"); strings.EqualFold(t, "text/html") {
			return textBody("text/html", p.Text()), nil
		}
	}
	return nil, nil
}

// RTFBody returns nil.
func (c *Component) RTFBody() (*item.Body, error) { return nil, nil }

// Attachments returns the ATTACH properties that hold their data. Those that
// only name a URI are not stored content and are left to Properties.
func (c *Component) Attachments() ([]item.Attachment, error) {
	var out []item.Attachment
	for _, p := range c.view().Properties("ATTACH") {
		kind, _ := p.Param("VALUE")
		if p.Encoding() == "" && !strings.EqualFold(kind, "BINARY") {
			continue
		}
		data, ok := cl.DecodeBase64(p.Value())
		if !ok {
			continue
		}
		a := item.Attachment{Content: item.Bytes(data), ContentType: "application/octet-stream"}
		if t, ok := p.Param("FMTTYPE"); ok {
			a.ContentType = strings.ToLower(t)
		}
		for _, n := range []string{"FILENAME", "X-FILENAME"} {
			if f, ok := p.Param(n); ok && a.FileName == "" {
				a.FileName = f
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// Defects returns those of the whole calendar.
func (c *Component) Defects() []item.Defect { return slices.Clone(c.Calendar().Defects()) }

// Provenance gives the component's byte range when it is unchanged.
func (c *Component) Provenance() item.Provenance {
	start, end := c.Range()
	p := item.Provenance{Format: item.FormatICS, Offset: start, Length: -1, Index: -1}
	if start >= 0 {
		p.Length = end - start
	}
	return p
}
