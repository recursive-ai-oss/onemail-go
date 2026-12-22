package contact

import (
	"slices"
	"strings"

	"recursiveai.org/go/onemail/item"
)

var _ item.Item = (*Card)(nil)

// The methods below make a Card an item.Item. A card has no correspondents
// and no message identifiers; its addresses are in [Card.Emails].

// Kind returns item.KindContact, or item.KindDistributionList for a group.
func (c *Card) Kind() item.Kind {
	if strings.EqualFold(c.CardKind(), "group") {
		return item.KindDistributionList
	}
	return item.KindContact
}

// Subject returns the formatted name.
func (c *Card) Subject() (string, bool) { return c.FormattedName(), c.Property("FN") != nil }

// From returns nil.
func (c *Card) From() []item.Address { return nil }

// Sender reports none.
func (c *Card) Sender() (item.Address, bool) { return item.Address{}, false }

// To returns nil.
func (c *Card) To() []item.Address { return nil }

// Cc returns nil.
func (c *Card) Cc() []item.Address { return nil }

// Bcc returns nil.
func (c *Card) Bcc() []item.Address { return nil }

// ReplyTo returns nil.
func (c *Card) ReplyTo() []item.Address { return nil }

// Sent returns REV.
func (c *Card) Sent() (item.Date, bool) {
	t, ok := c.RevisionTime()
	return item.Date{Time: t, ZoneKnown: ok && strings.ContainsAny(c.Revision(), "Zz+")}, ok
}

// Date reports no other date.
func (c *Card) Date(item.DateSource) (item.Date, bool) { return item.Date{}, false }

// MessageID returns "".
func (c *Card) MessageID() string { return "" }

// InReplyTo returns nil.
func (c *Card) InReplyTo() []string { return nil }

// References returns nil.
func (c *Card) References() []string { return nil }

// ConversationTopic reports none.
func (c *Card) ConversationTopic() (string, bool) { return "", false }

// ConversationIndex returns nil.
func (c *Card) ConversationIndex() []byte { return nil }

// TextBody returns the first NOTE.
func (c *Card) TextBody() (*item.Body, error) {
	if c.Property("NOTE") == nil {
		return nil, nil
	}
	return &item.Body{ContentType: "text/plain", Charset: "utf-8", Content: item.Bytes([]byte(c.first("NOTE")))}, nil
}

// HTMLBody returns nil.
func (c *Card) HTMLBody() (*item.Body, error) { return nil, nil }

// RTFBody returns nil.
func (c *Card) RTFBody() (*item.Body, error) { return nil, nil }

// Attachments returns the photos, logos, sounds and keys held in the card.
func (c *Card) Attachments() ([]item.Attachment, error) {
	var out []item.Attachment
	for _, list := range [][]Media{c.Photos(), c.Logos(), c.Sounds(), c.Keys()} {
		for _, m := range list {
			if m.Data == nil {
				continue
			}
			a := item.Attachment{ContentType: m.MediaType, Content: item.Bytes(m.Data)}
			if a.ContentType == "" {
				a.ContentType = "application/octet-stream"
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// Defects returns those of the whole file.
func (c *Card) Defects() []item.Defect {
	if c.file == nil {
		return nil
	}
	return slices.Clone(c.file.Defects())
}

// Provenance gives the card's byte range when it is unchanged.
func (c *Card) Provenance() item.Provenance {
	start, end := c.Range()
	p := item.Provenance{Format: item.FormatVCard, Offset: start, Length: -1, Index: -1}
	if start >= 0 {
		p.Length = end - start
	}
	return p
}
