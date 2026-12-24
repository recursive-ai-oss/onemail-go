package msg

import (
	"cmp"
	"encoding/binary"
	"maps"
	"slices"
	"strings"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// decoder is what one file's objects share while they are read.
type decoder struct {
	config
	names map[mapi.ID]*mapi.PropertyName
	// unicode is what the store support mask says, when stated.
	unicode, stated bool
	// recorded counts the defects kept on objects; dropped those that were not.
	recorded, dropped, overflow int
	cut                         bool
	// storageParts counts the path components of attached storages.
	storageParts int
}

// add records a defect on an object, up to the limit.
func (d *decoder) add(o *mapi.Object, defect item.Defect) {
	if d.recorded >= d.limits.MaxDefects {
		d.dropped++
		return
	}
	d.recorded++
	o.AddDefect(defect)
}

// numbered is a recipient or attachment storage.
type numbered struct {
	number uint32
	entry  *cfb.Entry
}

type elementKey struct{ tag, index uint32 }

// parts is the content of one object's storage, sorted by what it is.
type parts struct {
	properties              *cfb.Entry
	values                  map[uint32]*cfb.Entry
	elements                map[elementKey]*cfb.Entry
	recipients, attachments []numbered
	names                   *cfb.Entry
	other                   []*cfb.Entry
	badNames                int
	// at is where this storage is; nil for the file's own item.
	at *place
}

// place is a storage below the root, linked to the one that holds it.
type place struct {
	up    *place
	entry *cfb.Entry
}

// The longest path a defect names; a deeper object leaves it out, so that a
// file nested without limit cannot make every defect cost its depth.
const maxPathBytes = 4096

// path names an entry of this storage from the root, as a defect's File does.
func (p *place) path(e *cfb.Entry) string {
	names, size := []string{e.SafeName()}, 0
	for ; p != nil; p = p.up {
		names = append(names, p.entry.SafeName())
		if size += len(names[len(names)-1]); size > maxPathBytes {
			return ""
		}
	}
	slices.Reverse(names)
	return strings.Join(names, "/")
}

type objectKind uint8

const (
	topKind objectKind = iota
	embeddedKind
	recipientKind
	attachmentKind
)

func (k objectKind) message() bool { return k == topKind || k == embeddedKind }

func list(storage *cfb.Entry, kind objectKind, at *place) *parts {
	p := &parts{at: at, values: map[uint32]*cfb.Entry{}, elements: map[elementKey]*cfb.Entry{}}
	for e := range storage.Children() {
		if rest, ok := cutPrefix(e.Name, valuePrefix); ok {
			if tag, ok := parseHex8(rest); ok {
				// An object property may be a storage; every other value is a stream.
				if !e.IsDir() || kind == attachmentKind && tag == objectTag {
					p.values[tag] = e
					continue
				}
			} else if len(rest) == 17 && rest[8] == '-' && !e.IsDir() {
				tag, ok1 := parseHex8(rest[:8])
				index, ok2 := parseHex8(rest[9:])
				if ok1 && ok2 {
					p.elements[elementKey{tag, index}] = e
					continue
				}
			}
		}
		if e.IsDir() {
			if kind.message() {
				rest, isRecipient := cutPrefix(e.Name, recipientPrefix)
				isAttachment := false
				if !isRecipient {
					rest, isAttachment = cutPrefix(e.Name, attachmentPrefix)
				}
				if isRecipient || isAttachment {
					n, ok := parseHex8(rest)
					switch {
					case !ok:
						p.badNames++
					case isRecipient:
						p.recipients = append(p.recipients, numbered{n, e})
					default:
						p.attachments = append(p.attachments, numbered{n, e})
					}
					continue
				}
				if _, ok := cutPrefix(e.Name, namesName); ok && len(e.Name) == len(namesName) {
					p.names = e
					continue
				}
			}
		} else if _, ok := cutPrefix(e.Name, propertiesName); ok && len(e.Name) == len(propertiesName) {
			p.properties = e
			continue
		}
		p.other = append(p.other, e)
	}
	order := func(a, b numbered) int { return cmp.Compare(a.number, b.number) }
	slices.SortStableFunc(p.recipients, order)
	slices.SortStableFunc(p.attachments, order)
	return p
}

// object is the outcome of reading one storage.
type object struct {
	parts  *parts
	bag    mapi.Bag
	header []byte
	// found is what will be recorded on the object: at most room of them, and
	// over counts the rest. seen holds the codes recorded.
	found      []item.Defect
	seen       map[item.Code]bool
	room, over int
	// multi holds the multi-valued properties read, by tag: a property stream may
	// name one stream any number of times, and it is read once.
	multi map[uint32]mapi.Property
}

func (o *object) defect(code item.Code) {
	o.note(item.Defect{Family: mapi.Family, Code: code, Offset: -1})
}

func (o *object) note(d item.Defect) {
	if o.seen == nil {
		o.seen = map[item.Code]bool{}
	}
	o.seen[d.Code] = true
	if len(o.found) < o.room {
		o.found = append(o.found, d)
	} else {
		o.over++
	}
}

// at records a defect of one stream or storage, offset bytes into it.
func (o *object) at(code item.Code, e *cfb.Entry, offset int64) {
	o.note(item.Defect{Family: mapi.Family, Code: code, Offset: offset, File: o.parts.at.path(e)})
}

// once records a defect the first time it is found on the object.
func (o *object) once(code item.Code) {
	if !o.seen[code] {
		o.defect(code)
	}
}

func (d *decoder) apply(to *mapi.Object, o *object) {
	for _, f := range o.found {
		d.add(to, f)
	}
	d.dropped += o.over
}

func (d *decoder) top(root *cfb.Entry, from item.Provenance) (*mapi.Message, error) {
	p := list(root, topKind, nil)
	nameDefects := &object{parts: &parts{}, room: d.limits.MaxDefects}
	if p.names != nil {
		nameDefects.parts.at = &place{entry: p.names}
		if err := d.readNames(p.names, nameDefects); err != nil {
			return nil, err
		}
	}
	m, err := d.message(root, p, topKind, 0, mapi.WithProvenance(from))
	if err != nil {
		return nil, err
	}
	d.apply(&m.Object, nameDefects)
	return m, nil
}

// rowDamage are the defects of a recipient storage that mean part of it is not
// there.
var rowDamage = []item.Code{DefectPropertyStreamMissing, DefectPropertyStreamTruncated, DefectValueStreamMissing,
	DefectStreamDamaged, DefectLimitReached}

// message reads a message's own properties and leaves its tables to be read
// when asked for.
func (d *decoder) message(storage *cfb.Entry, p *parts, kind objectKind, depth int, opts ...mapi.Option) (*mapi.Message, error) {
	o, err := d.object(p, kind)
	if err != nil {
		return nil, err
	}
	for range p.badNames {
		o.defect(DefectStorageNameInvalid)
	}
	recipients, attachments := p.recipients, p.attachments
	lost := item.Defect{Family: mapi.Family, Code: mapi.DefectRecipientsIncomplete, Offset: -1}
	short := len(recipients) > d.limits.MaxRecipients
	if len(o.header) >= embeddedHeader {
		counted := int64(binary.LittleEndian.Uint32(o.header[16:]))
		short = short || counted > int64(len(recipients))
		if counted != int64(len(recipients)) {
			o.defect(DefectRecipientCountMismatch)
		}
		if int64(binary.LittleEndian.Uint32(o.header[20:])) != int64(len(attachments)) {
			o.defect(DefectAttachmentCountMismatch)
		}
	}
	if len(recipients) > d.limits.MaxRecipients {
		recipients = recipients[:d.limits.MaxRecipients]
		o.defect(DefectLimitReached)
	}
	if len(attachments) > d.limits.MaxAttachments {
		attachments = attachments[:d.limits.MaxAttachments]
		o.defect(DefectLimitReached)
	}
	var m *mapi.Message
	opts = append(opts, mapi.WithProperties(o.bag),
		mapi.WithRecipients(func() ([]*mapi.Recipient, error) {
			out := make([]*mapi.Recipient, 0, len(recipients))
			for _, n := range recipients {
				o, err := d.object(list(n.entry, recipientKind, &place{p.at, n.entry}), recipientKind)
				if err != nil {
					return out, err
				}
				r := mapi.NewRecipient()
				r.Props = o.bag
				d.apply(&r.Object, o)
				// A row that did not read whole may lack its address or its type.
				if !short && slices.ContainsFunc(rowDamage, func(c item.Code) bool { return o.seen[c] }) {
					short = true
					m.AddDefect(lost)
				}
				out = append(out, r)
			}
			return out, nil
		}),
		mapi.WithAttachments(func() ([]*mapi.Attachment, error) {
			out := make([]*mapi.Attachment, 0, len(attachments))
			for _, n := range attachments {
				a, err := d.attachment(n.entry, &place{p.at, n.entry}, depth)
				if err != nil {
					return out, err
				}
				out = append(out, a)
			}
			return out, nil
		}))
	m = mapi.NewMessage(opts...)
	d.apply(&m.Object, o)
	if short {
		m.AddDefect(lost)
	}
	return m, nil
}

func (d *decoder) attachment(storage *cfb.Entry, at *place, depth int) (*mapi.Attachment, error) {
	o, err := d.object(list(storage, attachmentKind, at), attachmentKind)
	if err != nil {
		return nil, err
	}
	a := mapi.NewAttachment()
	a.Props = o.bag
	method := a.Method()
	held := o.parts.values[objectTag]
	switch {
	case held == nil:
		if method == mapi.AttachEmbeddedMessage {
			o.defect(DefectEmbeddedObjectMissing)
		}
	case !held.IsDir():
		if method == mapi.AttachEmbeddedMessage {
			o.defect(DefectEmbeddedObjectNotStorage)
		}
	default:
		_, isMessage := stream(held, propertiesName)
		isMessage = method == mapi.AttachEmbeddedMessage || isMessage && method != mapi.AttachOLE
		if isMessage && depth < d.limits.MaxDepth {
			a.SetMessageLoader(func() (*mapi.Message, error) {
				return d.message(held, list(held, embeddedKind, &place{at, held}), embeddedKind, depth+1)
			})
			break
		}
		if isMessage {
			o.defect(DefectEmbeddingTooDeep)
		}
		a.Storage = d.storage(held, o)
	}
	d.apply(&a.Object, o)
	return a, nil
}

// The most path components all attached storages of a file may have together,
// which keeps a deep and wide tree from costing their product.
const maxStorageParts = 1 << 22

// storage lists an attached storage, parents before what they hold.
func (d *decoder) storage(top *cfb.Entry, o *object) *mapi.Storage {
	out := &mapi.Storage{ClassID: mapi.GUID(top.CLSID)}
	type frame struct {
		entry *cfb.Entry
		path  []string
		// in is the storage that holds the entry.
		in *place
	}
	var stack []frame
	push := func(at *cfb.Entry, path []string, in *place) {
		n := len(stack)
		for c := range at.Children() {
			if d.storageParts += len(path) + 1; d.storageParts > maxStorageParts {
				o.once(DefectLimitReached)
				break
			}
			stack = append(stack, frame{c, append(slices.Clip(path), cfb.NameFromUTF16(c.RawName)), in})
		}
		slices.Reverse(stack[n:])
	}
	push(top, nil, &place{o.parts.at, top})
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e := mapi.StorageEntry{Path: f.path, IsStorage: f.entry.IsDir()}
		if e.IsStorage {
			e.ClassID = mapi.GUID(f.entry.CLSID)
			push(f.entry, f.path, &place{f.in, f.entry})
		} else {
			e.Content = streamContent{f.entry}
			damaged(f.entry, f.in, o)
		}
		out.Entries = append(out.Entries, e)
	}
	return out
}

// damaged records a stream of the storage in that was read only in part.
func damaged(e *cfb.Entry, in *place, o *object) {
	if e.Damaged && !e.IsDir() && e.Size < e.DeclaredSize {
		o.note(item.Defect{Family: mapi.Family, Code: DefectStreamDamaged, Offset: e.Size, File: in.path(e)})
	}
}

// object reads the property stream and value streams of one storage.
func (d *decoder) object(p *parts, kind objectKind) (*object, error) {
	o := &object{parts: p, room: d.limits.MaxDefects}
	headerSize := objectHeader
	switch kind {
	case topKind:
		headerSize = topHeader
	case embeddedKind:
		headerSize = embeddedHeader
		if p.names != nil {
			o.defect(DefectNestedNamedMap)
		}
	}
	var entries []byte
	if p.properties == nil {
		o.defect(DefectPropertyStreamMissing)
	} else {
		damaged(p.properties, p.at, o)
		// One entry over the limit is read, to tell that there is one.
		most := int64(headerSize) + (int64(d.limits.MaxProperties)+1)*entrySize
		b, err := read(p.properties, most)
		if err != nil {
			return nil, err
		}
		if len(b) < headerSize {
			o.at(DefectPropertyStreamTruncated, p.properties, int64(len(b)))
		} else {
			o.header, entries = b[:headerSize], b[headerSize:]
			if p.properties.Size < most && len(entries)%entrySize != 0 {
				o.at(DefectPropertyStreamTruncated, p.properties, int64(len(b)-len(entries)%entrySize))
			}
		}
	}
	count := len(entries) / entrySize
	if count > d.limits.MaxProperties {
		count = d.limits.MaxProperties
		o.once(DefectLimitReached)
	}
	// A tag entered twice counts once, as its last entry: the entries share one
	// value stream and one name, which each of them would otherwise give again.
	last := make(map[uint32]int, count)
	for i := range count {
		last[binary.LittleEndian.Uint32(entries[i*entrySize:])] = i
	}
	for i := range count {
		e := entries[i*entrySize:][:entrySize]
		tag := binary.LittleEndian.Uint32(e)
		if last[tag] != i {
			o.once(mapi.DefectAmbiguousDuplicateProperty)
			continue
		}
		if err := d.property(o, kind, tag, e[4:], false); err != nil {
			return nil, err
		}
	}
	// Streams without an entry, in tag order.
	for _, tag := range slices.Sorted(maps.Keys(p.values)) {
		t := mapi.PropType(tag)
		if _, used := last[tag]; used {
			// A value of fixed width lives in its entry; a stream of the same tag is
			// no part of the format.
			if inlineSize(t) > 0 {
				o.at(DefectUnreferencedStream, p.values[tag], 0)
			}
			continue
		}
		if count >= d.limits.MaxProperties {
			o.once(DefectLimitReached)
			break
		}
		count++
		o.at(DefectAmbiguousOrphanValueStream, p.values[tag], 0)
		if err := d.property(o, kind, tag, nil, true); err != nil {
			return nil, err
		}
	}
	for _, e := range p.other {
		o.at(DefectUnreferencedStream, e, 0)
	}
	// Element streams that belong to no multi-valued property.
	// The lowest of them is named, whatever the map's order.
	var stray *elementKey
	for k := range p.elements {
		t := mapi.PropType(k.tag)
		if _, used := last[k.tag]; p.values[k.tag] == nil && !used || !multiple(t) || lengthSize(t.Element()) == 0 {
			if stray == nil || k.tag < stray.tag || k.tag == stray.tag && k.index < stray.index {
				stray = &k
			}
		}
	}
	if stray != nil {
		o.at(DefectUnreferencedStream, p.elements[*stray], 0)
	}
	d.checkStrings(o, kind)
	if kind == embeddedKind {
		inheritedPage(o)
	}
	return o, nil
}

// inheritedPage records that an embedded message's 8-bit strings are read in the
// enclosing message's code page for want of one of their own. The model records
// it when nothing at all says which page that is.
func inheritedPage(o *object) {
	for _, id := range []mapi.ID{mapi.PidTagMessageCodepage, mapi.PidTagMessageLocaleId, mapi.PidTagInternetCodepage} {
		if _, ok := o.bag.Get(id); ok {
			return
		}
	}
	for p := range o.bag.All() {
		if p.Type().Element() == mapi.TypeString8 {
			o.defect(mapi.DefectAmbiguousCodePage)
			return
		}
	}
}

// checkStrings compares the strings' types with what the top-level store
// support mask says.
func (d *decoder) checkStrings(o *object, kind objectKind) {
	if kind == topKind {
		if p, ok := o.bag.Get(mapi.PidTagStoreSupportMask); ok {
			if v, ok := p.Int32(); ok {
				d.stated, d.unicode = true, v&storeUnicodeOK != 0
			}
		}
	}
	if !d.stated {
		return
	}
	other := mapi.TypeUnicode
	if d.unicode {
		other = mapi.TypeString8
	}
	for p := range o.bag.All() {
		if p.Type().Element() == other {
			o.defect(DefectAmbiguousStringType)
			return
		}
	}
}

// property adds the property of one entry. rest is the entry after its tag:
// flags and eight bytes of value or size. An orphan has no entry.
func (d *decoder) property(o *object, kind objectKind, tag uint32, rest []byte, orphan bool) error {
	t, id := mapi.PropType(tag), mapi.ID(tag>>16)
	var flags mapi.PropertyFlags
	var value []byte
	size := int64(-1)
	if !orphan {
		flags = mapi.PropertyFlags(binary.LittleEndian.Uint32(rest))
		value = rest[4:12]
		size = int64(binary.LittleEndian.Uint32(value))
	}
	held := o.parts.values[tag]
	if held != nil {
		damaged(held, o.parts.at, o)
	}
	var out mapi.Property
	switch {
	case t == mapi.TypeObject:
		// The value is the word of the entry that says what the object is.
		var word []byte
		if !orphan {
			word = slices.Clone(value[4:])
		}
		out = mapi.NewProperty(id, t, word)
		if held != nil && !held.IsDir() {
			c, err := d.value(o, t, held, -1)
			if err != nil {
				return err
			}
			out = mapi.NewLazyProperty(id, t, c)
		}
	case !orphan && inlineSize(t) > 0:
		out = mapi.NewProperty(id, t, slices.Clone(value[:inlineSize(t)]))
	case multiple(t):
		if !t.Element().Known() {
			o.defect(DefectUnknownPropertyType)
		}
		var ok bool
		if out, ok = o.multi[tag]; ok {
			break
		}
		var err error
		if out, err = d.multi(o, id, tag, held, size); err != nil {
			return err
		}
		if o.multi == nil {
			o.multi = map[uint32]mapi.Property{}
		}
		o.multi[tag] = out
	default:
		known := t.Known()
		if !known {
			o.defect(DefectUnknownPropertyType)
		}
		switch {
		case held != nil:
			c, err := d.value(o, t, held, size)
			if err != nil {
				return err
			}
			out = mapi.NewLazyProperty(id, t, c)
		case !known && !orphan:
			out = mapi.NewProperty(id, t, slices.Clone(value))
		default:
			o.defect(DefectValueStreamMissing)
			out = mapi.NewProperty(id, t, nil)
		}
	}
	out.Tag, out.Flags = mapi.Tag(tag), flags
	if id.Named() {
		if name := d.names[id]; name != nil {
			out.Name = name
		} else {
			o.once(DefectNamedUnmapped)
		}
	}
	o.bag.Add(out)
	return nil
}

// value checks a value held in one stream. size is what the entry says, or -1.
func (d *decoder) value(o *object, t mapi.PropType, held *cfb.Entry, size int64) (item.Content, error) {
	n := held.Size
	if t == mapi.TypeUnicode && n%2 != 0 {
		o.at(DefectOddStringLength, held, n-1)
	}
	// The size of a string counts its terminator (MS-OXMSG section 2.4.2.2);
	// some writers store the terminator and count it once.
	if size >= 0 && size != n && (terminator(t) == 0 || size != n+int64(terminator(t))) {
		o.at(DefectValueSizeMismatch, held, 0)
	}
	if n > d.limits.MaxValueBytes {
		o.defect(DefectLimitReached)
		return empty, nil
	}
	return streamContent{held}, nil
}

func (d *decoder) multi(o *object, id mapi.ID, tag uint32, held *cfb.Entry, size int64) (mapi.Property, error) {
	t := mapi.PropType(tag)
	if held == nil {
		o.defect(DefectValueStreamMissing)
		return mapi.NewMultiProperty(id, t), nil
	}
	if size >= 0 && size != held.Size {
		o.at(DefectValueSizeMismatch, held, 0)
	}
	width, step := elementSize(t.Element()), lengthSize(t.Element())
	each := int64(max(width, step))
	count := held.Size / each
	if held.Size%each != 0 {
		o.at(DefectMultiValueTrailingBytes, held, held.Size-held.Size%each)
	}
	total := count
	if count > int64(d.limits.MaxValues) {
		count = int64(d.limits.MaxValues)
		o.defect(DefectLimitReached)
	}
	b, err := read(held, count*each)
	if err != nil {
		return mapi.Property{}, err
	}
	if width > 0 {
		values := make([][]byte, count)
		for i := range values {
			values[i] = b[i*width : (i+1)*width : (i+1)*width]
		}
		return mapi.NewMultiProperty(id, t, values...), nil
	}
	values := make([]item.Content, count)
	mismatch := false
	for i := range values {
		e := o.parts.elements[elementKey{tag, uint32(i)}]
		switch {
		case e == nil:
			values[i] = empty
			o.once(DefectMultiValueStreamMissing)
			continue
		case int64(binary.LittleEndian.Uint32(b[i*step:])) != e.Size:
			mismatch = true
		}
		damaged(e, o.parts.at, o)
		switch {
		case e.Size > d.limits.MaxValueBytes:
			o.once(DefectLimitReached)
			values[i] = empty
		case terminator(t.Element()) > 0:
			values[i] = elementContent{e, terminator(t.Element())}
		default:
			values[i] = streamContent{e}
		}
	}
	// Element streams past the length stream: as many as there are lengths, and
	// one more, are enough to tell.
	if _, extra := o.parts.elements[elementKey{tag, uint32(total)}]; extra || mismatch {
		o.defect(DefectMultiValueLengthMismatch)
	}
	return mapi.NewLazyMultiProperty(id, t, values...), nil
}

// readNames reads the named property mapping (MS-OXMSG section 2.2.3).
func (d *decoder) readNames(storage *cfb.Entry, o *object) error {
	get := func(tag uint32, most int64) ([]byte, error) {
		e, ok := stream(storage, valueName(tag))
		if !ok {
			return nil, nil
		}
		damaged(e, o.parts.at, o)
		return read(e, most)
	}
	guids, err := get(guidStreamTag, 16*maxNamed+15)
	if err != nil {
		return err
	}
	entries, err := get(entryStreamTag, 8*maxNamed+7)
	if err != nil {
		return err
	}
	names, err := get(stringStreamTag, min(d.limits.MaxValueBytes, 1<<24))
	if err != nil {
		return err
	}
	if len(guids)%16 != 0 {
		o.defect(DefectNamedGUIDStreamInvalid)
	}
	if len(entries)%8 != 0 {
		o.defect(DefectNamedEntryStreamInvalid)
	}
	n := min(len(entries)/8, maxNamed)
	d.names = make(map[mapi.ID]*mapi.PropertyName, n)
	// Entries may point into one another's names, so what is decoded is bounded
	// by more than the stream they come from.
	budget := 2 * len(names)
	for i := range n {
		e := entries[8*i:]
		ident := binary.LittleEndian.Uint32(e)
		half := binary.LittleEndian.Uint16(e[4:])
		if int(binary.LittleEndian.Uint16(e[6:])) != i {
			o.once(DefectNamedIndexMismatch)
		}
		var name mapi.PropertyName
		switch g := int(half >> 1); {
		case g == 1:
			name.Set = mapi.PSMapi
		case g == 2:
			name.Set = mapi.PSPublicStrings
		case g >= 3 && (g-2)*16 <= len(guids):
			copy(name.Set[:], guids[(g-3)*16:])
		default:
			o.once(DefectNamedReferenceInvalid)
			continue
		}
		if half&1 == 0 {
			name.LID = ident
		} else {
			at := int64(ident)
			if at+4 > int64(len(names)) {
				o.once(DefectNamedReferenceInvalid)
				continue
			}
			length := int64(binary.LittleEndian.Uint32(names[at:]))
			if length < 2 || at+4+length > int64(len(names)) || length > int64(budget) {
				o.once(DefectNamedReferenceInvalid)
				continue
			}
			budget -= int(length)
			name.Name = utf16Text(names[at+4 : at+4+length])
			if name.Name == "" {
				o.once(DefectNamedReferenceInvalid)
				continue
			}
		}
		d.names[mapi.ID(0x8000+i)] = &name
	}
	return nil
}
