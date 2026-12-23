package pst

import (
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// attached is one attachment to be read: its subnode and its row of the
// attachment table, -1 when it has none.
type attached struct {
	e          ndb.Subnode
	row        int
	found      bool
	mismatched bool
}

// attachments reads the attachments of a message, in the order of its
// attachment table. The subnodes decide which there are: a row whose
// identifier names none is paired with one that no row names.
func (t *tree) attachments(entries ndb.Subnodes, sub ndb.NID, above []ndb.BID, own *part) ([]*mapi.Attachment, error) {
	var (
		r    *reading
		tc   *ltp.TableContext
		list []attached
		lost []int // rows that name no attachment
	)
	if _, spent := t.walk.spentFor(t.node); spent && slices.ContainsFunc(entries, isAttachment) {
		t.limit(own, sub<<16^nidAttachmentTable)
		return nil, nil
	}
	if e, ok := entries.Find(nidAttachmentTable); ok {
		var err error
		if r, err = t.s.open(e.Data, e.Sub, t.node, sub<<16^e.NID); err != nil {
			return nil, err
		}
		r.part = own
		if r.load(t) {
			if tc, err = r.table(); err != nil {
				return nil, err
			}
		}
	}
	used := make(map[ndb.NID]bool)
	limit := t.s.limits.MaxAttachments
	over := false
	if tc != nil {
		defer r.done()
		for i := range tc.Len() {
			if len(list)+len(lost) >= limit || int64(i) >= t.s.maxRows() {
				over = true
				break
			}
			row, ok, err := tc.Row(i)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			id := ndb.NID(row.ID())
			if used[id] {
				// A second row for the same attachment adds none.
				t.s.log.add(defect(DefectDuplicateListing), t.node, sub<<16^id)
				// Each row read counts, or a table repeating one costs
				// its rows for every message that names it.
				if !t.load(0, 1) {
					over = true
					break
				}
				continue
			}
			e, ok := entries.Find(id)
			if ok && isAttachment(e) {
				used[id] = true
				list = append(list, attached{e: e, row: i, found: true})
			} else {
				lost = append(lost, len(list))
				list = append(list, attached{row: i})
			}
		}
	}
	for _, e := range entries {
		if !isAttachment(e) || used[e.NID] {
			continue
		}
		if len(lost) > 0 {
			a := &list[lost[0]]
			a.e, a.found, a.mismatched = e, true, true
			lost = lost[1:]
			continue
		}
		if len(list) >= limit {
			over = true
			break
		}
		// Without a table there is nothing to disagree with.
		list = append(list, attached{e: e, row: -1, found: true, mismatched: tc != nil})
	}
	if over {
		t.limit(own, sub<<16^nidAttachmentTable)
	}

	var out []*mapi.Attachment
	for _, a := range list {
		if !t.budget.take(propertyCost) || !t.load(0, 1) {
			t.limit(own, sub<<16^nidAttachmentTable)
			break
		}
		if !a.found {
			t.s.log.add(defect(DefectNodeNotFound), t.node, sub<<16^ndb.NID(a.row))
			continue
		}
		var cells []mapi.Property
		if a.row >= 0 {
			row, ok, err := tc.Row(a.row)
			if err != nil {
				return out, err
			}
			if ok {
				if cells, err = r.row(tc, row); err != nil {
					return out, err
				}
			}
		}
		one, err := t.attachment(a.e, sub, cells, above, own)
		if err != nil {
			return out, err
		}
		if a.mismatched {
			t.s.log.add(defect(DefectRowIDMismatch), t.node, sub<<16^a.e.NID)
			one.AddDefect(defect(DefectRowIDMismatch))
		}
		out = append(out, one)
	}
	return out, nil
}

// attachment reads one attachment: the properties of its subnode, with those
// only its table row has.
func (t *tree) attachment(e ndb.Subnode, sub ndb.NID, cells []mapi.Property, above []ndb.BID, own *part) (*mapi.Attachment, error) {
	place := sub<<16 ^ e.NID
	r, err := t.s.open(e.Data, e.Sub, t.node, place)
	if err != nil {
		return nil, err
	}
	r.part = own
	if !r.load(t) {
		a := mapi.NewAttachment(cells...)
		a.Missing = true
		a.AddDefect(defect(DefectLimitReached))
		return a, nil
	}
	pc, err := r.context()
	if err != nil {
		return nil, err
	}
	if pc == nil {
		a := mapi.NewAttachment(cells...)
		a.Missing = true
		a.AddDefect(defect(DefectContextUnreadable))
		return a, nil
	}
	defer r.done()
	props, err := r.properties(pc)
	if err != nil {
		return nil, err
	}
	stored := len(props)
	for _, c := range cells {
		if !slices.ContainsFunc(props[:stored], func(p mapi.Property) bool { return p.ID() == c.ID() }) {
			props = append(props, c)
		}
	}
	a := mapi.NewAttachment(props...)
	if err := t.object(r, a, place, above, own); err != nil {
		return a, err
	}
	// Data the attachment's properties name and that is not there now was
	// left out.
	if _, ok, err := pc.Property(uint16(idAttachDataObject)); err != nil {
		return a, err
	} else if ok && !a.HasMessage() && !slices.ContainsFunc(slices.Collect(a.Props.All()),
		func(p mapi.Property) bool { return p.ID() == idAttachDataObject }) {
		a.Missing = true
	}
	return a, nil
}

// object follows the object property of an attachment (MS-PST section
// 2.4.6.2): to an embedded message, or to the data of an OLE object, which
// becomes the property's value.
func (t *tree) object(r *reading, a *mapi.Attachment, place ndb.NID, above []ndb.BID, own *part) error {
	p, ok := a.Props.Find(idAttachDataObject, mapi.TypeObject)
	if !ok {
		return nil
	}
	raw, err := p.Bytes()
	if err != nil {
		return err
	}
	fail := func(c item.Code) {
		r.report(c)
		a.AddDefect(defect(c))
	}
	if len(raw) < 4 {
		fail(DefectValueUnreadable)
		return nil
	}
	// Four bytes and no more are the identifier alone, as made of a bare
	// reference when the property was read.
	if len(raw) == 4 {
		fail(DefectAmbiguousObjectReference)
	}
	e, ok, err := r.h.Subnode(ndb.NID(le.Uint32(raw)))
	if err != nil {
		return err
	}
	if !ok {
		fail(DefectNodeNotFound)
		a.Missing = true
		return nil
	}
	if a.Method() != mapi.AttachEmbeddedMessage {
		d, err := t.s.f.Data(e.Data)
		if err != nil {
			return err
		}
		if !t.load(d.Len(), 0) {
			fail(DefectLimitReached)
			a.Props.Delete(p.Key())
			return nil
		}
		var content item.Content = d
		if h := t.s.holes; h != nil && !h.complete(e.Data) {
			h.missing(place, uint16(idAttachDataObject), mapi.TypeObject, true)
			content = incompleteContent{d}
		}
		stored := mapi.NewLazyProperty(idAttachDataObject, mapi.TypeObject, t.keep(content))
		stored.Flags = 0
		a.Props.Set(stored)
		return nil
	}
	switch {
	case len(above) > t.s.limits.MaxEmbeddingDepth, slices.Contains(above, e.Data):
		fail(DefectEmbeddingTooDeep)
		a.Missing = true
		return nil
	case t.left <= 0 || !t.load(0, 1):
		fail(DefectLimitReached)
		a.Missing = true
		return nil
	}
	// Only that the message is there is checked now; it is read when asked
	// for.
	inner, err := t.s.open(e.Data, e.Sub, t.node, place<<16^e.NID)
	if err != nil {
		return err
	}
	inner.part = own
	// What the inner message loads is counted when it is read.
	if pc, err := inner.context(); pc == nil || err != nil {
		if err == nil {
			a.Missing = true
			a.AddDefect(defect(DefectContextUnreadable))
		}
		return err
	}
	t.left--
	format := t.format
	format.Index = -1
	a.SetMessageLoader(func() (*mapi.Message, error) {
		if err := t.stale(); err != nil {
			return nil, err
		}
		inner := &part{}
		m, err := t.message(e.Data, e.Sub, place<<16^e.NID, format, above, inner)
		if m == nil && err == nil {
			// There is no message to hand out: the attachment says so, and
			// when a limit is why, so does the message that holds it.
			a.Missing = true
			if inner.cut {
				a.AddDefect(defect(DefectLimitReached))
				own.say(DefectLimitReached)
			}
		}
		return m, err
	})
	return nil
}
