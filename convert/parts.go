package convert

import (
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/mapi"
)

// TimeZoneComponent returns the VTIMEZONE (RFC 5545 section 3.6.5) of a time
// zone an Outlook item defines, as [ToICalendar] writes it, under the zone's
// name or else one made from its offset from UTC. It is nil for a nil zone.
func TimeZoneComponent(z *mapi.TimeZone) *cl.Component {
	if z == nil {
		return nil
	}
	named := zone{id: zoneName(z.ID), tz: *z}
	if len(z.Rules) == 0 {
		named.tz.Rules = []mapi.TimeZoneRule{z.Rule}
	}
	if named.id == "" {
		named.id = offsetZoneName(named.tz.Rules[0])
	}
	root := cl.New().Root
	writeZone(root, &named)
	tz := root.Components("VTIMEZONE")[0]
	_ = root.Remove(0)
	return tz
}

// TNEFPart is a part of a message that holds a TNEF stream (MS-OXTNEF), such
// as winmail.dat.
type TNEFPart struct {
	Entity *eml.Entity
	// Message is the Outlook message the stream holds. It is nil when the
	// stream cannot be read whole or belongs to another message.
	Message *mapi.Message
}

// TNEFParts returns the TNEF parts of a message, those of messages embedded in
// it included, in the order of [eml.Entity.All]: a part typed
// application/ms-tnef, named winmail.dat, or of an application type and
// beginning with the TNEF signature. A part is read with the header fields of
// the message it is in, as [UnpackTNEF] reads it. Of the options, those for
// reading TNEF apply. The error is that of reading a part.
func TNEFParts(m *eml.Message, opts ...Option) ([]TNEFPart, error) {
	if m == nil || m.Root == nil {
		return nil, nil
	}
	im := &importer{c: newConfig(opts)}
	var out []TNEFPart
	// The header of the message each entity belongs to.
	headers := map[*eml.Entity]*eml.Header{}
	n := 0
	for e := range m.Root.All() {
		if n++; n == manyEntities {
			if err := sharedWithoutBound(m); err != nil {
				return nil, err
			}
		}
		h := headers[e]
		if h == nil {
			h = &m.Root.Header
		}
		if in := e.Embedded(); in != nil {
			headers[in] = &in.Header
		}
		for _, p := range e.Parts() {
			headers[p] = h
		}
		if e.Kind() != eml.KindLeaf {
			continue
		}
		kind, _ := e.ContentType()
		ok, err := isTNEF(part{e: e, kind: kind})
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		found := TNEFPart{Entity: e}
		t, _, err := im.tnef(part{e: e, kind: kind}, h)
		if err != nil {
			return nil, err
		}
		if t != nil {
			found.Message = t.file.Message()
		}
		out = append(out, found)
	}
	return out, nil
}
