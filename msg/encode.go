package msg

import (
	"encoding/binary"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/mapi"
)

var unicodeEncoding, _ = charset.CodePage(1200)

// codePage returns an encoder of 8-bit strings that reports how many characters
// it could not write.
func codePage(n int) (func(string) ([]byte, int), bool) {
	if mapi.IsUnicodeCodePage(n) && n != 65001 && n != 65000 {
		return nil, false
	}
	e, ok := charset.CodePage(n)
	if !ok {
		return nil, false
	}
	return func(s string) ([]byte, int) {
		b, issues := e.Encode(s)
		return b, len(issues)
	}, true
}

func utf16Text(b []byte) string {
	b = b[:len(b)&^1]
	for i := 0; i < len(b); i += 2 {
		if b[i] == 0 && b[i+1] == 0 {
			b = b[:i]
			break
		}
	}
	s, _ := unicodeEncoding.Decode(b)
	return s
}

// held says what an attachment holds besides its properties.
// held says what an object holds besides its properties: an attachment a
// message or a storage, and a message any attachments.
type held struct{ message, storage, attachments bool }

// identity is what makes two properties the same one.
type identity struct {
	name mapi.PropertyName
	id   mapi.ID
	t    mapi.PropType
}

func identityOf(p mapi.Property, t mapi.PropType) identity {
	if p.Name != nil {
		return identity{name: *p.Name, t: t}
	}
	return identity{id: p.ID(), t: t}
}

// with returns a property with the identity of p and other values.
func with(p mapi.Property, t mapi.PropType, values [][]byte) mapi.Property {
	var out mapi.Property
	if t.Multi() {
		out = mapi.NewMultiProperty(p.Key(), t, values...)
	} else {
		out = mapi.NewProperty(p.Key(), t, values[0])
	}
	out.Tag, out.Name, out.Flags = mapi.MakeTag(p.ID(), t), p.Name, p.Flags
	return out
}

// editor is the list of properties to be written for one object.
type editor struct {
	p     *planner
	o     *mapi.Object
	where string
	props []mapi.Property
}

// edit starts from the object's properties, the last of equal ones.
func (p *planner) edit(o *mapi.Object, where string) *editor {
	e := &editor{p: p, o: o, where: where, props: make([]mapi.Property, 0, o.Props.Len()+4)}
	at := make(map[identity]int, o.Props.Len())
	for prop := range o.Props.All() {
		if p.stored() {
			e.props = append(e.props, prop)
			continue
		}
		id := identityOf(prop, prop.Type())
		if i, ok := at[id]; ok {
			p.find(FindingDuplicateProperty, where, prop.Key().String())
			e.props[i] = prop
			continue
		}
		at[id] = len(e.props)
		e.props = append(e.props, prop)
	}
	return e
}

func (e *editor) find(id mapi.ID) int {
	return slices.IndexFunc(e.props, func(q mapi.Property) bool { return q.Name == nil && q.ID() == id })
}

func (e *editor) number(id mapi.ID) (int32, bool) {
	if i := e.find(id); i >= 0 {
		return e.props[i].Int32()
	}
	return 0, false
}

// set adds a property or replaces the one with its ID, and reports it.
// put replaces a property or adds it.
func (e *editor) put(q mapi.Property) {
	if i := e.find(q.ID()); i >= 0 {
		q.Flags = e.props[i].Flags
		e.props[i] = q
	} else {
		e.props = append(e.props, q)
	}
}

func (e *editor) set(q mapi.Property) {
	e.put(q)
	e.p.find(FindingPropertyAdjusted, e.where, q.ID().String())
}

// attach puts the object property of an embedded message or storage in the
// place of whatever the model has there.
func (e *editor) attach(holds held) {
	object := holds.message || holds.storage
	if object {
		q := mapi.NewProperty(mapi.PidTagAttachDataBinary, mapi.TypeObject, nil)
		q.Tag = mapi.Tag(objectTag)
		at := e.find(mapi.PidTagAttachDataBinary)
		if at >= 0 {
			if was := e.props[at]; was.Type() == mapi.TypeObject && !was.Lazy() {
				q = was
			}
			q.Flags = e.props[at].Flags
		}
		e.props = slices.DeleteFunc(e.props, func(q mapi.Property) bool {
			if q.Name != nil || q.ID() != mapi.PidTagAttachDataBinary {
				return false
			}
			if q.Type() != mapi.TypeObject {
				e.p.find(FindingAttachmentDataDropped, e.where, q.ID().String())
			}
			return true
		})
		if at < 0 || at > len(e.props) {
			at = len(e.props)
		}
		e.props = slices.Insert(e.props, at, q)
	}
	if e.p.asSaved {
		return
	}
	method := mapi.AttachNone
	switch {
	case holds.message:
		method = mapi.AttachEmbeddedMessage
	case e.find(mapi.PidTagAttachMethod) >= 0:
	case holds.storage:
		method = mapi.AttachOLE
	case e.find(mapi.PidTagAttachDataBinary) >= 0:
		method = mapi.AttachByValue
	}
	if v, ok := e.number(mapi.PidTagAttachMethod); method != mapi.AttachNone && (!ok || mapi.AttachMethod(v) != method) {
		e.set(mapi.Int32(mapi.PidTagAttachMethod, int32(method)))
	}
}

// splitSubject replaces the marked form of a subject that a PST holds: U+0001,
// a character giving the length of the prefix plus one, then the subject
// (MS-PST section 2.5.3.1.1.1).
func (e *editor) splitSubject() {
	i := e.find(mapi.PidTagSubject)
	if i < 0 || !e.props[i].Type().IsString() || e.props[i].Type().Multi() {
		return
	}
	s, ok := e.o.Text(e.props[i], 0)
	r := []rune(s)
	if !ok || len(r) < 2 || r[0] != 1 {
		return
	}
	n := min(max(int(r[1])-1, 0), len(r)-2)
	t := e.props[i].Type()
	text := func(id mapi.ID, s string) {
		q := mapi.String(id, s)
		if t == mapi.TypeString8 {
			b, _ := e.o.Encoding().Encode(s)
			q = mapi.NewProperty(id, t, b)
		}
		e.set(q)
	}
	text(mapi.PidTagSubject, string(r[2:]))
	text(mapi.PidTagSubjectPrefix, string(r[2:2+n]))
	text(mapi.PidTagNormalizedSubject, string(r[2+n:]))
}

// convert writes the strings of one type in the other.
func (e *editor) convert(from mapi.PropType) error {
	to := mapi.TypeUnicode
	if from == mapi.TypeUnicode {
		to = mapi.TypeString8
	}
	// A property that is also there in the target type keeps that one.
	there := map[identity]bool{}
	for _, q := range e.props {
		if q.Type().Element() == to {
			there[identityOf(q, q.Type())] = true
		}
	}
	out := e.props[:0]
	for _, q := range e.props {
		t := q.Type()
		if t.Element() != from {
			out = append(out, q)
			continue
		}
		target := t&mapi.TypeMulti | to
		if there[identityOf(q, target)] {
			e.p.find(FindingDuplicateProperty, e.where, q.Key().String())
			continue
		}
		if q.Count() > e.p.limits.MaxValues {
			// Refused when written.
			out = append(out, q)
			continue
		}
		values := make([][]byte, q.Count())
		lost := 0
		for i := range values {
			n, err := q.ValueSize(i)
			if err != nil {
				return err
			}
			if n > e.p.limits.MaxValueBytes {
				e.p.find(FindingValueTooLarge, e.where, q.Key().String())
				continue
			}
			b, err := q.BytesAt(i)
			if err != nil {
				return err
			}
			var s string
			if from == mapi.TypeString8 {
				s, _ = e.o.Encoding().Decode(b)
			} else {
				s, _ = unicodeEncoding.Decode(b)
			}
			s = strings.TrimSuffix(s, "\x00")
			if to == mapi.TypeUnicode {
				values[i], _ = unicodeEncoding.Encode(s)
			} else {
				var n int
				values[i], n = e.p.encoder(s)
				lost += n
			}
		}
		if lost > 0 {
			e.p.find(FindingStringNotRepresentable, e.where, q.Key().String())
		}
		e.p.find(FindingStringConverted, e.where, q.Key().String())
		out = append(out, with(q, target, values))
	}
	e.props = out
	return nil
}

// stringTypes says which string types the objects of a message have.
func stringTypes(m *mapi.Message, recipients []*mapi.Recipient, attachments []*mapi.Attachment) (narrow, wide bool) {
	look := func(o *mapi.Object) {
		for q := range o.Props.All() {
			narrow = narrow || q.Type().Element() == mapi.TypeString8
			wide = wide || q.Type().Element() == mapi.TypeUnicode
		}
	}
	look(&m.Object)
	for _, r := range recipients {
		look(&r.Object)
	}
	for _, a := range attachments {
		look(&a.Object)
	}
	return narrow, wide
}

// storeMask makes PidTagStoreSupportMask say what the strings are.
func (e *editor) storeMask(unicode bool) {
	v, ok := e.number(mapi.PidTagStoreSupportMask)
	want := v &^ storeUnicodeOK
	if unicode {
		want |= storeUnicodeOK
	}
	if !ok || v != want {
		e.set(mapi.Int32(mapi.PidTagStoreSupportMask, want))
	}
}

// prepare returns the properties to write for an object, changed as the options
// ask. index is that of a recipient or attachment.
// hasAttachments keeps the two properties that say a message has attachments
// (MS-OXCMSG sections 2.2.1.2 and 2.2.1.6) true to what is written. Outlook
// shows no attachment of a message whose properties do not say so. Both
// follow from the attachments, so no finding reports them.
func (e *editor) hasAttachments(has bool) {
	flags, ok := e.number(mapi.PidTagMessageFlags)
	if has != (flags&messageHasAttachment != 0) || has && !ok {
		e.put(mapi.Int32(mapi.PidTagMessageFlags, flags^messageHasAttachment))
	}
	var said bool
	i := e.find(mapi.PidTagHasAttachments)
	if i >= 0 {
		said, _ = e.props[i].Bool()
	}
	if has && !said || !has && said {
		e.put(mapi.Bool(mapi.PidTagHasAttachments, has))
	}
}

func (p *planner) prepare(o *mapi.Object, kind objectKind, index int, where string, holds held) ([]mapi.Property, error) {
	e := p.edit(o, where)
	required := !p.asSaved
	if kind == attachmentKind {
		e.attach(holds)
	}
	if required {
		switch kind {
		case recipientKind:
			if e.find(mapi.PidTagRecipientType) < 0 {
				e.set(mapi.Int32(mapi.PidTagRecipientType, int32(mapi.RecipientTo)))
			}
			if e.find(mapi.PidTagRowid) < 0 {
				e.set(mapi.Int32(mapi.PidTagRowid, int32(index)))
			}
		case attachmentKind:
			if e.find(mapi.PidTagAttachNumber) < 0 {
				e.set(mapi.Int32(mapi.PidTagAttachNumber, int32(index)))
			}
		default:
			if e.find(mapi.PidTagMessageClass) < 0 {
				e.set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
			}
			e.splitSubject()
			e.hasAttachments(holds.attachments)
		}
	}
	if p.template && kind == topKind {
		if v, ok := e.number(mapi.PidTagMessageFlags); !ok || v&messageUnsent == 0 {
			e.set(mapi.Int32(mapi.PidTagMessageFlags, v|messageUnsent))
		}
	}

	var err error
	switch p.strings {
	case StringsUnicode:
		err = e.convert(mapi.TypeString8)
	case StringsANSI:
		err = e.convert(mapi.TypeUnicode)
		// Every object that says something about its code page says this one.
		own := e.find(mapi.PidTagMessageCodepage) >= 0 || e.find(mapi.PidTagMessageLocaleId) >= 0 ||
			e.find(mapi.PidTagInternetCodepage) >= 0
		if v, ok := e.number(mapi.PidTagMessageCodepage); (kind.message() || own) && (!ok || int(v) != p.codePage) {
			q := mapi.Int32(mapi.PidTagMessageCodepage, int32(p.codePage))
			if i := e.find(mapi.PidTagMessageCodepage); i >= 0 {
				e.props[i] = q
			} else {
				e.props = append(e.props, q)
			}
		}
	case StringsAsGiven:
		// Outlook cannot read a message that mixes the two string types.
		if required && p.unicode {
			err = e.convert(mapi.TypeString8)
		}
	}
	// An attached message says it too: Outlook cannot open one that does not.
	if required && kind.message() {
		e.storeMask(p.unicode)
	}
	return e.props, err
}

// object writes the properties of one object to its storage.
func (p *planner) object(t target, header []byte, props []mapi.Property, holds held, where string) error {
	if len(props) > p.limits.MaxProperties {
		p.find(FindingTooManyProperties, where, "")
		return nil
	}
	entries := slices.Grow(header, entrySize*len(props))
	for _, q := range props {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		pt := q.Type()
		id := q.ID()
		switch {
		case p.stored():
			if q.Name != nil && !id.Named() {
				return errNoID
			}
		case q.Name != nil:
			i, ok := p.names[*q.Name]
			if !ok {
				if len(p.order) >= p.limits.MaxNamed {
					p.find(FindingTooManyNamed, where, q.Key().String())
					continue
				}
				i = len(p.order)
				p.names[*q.Name] = i
				p.order = append(p.order, *q.Name)
			}
			id = mapi.ID(0x8000 + i)
		case id.Named():
			p.find(FindingNamedUnmapped, where, id.String())
			continue
		}
		property := q.Key().String()
		flags := q.Flags
		if flags == 0 && p.strings != StringsAsGiven {
			flags = mapi.PropertyReadable | mapi.PropertyWritable
		}
		tag := uint32(id)<<16 | uint32(pt)
		var entry [entrySize]byte
		binary.LittleEndian.PutUint32(entry[0:], tag)
		binary.LittleEndian.PutUint32(entry[4:], uint32(flags))
		size := func(n int64) { binary.LittleEndian.PutUint32(entry[8:], uint32(n)) }

		switch {
		case pt == mapi.TypeObject:
			c := q.Value(0)
			if q.Lazy() && !holds.message && !holds.storage {
				// The object is a stream of bytes.
				n, err := c.Size()
				if err != nil {
					return err
				}
				p.size(n, where, property)
				size(n)
				if err := p.add(t, valueName(tag), nil, c); err != nil {
					return err
				}
				break
			}
			size(0xFFFFFFFF)
			// The entry says 1 for a message and 4 for a storage (MS-OXMSG section
			// 2.4.2.2); a word read from a file is kept as it was.
			word := uint32(1)
			if holds.storage && !holds.message {
				word = 4
			}
			binary.LittleEndian.PutUint32(entry[12:], word)
			if !q.Lazy() {
				b, err := q.Bytes()
				if err != nil {
					return err
				}
				if len(b) == 4 {
					copy(entry[12:], b)
				}
			}
		case inlineSize(pt) > 0:
			b, err := q.Bytes()
			if err != nil {
				return err
			}
			if len(b) != inlineSize(pt) {
				p.find(FindingFixedValueResized, where, property)
			}
			copy(entry[8:8+inlineSize(pt)], b)
		case multiple(pt):
			if q.Count() > p.limits.MaxValues {
				p.find(FindingTooManyValues, where, property)
				continue
			}
			n, err := p.multi(t, q, tag, where)
			if err != nil {
				return err
			}
			size(n)
		default:
			c := q.Value(0)
			if c == nil {
				c = empty
			}
			n, err := c.Size()
			if err != nil {
				return err
			}
			if n == 0 && pt.IsString() && !p.keepEmpty && !p.stored() {
				p.find(FindingEmptyStringDropped, where, property)
				continue
			}
			if pt == mapi.TypeUnicode && n%2 != 0 {
				p.find(FindingOddStringLength, where, property)
			}
			p.size(n, where, property)
			size(n + int64(terminator(pt)))
			if err := p.add(t, valueName(tag), nil, c); err != nil {
				return err
			}
		}
		entries = append(entries, entry[:]...)
	}
	return p.add(t, propertiesName, entries, nil)
}

// multi writes the streams of a multi-valued property (MS-OXMSG section 2.1.4)
// and returns the size its entry states.
func (p *planner) multi(t target, q mapi.Property, tag uint32, where string) (int64, error) {
	element := q.Type().Element()
	property := q.Key().String()
	width := elementSize(element)
	var list []byte
	for i := range q.Count() {
		if width > 0 {
			b, err := q.BytesAt(i)
			if err != nil {
				return 0, err
			}
			if len(b) != width {
				p.find(FindingFixedValueResized, where, property)
				b = append(make([]byte, 0, width), b[:min(len(b), width)]...)[:width]
			}
			p.size(int64(width), where, property)
			list = append(list, b...)
			continue
		}
		c := q.Value(i)
		n, err := c.Size()
		if err != nil {
			return 0, err
		}
		p.size(n, where, property)
		if nul := terminator(element); nul > 0 {
			c, n = terminated{c, nul}, n+int64(nul)
		}
		list = binary.LittleEndian.AppendUint32(list, uint32(n))
		if element == mapi.TypeBinary {
			list = append(list, 0, 0, 0, 0)
		}
		if err := p.add(t, valueName(tag)+"-"+hex8(uint32(i)), nil, c); err != nil {
			return 0, err
		}
	}
	return int64(len(list)), p.add(t, valueName(tag), list, nil)
}
