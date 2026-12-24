package pst

import (
	"fmt"
	"io"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/internal/ndbhook"
	"recursiveai.org/go/onemail/pst/ltp"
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

	// failed reports whether a block of the message fails its checksum.
	failed func() (bool, error)
}

// ChecksumFailed reports whether a block that holds the message, its
// recipients, attachments or attached messages fails its checksum (MS-PST
// section 5.3). Such content is read as stored: nothing is missing, but it may
// be wrong. All blocks of the message are read for the answer. It is false for
// a Message that no store handed out.
func (m *Message) ChecksumFailed() (bool, error) {
	if m.failed == nil {
		return false, nil
	}
	return m.failed()
}

// The subnodes of a message that hold its tables (MS-PST section 2.4.5).
const (
	nidAttachmentTable ndb.NID = 0x671
	nidRecipientTable  ndb.NID = 0x692
	idAttachDataObject         = mapi.PidTagAttachDataBinary
)

// message reads the message of a node. It returns nil, with a defect, when the
// node holds no readable properties.
//
// A message that no longer fits a limit is still there to be listed: it has the
// cells of its row, when the caller read it from a table, and the defect.
func (s *Store) message(n ndb.Node, folder *Folder, index int64, row func() ([]mapi.Property, error)) (*Message, error) {
	return s.messageWithin(s.walk, nil, n, folder, index, row)
}

// messageWithin reads a message that counts towards w, which is nil when only
// the limits of one message are to apply. gone, when not nil, says whether what
// is read later is still there (see [Editor.staleCheck]).
func (s *Store) messageWithin(w *walk, gone func() error, n ndb.Node, folder *Folder, index int64, row func() ([]mapi.Property, error)) (*Message, error) {
	p := item.Provenance{Format: s.Format(), Offset: -1, Length: -1, Index: index}
	if folder != nil {
		p.Folder = folder.Path()
	}
	p.Recovery = s.recovery
	shared := &tree{s: s, walk: w, gone: gone, node: n.NID, format: p, left: s.limits.MaxEmbeddedMessages,
		budget: budget{s.limits.MaxMessageBytes},
		most:   scaled(s.limits.MaxExpandedBytes, 64<<20, s.times(), s.f.Size())}
	own := &part{}
	m, err := shared.message(n.Data, n.Sub, n.NID, p, nil, own)
	if err != nil {
		return nil, err
	}
	if m == nil {
		if !shared.over {
			return nil, nil
		}
		var props []mapi.Property
		if row != nil {
			if props, err = row(); err != nil {
				return nil, err
			}
		}
		m = mapi.NewMessage(mapi.WithMaxDefects(s.limits.MaxDefects), mapi.WithProperties(mapi.NewBag(props...)),
			mapi.WithProvenance(p))
		m.AddDefect(defect(DefectLimitReached))
	}
	file := s.f
	return &Message{Message: m, ID: n.NID, Associated: n.NID.Type() == ndb.NIDTypeAssocMessage, Folder: folder,
		failed: func() (bool, error) {
			if err := shared.stale(); err != nil {
				return false, err
			}
			// The properties are read again for this, too.
			if shared.gone != nil {
				if _, ok, err := file.Block(n.Data); err != nil || !ok {
					if err == nil {
						err = fmt.Errorf("%w: %#x has been changed", ErrStale, uint32(n.NID))
					}
					return false, err
				}
			}
			return ndbhook.ChecksumFailed(file, uint64(n.Data), uint64(n.Sub))
		}}, nil
}

// times is how many times its length a store's content is taken to be at most,
// compressed blocks holding more than they take.
func (s *Store) times() int64 {
	if s.f.Header().Layout == ndb.Unicode4K {
		return 32
	}
	return 4
}

// tree is what a message of a folder and the messages embedded in it share.
type tree struct {
	s *Store
	// gone, of a message of an editor, reports that the file no longer holds
	// it.
	gone func() error
	// walk is what the message counts towards besides its own limits.
	walk   *walk
	node   ndb.NID
	format item.Provenance
	// left is the number of embedded messages that may still be read.
	left int
	// budget is the memory left for properties.
	budget budget
	// loaded is what has been loaded so far, most the bound on its bytes.
	loaded spent
	most   int64
	// over reports that the message itself did not fit.
	over bool
}

// stale reports that nothing more of the tree can be read.
func (t *tree) stale() error {
	if t.gone == nil {
		return nil
	}
	return t.gone()
}

// keep returns a value read from the file when asked for, so that asking once
// it is gone says so.
func (t *tree) keep(c item.Content) item.Content {
	if t.gone == nil {
		return c
	}
	return held{c, t.gone}
}

// held is a value of an editor's message that is still in the file.
type held struct {
	item.Content
	gone func() error
}

// Stale reports that the value can no longer be read.
func (h held) Stale() error { return h.gone() }

func (h held) Incomplete() bool { return item.Incomplete(h.Content) }

func (h held) Size() (int64, error) {
	if err := h.gone(); err != nil {
		return 0, err
	}
	return h.Content.Size()
}

func (h held) Open() (io.ReadCloser, error) {
	if err := h.gone(); err != nil {
		return nil, err
	}
	r, err := h.Content.Open()
	if err != nil {
		return nil, err
	}
	return heldReader{r, h.gone}, nil
}

// heldReader says why a value stopped being readable while it was read.
type heldReader struct {
	io.ReadCloser
	gone func() error
}

func (r heldReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		if stale := r.gone(); stale != nil {
			err = stale
		}
	}
	return n, err
}

// part is one message of a tree, which says itself what was found wrong in
// reading it, so that whatever is made from it reports the loss.
type part struct {
	m   *mapi.Message
	cut bool
	// said holds each code once; those found before there was a message to
	// say them wait here.
	said []item.Code
}

func (p *part) say(c item.Code) {
	p.cut = p.cut || c == DefectLimitReached
	if slices.Contains(p.said, c) {
		return
	}
	p.said = append(p.said, c)
	if p.m != nil {
		p.m.AddDefect(defect(c))
	}
}

// built gives the part its message.
func (p *part) built(m *mapi.Message) {
	p.m = m
	for _, c := range p.said {
		m.AddDefect(defect(c))
	}
}

// limit records that something of the message p, found at sub, was left out.
func (t *tree) limit(p *part, sub ndb.NID) {
	t.s.log.add(defect(DefectLimitReached), t.node, sub)
	p.say(DefectLimitReached)
}

// load counts bytes and objects about to be loaded. It is false, and nothing
// is counted, when the message or the store has no room for them.
func (t *tree) load(bytes, objects int64) bool {
	total := spent{bytes: t.loaded.bytes + bytes + objects*objectCost, objects: t.loaded.objects + objects}
	if total.bytes > t.most || !t.walk.take(t.node, total) {
		return false
	}
	t.loaded = total
	return true
}

// message reads one message. sub is the subnode it is found under, for
// defects, and above the data of the messages that hold it.
func (t *tree) message(data, subnodes ndb.BID, sub ndb.NID, p item.Provenance, above []ndb.BID, own *part) (*mapi.Message, error) {
	if sub == t.node {
		sub = 0
	}
	r, err := t.s.open(data, subnodes, t.node, sub)
	if err != nil {
		return nil, err
	}
	r.part = own
	if !r.load(t) {
		t.over = t.over || sub == 0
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
	var m *mapi.Message
	m = mapi.NewMessage(
		mapi.WithMaxDefects(t.s.limits.MaxDefects),
		mapi.WithProperties(mapi.NewBag(props...)),
		mapi.WithProvenance(p),
		mapi.WithStaleCheck(t.gone),
		mapi.WithRecipients(func() ([]*mapi.Recipient, error) {
			if err := t.stale(); err != nil {
				return nil, err
			}
			// A message has a recipient table (MS-PST section 2.4.5.3). One that
			// is not there is lost if the message names recipients, or if its
			// subnodes do not all read.
			if _, ok := entries.Find(nidRecipientTable); !ok {
				whole, err := ndbhook.SubnodesWhole(t.s.f, uint64(subnodes))
				if err != nil {
					return nil, err
				}
				if !whole || namesRecipients(m) {
					own.say(mapi.DefectRecipientsIncomplete)
				}
			}
			return t.recipients(entries, sub, own)
		}),
		mapi.WithAttachments(func() ([]*mapi.Attachment, error) {
			if err := t.stale(); err != nil {
				return nil, err
			}
			return t.attachments(entries, sub, above, own)
		}),
	)
	own.built(m)
	if _, ok := entries.Find(nidAttachmentTable); !ok && slices.ContainsFunc(entries, isAttachment) {
		r.report(DefectAmbiguousAttachmentTableMissing)
	}
	r.done()
	return m, nil
}

// namesRecipients reports that a display list of the message holds a name.
func namesRecipients(m *mapi.Message) bool {
	for _, id := range []mapi.ID{mapi.PidTagDisplayTo, mapi.PidTagDisplayCc, mapi.PidTagDisplayBcc} {
		if s, ok := m.String(id); ok && s != "" {
			return true
		}
	}
	return false
}

func isAttachment(e ndb.Subnode) bool { return e.NID.Type() == ndb.NIDTypeAttachment }

// recipients reads the recipient table. A message without one has none.
func (t *tree) recipients(entries ndb.Subnodes, sub ndb.NID, own *part) (out []*mapi.Recipient, err error) {
	e, ok := entries.Find(nidRecipientTable)
	if !ok {
		return nil, nil
	}
	if _, spent := t.walk.spentFor(t.node); spent {
		t.limit(own, sub<<16^nidRecipientTable)
		own.say(mapi.DefectRecipientsIncomplete)
		return nil, nil
	}
	r, err := t.s.open(e.Data, e.Sub, t.node, sub<<16^e.NID)
	if err != nil {
		return nil, err
	}
	r.part = own
	if !r.load(t) {
		own.say(mapi.DefectRecipientsIncomplete)
		return nil, nil
	}
	tc, err := r.table()
	if tc == nil || err != nil {
		own.say(mapi.DefectRecipientsIncomplete)
		return nil, err
	}
	defer r.done()
	skipped := false
	defer func() {
		// Only a row matrix kept in a subnode of the table can lose its end
		// without the heap saying so.
		if e.Sub != 0 && beyondMatrix(tc, t.s.maxRows()) {
			skipped = true
		}
		if skipped || r.faults > 0 || tableDamaged(r.h) {
			own.say(mapi.DefectRecipientsIncomplete)
		}
	}()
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
			skipped = true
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

// tableLoss are the defects of a table's heap by which rows or cells are not
// there.
var tableLoss = []item.Code{
	ltp.DefectHeapUnreadable, ltp.DefectHeapBadHeader, ltp.DefectHeapBadSignature, ltp.DefectHeapPageMapInvalid,
	ltp.DefectHeapBlockMissing, ltp.DefectHIDInvalid, ltp.DefectSubnodeMissing, ltp.DefectSubnodesUnreadable,
	ltp.DefectValueUnreadable, ltp.DefectBTHBadHeader, ltp.DefectBTHTooDeep, ltp.DefectBTHNodeSize,
	ltp.DefectBTHTooManyNodes, ltp.DefectTCBadInfo, ltp.DefectTCBadLayout, ltp.DefectTCRowOutOfRange,
}

// beyondMatrix walks the row index, which reports an entry that points beyond
// the rows.
func beyondMatrix(tc *ltp.TableContext, most int64) bool {
	n := int64(0)
	for _, err := range tc.Index() {
		if err != nil {
			return true
		}
		if n++; n > most {
			break
		}
	}
	return false
}

// tableDamaged reports that a table read from h lacks something.
func tableDamaged(h *ltp.Heap) bool {
	return slices.ContainsFunc(h.Defects(), func(d item.Defect) bool { return slices.Contains(tableLoss, d.Code) })
}
