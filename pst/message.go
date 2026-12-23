package pst

import (
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Message is a message, appointment, contact or other item of a [Store].
type Message struct {
	// Message holds the properties, recipients and attachments.
	*mapi.Message
	// ID is the message's node.
	ID ndb.NID
	// Associated reports an associated message (see [Folder.Associated]).
	Associated bool
	// Folder is the folder the message is in, nil when that is not known.
	Folder *Folder
}

// The subnodes of a message that hold its tables (MS-PST section 2.4.5).
const (
	nidAttachmentTable ndb.NID = 0x671
	nidRecipientTable  ndb.NID = 0x692
	idAttachDataObject         = mapi.PidTagAttachDataBinary
)

// message reads the message of a node. It returns nil, with a defect, when the
// node holds no readable properties.
func (s *Store) message(n ndb.Node, folder *Folder, index int64) (*Message, error) {
	p := item.Provenance{Format: s.Format(), Offset: -1, Length: -1, Index: index}
	if folder != nil {
		p.Folder = folder.Path()
	}
	p.Recovery = s.recovery
	shared := &tree{s: s, node: n.NID, format: p, left: s.limits.MaxEmbeddedMessages,
		budget: budget{s.limits.MaxMessageBytes},
		most:   scaled(s.limits.MaxExpandedBytes, 64<<20, 4, s.f.Size())}
	m, err := shared.message(n.Data, n.Sub, n.NID, p, nil)
	if m == nil || err != nil {
		return nil, err
	}
	return &Message{Message: m, ID: n.NID, Associated: n.NID.Type() == ndb.NIDTypeAssocMessage, Folder: folder}, nil
}

// tree is what a message of a folder and the messages embedded in it share.
type tree struct {
	s      *Store
	node   ndb.NID
	format item.Provenance
	// left is the number of embedded messages that may still be read.
	left int
	// budget is the memory left for properties.
	budget budget
	// loaded is what has been loaded so far, most the bound on its bytes.
	loaded spent
	most   int64
}

// load counts bytes and objects about to be loaded. It is false, and nothing
// is counted, when the message or the store has no room for them.
func (t *tree) load(bytes, objects int64) bool {
	total := spent{t.loaded.bytes + bytes + objects*objectCost, t.loaded.objects + objects}
	if total.bytes > t.most || !t.s.walk.take(t.node, total) {
		return false
	}
	t.loaded = total
	return true
}

// message reads one message. sub is the subnode it is found under, for
// defects, and above the data of the messages that hold it.
func (t *tree) message(data, subnodes ndb.BID, sub ndb.NID, p item.Provenance, above []ndb.BID) (*mapi.Message, error) {
	if sub == t.node {
		sub = 0
	}
	r, err := t.s.open(data, subnodes, t.node, sub)
	if err != nil {
		return nil, err
	}
	if !r.load(t) {
		return nil, nil
	}
	pc, err := r.context()
	if pc == nil || err != nil {
		return nil, err
	}
	props, err := r.properties(pc)
	if err != nil {
		return nil, err
	}
	entries, err := r.h.Subnodes()
	if err != nil {
		return nil, err
	}
	above = append(slices.Clip(above), data)
	m := mapi.NewMessage(
		mapi.WithMaxDefects(t.s.limits.MaxDefects),
		mapi.WithProperties(mapi.NewBag(props...)),
		mapi.WithProvenance(p),
		mapi.WithRecipients(func() ([]*mapi.Recipient, error) { return t.recipients(entries, sub) }),
		mapi.WithAttachments(func() ([]*mapi.Attachment, error) { return t.attachments(entries, sub, above) }),
	)
	if _, ok := entries.Find(nidAttachmentTable); !ok && slices.ContainsFunc(entries, isAttachment) {
		r.report(DefectAmbiguousAttachmentTableMissing)
		m.AddDefect(defect(DefectAmbiguousAttachmentTableMissing))
	}
	r.done()
	return m, nil
}

func isAttachment(e ndb.Subnode) bool { return e.NID.Type() == ndb.NIDTypeAttachment }

// recipients reads the recipient table. A message without one has none.
func (t *tree) recipients(entries ndb.Subnodes, sub ndb.NID) ([]*mapi.Recipient, error) {
	e, ok := entries.Find(nidRecipientTable)
	if !ok {
		return nil, nil
	}
	if _, spent := t.s.walk.spentFor(t.node); spent {
		t.s.log.add(defect(DefectLimitReached), t.node, sub<<16^nidRecipientTable)
		return nil, nil
	}
	r, err := t.s.open(e.Data, e.Sub, t.node, sub<<16^e.NID)
	if err != nil {
		return nil, err
	}
	if !r.load(t) {
		return nil, nil
	}
	tc, err := r.table()
	if tc == nil || err != nil {
		return nil, err
	}
	defer r.done()
	var out []*mapi.Recipient
	for i := range tc.Len() {
		if len(out) >= t.s.limits.MaxRecipients || int64(i) >= t.s.maxRows() {
			r.report(DefectLimitReached)
			break
		}
		row, ok, err := tc.Row(i)
		if err != nil {
			return out, err
		}
		if !ok {
			continue
		}
		if !t.load(0, 1) {
			r.report(DefectLimitReached)
			break
		}
		props, err := r.row(tc, row)
		if err != nil {
			return out, err
		}
		if !r.keep(propertyCost) {
			break
		}
		out = append(out, mapi.NewRecipient(props...))
	}
	return out, nil
}
