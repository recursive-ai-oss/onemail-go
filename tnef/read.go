package tnef

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"strings"
	"time"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

const (
	version = 0x00010000
	// The interface identifiers that open an object value.
	iidMessage = "\x07\x03\x02\x00\x00\x00\x00\x00\xc0\x00\x00\x00\x00\x00\x00\x46"
)

var (
	// The attachment tag of an OLE object and the MacBinary encoding
	// (MS-OXTNEF section 2.3.3.9).
	tagOLE    = []byte{0x2A, 0x86, 0x48, 0x86, 0xF7, 0x14, 0x03, 0x0A, 0x03, 0x02, 0x01}
	macBinary = []byte{0x2A, 0x86, 0x48, 0x86, 0xF7, 0x14, 0x03, 0x0B, 0x01}
)

// The message classes of old writers (MS-OXTNEF section 2.3.3.4).
var legacyClasses = map[string]string{
	"IPM.Microsoft Mail.Note":         "IPM.Note",
	"IPM.Microsoft Mail.Read Receipt": "Report.IPM.Note.IPNRN",
	"IPM.Microsoft Mail.Non-Delivery": "Report.IPM.Note.NDR",
	"IPM.Microsoft Schedule.MtgRespP": "IPM.Schedule.Meeting.Resp.Pos",
	"IPM.Microsoft Schedule.MtgRespN": "IPM.Schedule.Meeting.Resp.Neg",
	"IPM.Microsoft Schedule.MtgRespA": "IPM.Schedule.Meeting.Resp.Tent",
	"IPM.Microsoft Schedule.MtgReq":   "IPM.Schedule.Meeting.Request",
	"IPM.Microsoft Schedule.MtgCncl":  "IPM.Schedule.Meeting.Canceled",
}

var messageAttributes = map[AttributeID]bool{
	AttTnefVersion: true, AttOemCodepage: true, AttMessageClass: true, AttOriginalMessageClass: true,
	AttFrom: true, AttSubject: true, AttDateSent: true, AttDateRecd: true, AttMessageStatus: true,
	AttMessageID: true, AttBody: true, AttPriority: true, AttDateModified: true, AttMsgProps: true,
	AttRecipTable: true, AttOwner: true, AttSentFor: true, AttDelegate: true, AttDateStart: true,
	AttDateEnd: true, AttAidOwner: true, AttRequestRes: true,
}

var attachmentAttributes = map[AttributeID]bool{
	AttAttachRendData: true, AttAttachData: true, AttAttachTitle: true, AttAttachMetaFile: true,
	AttAttachCreateDate: true, AttAttachModifyDate: true, AttAttachTransportName: true, AttAttachment: true,
}

// group is the attributes of a message or of one attachment: the last of each
// ID, in the order the IDs first appear. Only known IDs are added, so there are
// few enough to search one by one.
type group struct {
	offset int64
	attrs  []Attribute
}

func (g *group) add(a Attribute) (duplicate bool) {
	if old := g.find(a.ID); old != nil {
		*old = a
		return true
	}
	if g.attrs == nil {
		g.attrs = make([]Attribute, 0, 8)
	}
	g.attrs = append(g.attrs, a)
	return false
}

// find returns the attribute of the ID, or nil.
func (g *group) find(id AttributeID) *Attribute {
	for i := range g.attrs {
		if g.attrs[i].ID == id {
			return &g.attrs[i]
		}
	}
	return nil
}

func (g *group) get(id AttributeID) (Attribute, bool) {
	if a := g.find(id); a != nil {
		return *a, true
	}
	return Attribute{}, false
}

// job is one stream still to be turned into a message.
type job struct {
	doc   *Document
	m     *mapi.Message
	depth int
}

type reader struct {
	cfg   *config
	f     *File
	queue []job
}

func provenance(off, length int64) mapi.Option {
	return mapi.WithProvenance(item.Provenance{Format: item.FormatTNEF, Offset: off, Length: length, Index: -1})
}

func read(src source, size int64, cfg *config) (*File, error) {
	doc, err := readDocument(src, 0, size, cfg)
	if err != nil {
		return nil, err
	}
	f := &File{doc: doc, message: mapi.NewMessage(provenance(0, size), mapi.WithMaxDefects(cfg.limits.MaxDefects)),
		defects: defects{max: cfg.limits.MaxDefects}, offsets: map[*mapi.Attachment]int64{}}
	r := &reader{cfg: cfg, f: f, queue: []job{{doc: doc, m: f.message}}}
	// Embedded messages join the queue, so that nesting costs no stack.
	for i := 0; i < len(r.queue); i++ {
		j := r.queue[i]
		r.queue[i] = job{}
		from := len(f.defects.list)
		if err := r.message(j); err != nil {
			return nil, err
		}
		if found := f.defects.list[from:]; len(found) > 0 {
			j.m.AddDefect(item.Defect{Family: mapi.Family, Code: mapi.DefectLowerLayerDefect, Offset: found[0].Offset})
			for _, d := range found {
				j.m.AddDefect(d)
			}
		}
	}
	return f, nil
}

func (r *reader) message(j job) error {
	doc, m := j.doc, j.m
	defects := &r.f.defects
	for _, d := range doc.defects.list {
		defects.add(d.Code, d.Offset)
	}
	defects.dropped += doc.defects.dropped

	var top group
	var groups []*group
	full := false
	for _, a := range doc.attributes {
		at := doc.base + a.Offset
		var into *group
		switch a.Level {
		case LevelMessage:
			if !messageAttributes[a.ID] {
				defects.add(DefectUnknownAttribute, at)
				continue
			}
			into = &top
		case LevelAttachment:
			if !attachmentAttributes[a.ID] {
				defects.add(DefectUnknownAttribute, at)
				continue
			}
			if a.ID == AttAttachRendData || len(groups) == 0 {
				if a.ID != AttAttachRendData {
					defects.add(DefectNoRendData, at)
				}
				if full = len(groups) >= r.cfg.limits.MaxAttachments; full {
					defects.add(DefectLimitReached, at)
				} else {
					groups = append(groups, &group{offset: at})
				}
			}
			if full {
				continue
			}
			into = groups[len(groups)-1]
		default:
			continue
		}
		if into.add(a) {
			defects.add(DefectAmbiguousDuplicateAttribute, at)
		}
	}

	if len(doc.attributes) == 0 || doc.attributes[0].ID != AttTnefVersion {
		defects.add(DefectUnexpectedVersion, doc.base+headerLen)
	} else if data, err := readAll(doc.attributes[0].Data); err != nil {
		return err
	} else if len(data) != 4 || binary.LittleEndian.Uint32(data) != version {
		defects.add(DefectUnexpectedVersion, doc.base+headerLen)
	}

	oem := 0
	if a, ok := top.get(AttOemCodepage); ok {
		data, err := readAll(a.Data)
		if err != nil {
			return err
		}
		if len(data) >= 4 {
			oem = int(binary.LittleEndian.Uint32(data))
		}
	}
	if oem == 0 {
		defects.add(DefectMissingCodePage, -1)
	} else if _, ok := charset.CodePage(oem); !ok {
		defects.add(DefectUnsupportedCodePage, doc.base+top.offsetOf(AttOemCodepage))
	}
	page := oem
	if j.depth == 0 {
		r.f.codePage = oem
		if r.cfg.codePage > 0 {
			page = r.cfg.codePage
		}
	}
	m.SetCodePage(page)

	properties, err := r.lists(doc, top, AttMsgProps)
	if err != nil {
		return err
	}
	encapsulated := mapi.NewBag(properties.props...)
	if n, ok := encapsulated.Get(mapi.PidTagMessageCodepage); ok && oem > 0 {
		if v, ok := n.Int32(); ok && int(v) != oem {
			defects.add(DefectAmbiguousCodePage, doc.base+top.offsetOf(AttMsgProps))
		}
	}
	var legacy mapi.Bag
	for _, a := range top.attrs {
		if err := r.messageAttribute(doc, m, a, &legacy, encapsulated); err != nil {
			return err
		}
	}
	if err := r.merge(doc, &m.Object, &legacy, properties.props, top.offsetOf(AttMsgProps)); err != nil {
		return err
	}
	if err := r.recipients(doc, m, top, page); err != nil {
		return err
	}
	if _, ok := top.get(AttRecipTable); !ok && len(groups) == 0 {
		lost, err := tableMayBeLost(doc)
		if err != nil {
			return err
		}
		if lost {
			incomplete(m, doc.base)
		}
	}
	for _, g := range groups {
		if err := r.attachment(j, g, page); err != nil {
			return err
		}
	}
	return nil
}

// offsetOf is the position of the attribute of the ID, 0 when there is none.
func (g *group) offsetOf(id AttributeID) int64 {
	a, _ := g.get(id)
	return a.Offset
}

// cursor returns a cursor over the data of an attribute.
func (r *reader) cursor(doc *Document, a Attribute) (*cursor, error) {
	n, err := a.Data.Size()
	off := doc.base + a.Offset + attrHeader
	return &cursor{src: doc.src, pos: off, end: off + n}, err
}

func (r *reader) properties() propertyReader {
	return propertyReader{cfg: r.cfg, defects: &r.f.defects}
}

// lists decodes the property list that is the data of an attribute.
func (r *reader) lists(doc *Document, g group, id AttributeID) (list, error) {
	a, ok := g.get(id)
	if !ok {
		return list{}, nil
	}
	c, err := r.cursor(doc, a)
	if err != nil {
		return list{}, err
	}
	p := r.properties()
	l, _ := p.read(c)
	return l, c.err
}

func (r *reader) recipients(doc *Document, m *mapi.Message, top group, page int) error {
	a, ok := top.get(AttRecipTable)
	if !ok {
		return nil
	}
	// Set when a row is not read, or not read to its end.
	lost := false
	defer func() {
		if lost {
			incomplete(m, doc.base+a.Offset)
		}
	}()
	c, err := r.cursor(doc, a)
	if err != nil {
		return err
	}
	at := doc.base + a.Offset
	rows, ok := c.u32()
	if !ok {
		lost = true
		r.f.defects.add(DefectTruncatedProperties, at)
		return c.err
	}
	p := r.properties()
	for i := uint32(0); i < rows; i++ {
		if int64(i) >= int64(r.cfg.limits.MaxRecipients) {
			lost = true
			r.f.defects.add(DefectLimitReached, at)
			break
		}
		// A row needs four bytes, so a false count ends here.
		if c.end-c.pos < 4 {
			lost = true
			r.f.defects.add(DefectTruncatedProperties, at)
			break
		}
		l, ok := p.read(c)
		recipient := mapi.NewRecipient(l.props...)
		recipient.SetCodePage(page)
		m.AddRecipient(recipient)
		if err := r.checkRTF(&recipient.Object, at); err != nil {
			return err
		}
		if !ok {
			lost = true
			break
		}
	}
	// Rows beyond the count the table gives are not read.
	if !lost && c.end-c.pos >= 4 {
		lost = true
		r.f.defects.add(DefectValueCount, at)
	}
	return c.err
}

// incomplete records on m that not all its recipients were read.
func incomplete(m *mapi.Message, at int64) {
	m.AddDefect(item.Defect{Family: Family, Code: mapi.DefectRecipientsIncomplete, Offset: at})
}

// tableMayBeLost reports that a stream without a recipient table ended before
// its message attributes did, so that the table may have been among the rest.
func tableMayBeLost(doc *Document) (bool, error) {
	if n := len(doc.attributes); n > 0 {
		switch last := doc.attributes[n-1]; {
		case last.Level == LevelAttachment:
			return false, nil
		case last.Truncated:
			return true, nil
		}
	}
	for _, d := range doc.defects.list {
		if d.Code == DefectLimitReached {
			return true, nil
		}
	}
	if doc.trailing == 0 {
		return false, nil
	}
	// Only the start of a message attribute counts: a stream may be followed
	// by a line break a transport added.
	first, err := doc.src.read(doc.base+doc.size-doc.trailing, 1)
	return err == nil && Level(first[0]) == LevelMessage, err
}

// terminated returns a string attribute without its terminator.
func (r *reader) terminated(data []byte, at int64) []byte {
	if len(data) == 0 || data[len(data)-1] != 0 {
		r.f.defects.add(DefectUnterminatedString, at)
	}
	return bytes.TrimRight(data, "\x00")
}

func narrow(id mapi.ID, raw []byte) mapi.Property {
	return mapi.NewProperty(id, mapi.TypeString8, raw)
}

// date reads a date time record (MS-OXTNEF section 2.1.3.3.4). The record has
// no zone; it is taken as UTC.
func (r *reader) date(data []byte, at int64) (time.Time, bool) {
	if len(data) != 14 {
		r.f.defects.add(DefectMalformedAttribute, at)
		return time.Time{}, false
	}
	var v [6]int
	for i := range v {
		v[i] = int(binary.LittleEndian.Uint16(data[2*i:]))
	}
	t := time.Date(v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], 0, time.UTC)
	if v[0] < 1601 || v[0] > 9999 || t.Year() != v[0] || int(t.Month()) != v[1] || t.Day() != v[2] ||
		t.Hour() != v[3] || t.Minute() != v[4] || t.Second() != v[5] {
		r.f.defects.add(DefectInvalidDate, at)
		return time.Time{}, false
	}
	return t, true
}

func (r *reader) class(data []byte, at int64) []byte {
	name := string(r.terminated(data, at))
	old := strings.TrimPrefix(name, "Microsoft Mail v3.0 ")
	if rest, ok := strings.CutPrefix(old, "IPM.Microsoft.Mail."); ok {
		old = "IPM.Microsoft Mail." + rest
	}
	if now, ok := legacyClasses[old]; ok {
		r.f.defects.add(DefectAmbiguousMessageClass, at)
		return []byte(now)
	}
	return []byte(name)
}

// address is a group of the properties that name a person (MS-OXTNEF section
// 2.1.3.1.1).
type address struct{ name, kind, email, entry mapi.ID }

var (
	sender = address{mapi.PidTagSenderName, mapi.PidTagSenderAddressType,
		mapi.PidTagSenderEmailAddress, mapi.PidTagSenderEntryId}
	sentRepresenting = address{mapi.PidTagSentRepresentingName, mapi.PidTagSentRepresentingAddressType,
		mapi.PidTagSentRepresentingEmailAddress, mapi.PidTagSentRepresentingEntryId}
	receivedRepresenting = address{mapi.PidTagReceivedRepresentingName, mapi.PidTagReceivedRepresentingAddressType,
		mapi.PidTagReceivedRepresentingEmailAddress, mapi.PidTagReceivedRepresentingEntryId}
)

// set adds the group's properties for a name and a "type:address" pair. The
// entry ID is only made when the stream holds none of the group itself, which
// could describe someone else.
func (to address) set(m *mapi.Message, legacy *mapi.Bag, encapsulated mapi.Bag, name, email []byte) {
	name, email = bytes.TrimRight(name, "\x00"), bytes.TrimRight(email, "\x00")
	kind, addr, ok := bytes.Cut(email, []byte(":"))
	if !ok {
		kind, addr = nil, email
	}
	legacy.Set(narrow(to.name, name))
	legacy.Set(narrow(to.kind, kind))
	legacy.Set(narrow(to.email, addr))
	for _, id := range []mapi.ID{to.name, to.kind, to.email} {
		if _, ok := encapsulated.Get(id); ok {
			return
		}
	}
	text := func(b []byte) string {
		s, _ := m.Encoding().Decode(b)
		return s
	}
	o := mapi.OneOff{Name: text(name), AddressType: text(kind), Address: text(addr)}
	legacy.Set(mapi.Binary(to.entry, o.EntryID()))
}

// counted splits the next string, preceded by its length, off data.
func counted(data []byte) (s, rest []byte, ok bool) {
	if len(data) < 2 {
		return nil, nil, false
	}
	n := int(binary.LittleEndian.Uint16(data))
	if n > len(data)-2 {
		return nil, nil, false
	}
	return data[2 : 2+n], data[2+n:], true
}

// messageAttribute adds the properties a message attribute stands for.
func (r *reader) messageAttribute(doc *Document, m *mapi.Message, a Attribute, legacy *mapi.Bag, encapsulated mapi.Bag) error {
	switch a.ID {
	case AttTnefVersion, AttOemCodepage, AttMsgProps, AttRecipTable:
		return nil
	}
	data, err := readAll(a.Data)
	if err != nil {
		return err
	}
	at := doc.base + a.Offset
	malformed := func() { r.f.defects.add(DefectMalformedAttribute, at) }
	date := func(id mapi.ID) {
		if t, ok := r.date(data, at); ok {
			legacy.Set(mapi.Time(id, t))
		}
	}
	switch a.ID {
	case AttMessageClass:
		legacy.Set(narrow(mapi.PidTagMessageClass, r.class(data, at)))
	case AttOriginalMessageClass:
		legacy.Set(narrow(mapi.PidTagOriginalMessageClass, r.class(data, at)))
	case AttSubject:
		legacy.Set(narrow(mapi.PidTagSubject, r.terminated(data, at)))
	case AttBody:
		legacy.Set(narrow(mapi.PidTagBody, r.terminated(data, at)))
	case AttDateSent:
		date(mapi.PidTagClientSubmitTime)
	case AttDateRecd:
		date(mapi.PidTagMessageDeliveryTime)
	case AttDateModified:
		date(mapi.PidTagLastModificationTime)
	case AttDateStart:
		date(mapi.PidTagStartDate)
	case AttDateEnd:
		date(mapi.PidTagEndDate)
	case AttMessageID:
		key, err := hex.DecodeString(string(bytes.TrimRight(data, "\x00")))
		if err != nil {
			malformed()
			return nil
		}
		legacy.Set(mapi.Binary(mapi.PidTagSearchKey, key))
	case AttPriority:
		if len(data) < 2 || binary.LittleEndian.Uint16(data) < 1 || binary.LittleEndian.Uint16(data) > 3 {
			malformed()
			return nil
		}
		// 3 is low (0), 2 normal (1), 1 high (2).
		legacy.Set(mapi.Int32(mapi.PidTagImportance, 3-int32(binary.LittleEndian.Uint16(data))))
	case AttMessageStatus:
		if len(data) == 0 || len(data) > 4 {
			malformed()
			return nil
		}
		legacy.Set(mapi.Int32(mapi.PidTagMessageFlags, flagsOfStatus(data[0])))
	case AttAidOwner:
		if len(data) != 4 {
			malformed()
			return nil
		}
		legacy.Set(mapi.Int32(mapi.PidTagOwnerAppointmentId, int32(binary.LittleEndian.Uint32(data))))
	case AttRequestRes:
		if len(data) == 0 {
			malformed()
			return nil
		}
		legacy.Set(mapi.Bool(mapi.PidTagResponseRequested, data[0] != 0))
	case AttDelegate:
		legacy.Set(mapi.Binary(mapi.PidTagReceivedRepresentingEntryId, data))
	case AttFrom:
		// A TRP structure: type, total length, the two string lengths.
		if len(data) < 8 || binary.LittleEndian.Uint16(data) != 4 {
			malformed()
			return nil
		}
		n, e := int(binary.LittleEndian.Uint16(data[4:])), int(binary.LittleEndian.Uint16(data[6:]))
		if 8+n+e > len(data) {
			malformed()
			return nil
		}
		sender.set(m, legacy, encapsulated, data[8:8+n], data[8+n:8+n+e])
	case AttOwner, AttSentFor:
		name, rest, ok := counted(data)
		email, _, ok2 := counted(rest)
		if !ok || !ok2 {
			malformed()
			return nil
		}
		group := sentRepresenting
		if a.ID == AttOwner {
			class := r.messageClass(doc, m, encapsulated)
			switch {
			case strings.HasPrefix(class, "IPM.Schedule.Meeting.Resp"):
				group = receivedRepresenting
			case class != "IPM.Schedule.Meeting.Request" && class != "IPM.Schedule.Meeting.Canceled":
				r.f.defects.add(DefectAmbiguousOwner, at)
			}
		}
		group.set(m, legacy, encapsulated, name, email)
	}
	return nil
}

// messageClass is the class that decides what attOwner means.
func (r *reader) messageClass(doc *Document, m *mapi.Message, encapsulated mapi.Bag) string {
	if p, ok := encapsulated.Get(mapi.PidTagMessageClass); ok {
		s, _ := m.Text(p, 0)
		return s
	}
	for i := len(doc.attributes) - 1; i >= 0; i-- {
		if a := doc.attributes[i]; a.ID == AttMessageClass && a.Level == LevelMessage {
			data, err := readAll(a.Data)
			if err != nil {
				return ""
			}
			name := string(bytes.TrimRight(data, "\x00"))
			name = strings.TrimPrefix(name, "Microsoft Mail v3.0 ")
			if now, ok := legacyClasses[name]; ok {
				return now
			}
			return name
		}
	}
	return ""
}

// flagsOfStatus maps attMessageStatus to PidTagMessageFlags (MS-OXTNEF section
// 2.1.3.3.8). The modified bit has the opposite sense of the unmodified flag.
func flagsOfStatus(s byte) (flags int32) {
	for _, m := range statusBits {
		if s&m.status != 0 {
			flags |= m.flag
		}
	}
	if s&statusModified == 0 {
		flags |= flagUnmodified
	}
	return flags
}

const (
	statusModified = 0x01
	flagUnmodified = 0x02
	statusFlagMask = 0x1F // the flags attMessageStatus speaks of
)

var statusBits = []struct {
	status byte
	flag   int32
}{{0x20, 0x01}, {0x04, 0x04}, {0x02, 0x08}, {0x80, 0x10}}

// merge fills the object with the properties from attributes that the
// encapsulated list does not have, followed by that list.
func (r *reader) merge(doc *Document, o *mapi.Object, legacy *mapi.Bag, props []mapi.Property, at int64) error {
	encapsulated := mapi.NewBag(props...)
	if n := legacy.Len() + len(props); n > 0 && o.Props.Len() == 0 {
		// Room for all of them, made once.
		o.Props = mapi.NewBag(make([]mapi.Property, 0, n)...)
	}
	for p := range legacy.All() {
		q, ok := encapsulated.Get(p.Key())
		if !ok {
			o.Props.Add(p)
			continue
		}
		same, err := agree(o, p, q)
		if err != nil {
			return err
		}
		if !same {
			r.f.defects.add(DefectAmbiguousLegacyConflict, doc.base+at)
		}
	}
	o.Props.Add(props...)
	return r.checkRTF(o, doc.base+at)
}

// agree reports whether an attribute's property says what the encapsulated one
// does, as closely as the attribute can.
func agree(o *mapi.Object, legacy, q mapi.Property) (bool, error) {
	switch {
	case legacy.Type() == mapi.TypeString8 && q.Type().IsString():
		a, ok := o.Text(legacy, 0)
		b, ok2 := o.Text(q, 0)
		return ok && ok2 && a == b, nil
	case legacy.Type() == mapi.TypeTime:
		a, _ := legacy.FileTime()
		b, ok := q.FileTime()
		return ok && a/1e7 == b/1e7, nil
	case legacy.ID() == mapi.PidTagMessageFlags:
		a, _ := legacy.Int32()
		b, ok := q.Int32()
		return ok && a&statusFlagMask == b&statusFlagMask, nil
	}
	a, err := legacy.Bytes()
	if err != nil {
		return false, err
	}
	b, err := q.Bytes()
	return bytes.Equal(a, b), err
}

// checkRTF reports compressed RTF that announces too much (MS-OXRTFCP section
// 2.1.3.1.1: the second field is the decompressed size).
func (r *reader) checkRTF(o *mapi.Object, at int64) error {
	p, ok := o.Props.Get(mapi.PidTagRtfCompressed)
	if !ok || p.Type() != mapi.TypeBinary {
		return nil
	}
	c, err := p.Value(0).Open()
	if err != nil {
		return err
	}
	defer c.Close()
	var head [8]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil
		}
		return err
	}
	if int64(binary.LittleEndian.Uint32(head[4:])) > r.cfg.limits.MaxRTFBytes {
		r.f.defects.add(DefectRTFTooLarge, at)
	}
	return nil
}

func (r *reader) attachment(j job, g *group, page int) error {
	doc := j.doc
	a := mapi.NewAttachment()
	a.SetCodePage(page)
	properties, err := r.lists(doc, *g, AttAttachment)
	if err != nil {
		return err
	}
	encapsulated := mapi.NewBag(properties.props...)
	method := mapi.AttachNone
	if p, ok := encapsulated.Get(mapi.PidTagAttachMethod); ok {
		v, _ := p.Int32()
		method = mapi.AttachMethod(v)
	}
	var legacy mapi.Bag
	ole, hasData := false, false
	for _, attr := range g.attrs {
		id := attr.ID
		at := doc.base + attr.Offset
		switch id {
		case AttAttachment:
			continue
		case AttAttachData:
			hasData = true
			if _, ok := encapsulated.Get(mapi.PidTagAttachDataBinary); ok &&
				(method == mapi.AttachEmbeddedMessage || method == mapi.AttachOLE) {
				r.f.defects.add(DefectAmbiguousAttachData, at)
				continue
			}
			p, err := r.binary(mapi.PidTagAttachDataBinary, attr)
			if err != nil {
				return err
			}
			legacy.Set(p)
			continue
		case AttAttachMetaFile:
			p, err := r.binary(mapi.PidTagAttachRendering, attr)
			if err != nil {
				return err
			}
			legacy.Set(p)
			continue
		}
		data, err := readAll(attr.Data)
		if err != nil {
			return err
		}
		switch id {
		case AttAttachRendData:
			if len(data) != 14 {
				r.f.defects.add(DefectMalformedAttribute, at)
				continue
			}
			ole = binary.LittleEndian.Uint16(data) == 2
			if position := int32(binary.LittleEndian.Uint32(data[2:])); position != -1 {
				legacy.Set(mapi.Int32(mapi.PidTagRenderingPosition, position))
			}
			if ole {
				legacy.Set(mapi.Binary(mapi.PidTagAttachTag, tagOLE))
			}
			if binary.LittleEndian.Uint32(data[10:])&1 != 0 {
				legacy.Set(mapi.Binary(mapi.PidTagAttachEncoding, macBinary))
			}
		case AttAttachTitle:
			title := narrow(mapi.PidTagAttachLongFilename, r.terminated(data, at))
			// Writers fall back on the short name (MS-OXTNEF section 2.2.3.9).
			if _, ok := encapsulated.Get(mapi.PidTagAttachLongFilename); !ok {
				if short, ok := encapsulated.Get(mapi.PidTagAttachFilename); ok {
					same, err := agree(&a.Object, title, short)
					if err != nil {
						return err
					}
					if same {
						continue
					}
				}
			}
			legacy.Set(title)
		case AttAttachCreateDate:
			if t, ok := r.date(data, at); ok {
				legacy.Set(mapi.Time(mapi.PidTagCreationTime, t))
			}
		case AttAttachModifyDate:
			if t, ok := r.date(data, at); ok {
				legacy.Set(mapi.Time(mapi.PidTagLastModificationTime, t))
			}
		case AttAttachTransportName:
			legacy.Set(narrow(mapi.PidTagAttachTransportName, r.terminated(data, at)))
		}
	}
	if _, ok := encapsulated.Get(mapi.PidTagAttachMethod); !ok {
		switch {
		case ole:
			legacy.Set(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachOLE)))
		case hasData:
			legacy.Set(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)))
		}
	}
	if err := r.merge(doc, &a.Object, &legacy, properties.props, g.offsetOf(AttAttachment)); err != nil {
		return err
	}
	j.m.AddAttachment(a)
	r.f.offsets[a] = g.offset
	return r.embedded(j, a, properties)
}

// binary makes a property of an attribute's data, leaving long data of a
// ReaderAt where it is.
func (r *reader) binary(id mapi.ID, a Attribute) (mapi.Property, error) {
	n, err := a.Data.Size()
	if err != nil {
		return mapi.Property{}, err
	}
	if a.Truncated {
		return mapi.NewLazyProperty(id, mapi.TypeBinary, cutShort{a.Data}), nil
	}
	if _, ok := a.Data.(section); ok && n > r.cfg.limits.MaxEagerBytes {
		return mapi.NewLazyProperty(id, mapi.TypeBinary, a.Data), nil
	}
	data, err := readAll(a.Data)
	return mapi.Binary(id, data), err
}

// cutShort is the data of an attribute the stream ends inside.
type cutShort struct{ item.Content }

// Incomplete reports that the rest of the data is not there.
func (cutShort) Incomplete() bool { return true }

// embedded queues the message an attachment holds, if it holds one.
func (r *reader) embedded(j job, a *mapi.Attachment, l list) error {
	object, found := span{}, false
	for i, p := range l.props {
		if p.Name == nil && p.ID() == mapi.PidTagAttachDataObject && p.Type() == mapi.TypeObject {
			object, found = l.objects[i]
		}
	}
	src := j.doc.src
	if !found || object.n < int64(len(iidMessage)) {
		return nil
	}
	iid, err := src.read(object.off, int64(len(iidMessage)))
	if err != nil || string(iid) != iidMessage {
		return err
	}
	at := r.f.offsets[a]
	if j.depth >= r.cfg.limits.MaxDepth {
		r.f.defects.add(DefectEmbeddingTooDeep, at)
		return nil
	}
	off, n := object.off+int64(len(iidMessage)), object.n-int64(len(iidMessage))
	doc, err := readDocument(src, off, n, r.cfg)
	if err == ErrFormat {
		r.f.defects.add(DefectInvalidEmbedded, at)
		return nil
	}
	if err != nil {
		return err
	}
	child := mapi.NewMessage(provenance(off, n), mapi.WithMaxDefects(r.cfg.limits.MaxDefects))
	a.SetMessage(child)
	a.Props.Delete(mapi.PidTagAttachDataObject)
	r.queue = append(r.queue, job{doc: doc, m: child, depth: j.depth + 1})
	return nil
}
