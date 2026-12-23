package eml

import "recursiveai.org/go/onemail/item"

// Unpacked is what a part that packs other content, such as a TNEF stream
// (winmail.dat), gives the item view in its own place.
type Unpacked struct {
	// Attachments take the part's place among the message's attachments.
	Attachments []item.Attachment
	// Text, HTML and RTF are bodies, shown where the message has no body of
	// that form itself. Each may be nil.
	Text, HTML, RTF *item.Body
	// Defects are added to the message's.
	Defects []item.Defect
}

// Unpacker reads one leaf of a message whose header is header. It returns nil
// to leave the part the ordinary attachment it is.
type Unpacker func(header *Header, part *Entity) *Unpacked

// WithUnpacker has the [item.Item] view of a message, and of the messages
// inside it, show what u finds in a part instead of the part itself. The tree
// is not changed, and writing the message gives the same bytes. u is asked once
// for each part, when the view first needs it.
func WithUnpacker(u Unpacker) Option {
	return func(c *config) { c.unpacker = u }
}

func (m *Message) unpack(e *Entity) *Unpacked {
	if m.unpacker == nil || e.kind != KindLeaf {
		return nil
	}
	u, asked := m.unpacked[e]
	if !asked {
		u = m.unpacker(&m.Root.Header, e)
		if m.unpacked == nil {
			m.unpacked = map[*Entity]*Unpacked{}
		}
		m.unpacked[e] = u
	}
	return u
}

// allUnpacked lists what the parts gave, in document order. The parts chosen
// as bodies are not asked.
func (m *Message) allUnpacked() []*Unpacked {
	if m.unpacker == nil {
		return nil
	}
	// A tree that shares too much is walked once over each entity.
	text, _ := m.bodyEntity("text/plain")
	html, _ := m.bodyEntity("text/html")
	entities, err := m.Root.entities()
	if err != nil {
		entities = m.Root.distinct()
	}
	var out []*Unpacked
	for _, e := range entities {
		if e != text && e != html {
			if u := m.unpack(e); u != nil {
				out = append(out, u)
			}
		}
	}
	return out
}

// unpackedBody is the first body of one form that a part gave.
func (m *Message) unpackedBody(pick func(*Unpacked) *item.Body) *item.Body {
	for _, u := range m.allUnpacked() {
		if b := pick(u); b != nil {
			return b
		}
	}
	return nil
}
