package tnef

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/internal/brief"
	"recursiveai.org/go/onemail/internal/mapisize"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// CodeWriterLimit is the code of everything [Write] reports: something the
// format cannot carry, or carries in another form.
const CodeWriterLimit item.Code = "tnef-writer-limit"

// CodeAttachmentIncomplete is reported by [Write] for an attachment whose data
// is only partly there (see [item.Incomplete]), where what is left of it is
// written, and for one marked [mapi.Attachment.Missing].
const CodeAttachmentIncomplete item.Code = "attachment-incomplete"

// Write writes m as a TNEF stream and returns what the format could not carry.
//
// Every property goes into the property lists with its type and bytes, except
// server IDs, restrictions, rule actions, storages and named properties without
// a name, which are reported. Attributes that older readers look for (class,
// subject, dates, priority and so on) are written as well, text ones only when
// the code page can hold them. The code page is that of the message, or 1252
// when it names a Unicode form. Attachment data is streamed. Of the options
// Write takes [WithLimits] (MaxDepth,
// MaxMessages and MaxRepeatedBytes), [WithLegacyKey] and
// [WithoutRecipients]. An attached message beyond the depth limit, past
// Limits.MaxMessages or Limits.MaxRepeatedBytes, or attached to itself is left
// out and reported. An error means that w or some content failed, and what
// reached w is then incomplete.
func Write(w io.Writer, m *mapi.Message, opts ...Option) (item.LossReport, error) {
	cfg := newConfig(opts)
	e := &encoder{cfg: &cfg, named: map[mapi.PropertyName]mapi.ID{}}
	if err := m.Stale(); err != nil {
		return e.losses, err
	}
	out, err := e.encode(m)
	if err != nil {
		return e.losses, err
	}
	return e.losses, out.writeTo(w)
}

// The stream is planned as a flat list of pieces before any of it is written:
// every length and checksum is then known, and an embedded stream is just some
// pieces within an outer attribute.
type piece struct {
	b []byte
	c item.Content // when b is nil
	n int64        // size of c
}

type blob struct {
	pieces []piece
	owned  bool // the last piece is a buffer of ours that may grow
	n      int64
	total  uint16
}

const shareFrom = 4 << 10 // longer slices are referenced, not copied

func (b *blob) add(p []byte) {
	if len(p) == 0 {
		return
	}
	b.n += int64(len(p))
	b.total += sumBytes(p)
	switch {
	case len(p) >= shareFrom:
		b.pieces = append(b.pieces, piece{b: p})
		b.owned = false
	case b.owned:
		last := &b.pieces[len(b.pieces)-1]
		last.b = append(last.b, p...)
	default:
		b.pieces = append(b.pieces, piece{b: append([]byte(nil), p...)})
		b.owned = true
	}
}

func (b *blob) u16(v uint16) { b.add(binary.LittleEndian.AppendUint16(nil, v)) }
func (b *blob) u32(v uint32) { b.add(binary.LittleEndian.AppendUint32(nil, v)) }

func (b *blob) pad(n int64) { b.add(make([]byte, padding(n))) }

// content adds c, which is read now for its size and checksum and again when
// written.
func (b *blob) content(c item.Content) error {
	total, n, err := sum(c)
	if err != nil {
		return err
	}
	b.pieces = append(b.pieces, piece{c: c, n: n})
	b.owned = false
	b.n += n
	b.total += total
	return nil
}

func (b *blob) append(o *blob) {
	b.pieces = append(b.pieces, o.pieces...)
	b.owned = false
	b.n += o.n
	b.total += o.total
}

func (b *blob) writeTo(w io.Writer) error {
	for _, p := range b.pieces {
		var err error
		if p.c != nil {
			err = copyContent(w, p.c, p.n)
		} else {
			_, err = w.Write(p.b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// attribute appends a whole attribute holding data.
func (b *blob) attribute(level Level, id AttributeID, data *blob) error {
	if data.n > math.MaxUint32 {
		return &item.LimitError{Limit: "TNEF attribute size", Max: math.MaxUint32}
	}
	b.add([]byte{byte(level)})
	b.u32(uint32(id))
	b.u32(uint32(data.n))
	total := data.total
	b.append(data)
	b.u16(total)
	return nil
}

func (b *blob) simple(level Level, id AttributeID, data []byte) error {
	var d blob
	d.add(data)
	return b.attribute(level, id, &d)
}

type encoder struct {
	cfg    *config
	losses item.LossReport
	named  map[mapi.PropertyName]mapi.ID
}

func (e *encoder) lose(object string, key mapi.Key, kind item.LossKind, reason string) {
	e.losses = append(e.losses, item.Loss{Family: item.FamilyMAPI, Name: lossName(key), Kind: kind,
		Code: CodeWriterLimit, Reason: reason, Path: lossPath(object)})
}

// lossName names a property as [item.Loss] does.
func lossName(k mapi.Key) string {
	if info, ok := mapi.LookupKey(k); ok {
		return info.Name
	}
	switch k := k.(type) {
	case mapi.PropertyName:
		if k.Name != "" {
			return fmt.Sprintf("{%s}/%q", k.Set, brief.Name(k.Name))
		}
		return fmt.Sprintf("{%s}/\"%d\"", k.Set, k.LID)
	case mapi.ID:
		return fmt.Sprintf("0x%04X", uint16(k))
	}
	return "unknown"
}

// lossPath turns the writer's object path, such as "attachment 0/recipient 1",
// into the form of [item.Loss].
func lossPath(object string) string {
	if object == "" {
		return ""
	}
	var out []string
	for s := range strings.SplitSeq(object, "/") {
		kind, number, _ := strings.Cut(s, " ")
		switch kind {
		case "recipient":
			out = append(out, "recipient")
		case "attachment":
			if len(out) > 0 && strings.HasPrefix(out[len(out)-1], "attachment[") {
				out = append(out, "message")
			}
			out = append(out, "attachment["+number+"]")
		}
	}
	return strings.Join(out, "/")
}

// node is one message to be written, and the stream made of it.
type node struct {
	m           *mapi.Message
	path        string
	parent      int // -1 for the outer message
	depth       int
	attachments []*mapi.Attachment
	children    []int // per attachment: the node it holds, or -1
	stream      blob
}

func join(path, part string) string {
	if path == "" {
		return part
	}
	return path + "/" + part
}

// within reports that m is the message of node i or of one that holds it.
func within(nodes []*node, i int, m *mapi.Message) bool {
	for ; i >= 0; i = nodes[i].parent {
		if nodes[i].m == m {
			return true
		}
	}
	return false
}

func (e *encoder) encode(m *mapi.Message) (*blob, error) {
	if m == nil {
		return nil, errors.New("tnef: no message")
	}
	// Collect the messages outermost first, then write them innermost first.
	nodes := []*node{{m: m, parent: -1}}
	// Every node is written and held, also when it is one message object
	// attached again.
	seen := map[*mapi.Message]bool{m: true}
	repeated := e.cfg.limits.MaxRepeatedBytes
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		attachments, err := n.m.AttachmentTable()
		if err != nil {
			return nil, err
		}
		n.attachments = attachments
		for k, a := range attachments {
			n.children = append(n.children, -1)
			if !a.HasMessage() {
				continue
			}
			path := join(n.path, "attachment "+strconv.Itoa(k))
			if n.depth >= e.cfg.limits.MaxDepth {
				e.lose(path, mapi.PidTagAttachDataObject, item.LossDropped, "embedded message left out: nested too deep")
				continue
			}
			if len(nodes) >= e.cfg.limits.MaxMessages {
				e.lose(path, mapi.PidTagAttachDataObject, item.LossDropped, "embedded message left out: the stream holds too many messages")
				continue
			}
			child, err := a.Message()
			if err != nil {
				return nil, err
			}
			if child == nil {
				continue
			}
			if within(nodes, i, child) {
				e.lose(path, mapi.PidTagAttachDataObject, item.LossDropped, "embedded message left out: it is attached to itself")
				continue
			}
			if seen[child] {
				size := mapisize.Of(child)
				if size > repeated {
					e.lose(path, mapi.PidTagAttachDataObject, item.LossDropped, "embedded message left out: it is attached too many times")
					continue
				}
				repeated -= size
			}
			seen[child] = true
			n.children[k] = len(nodes)
			nodes = append(nodes, &node{m: child, path: path, parent: i, depth: n.depth + 1})
		}
	}
	for i := len(nodes) - 1; i >= 0; i-- {
		if err := e.stream(nodes, nodes[i]); err != nil {
			return nil, err
		}
	}
	return &nodes[0].stream, nil
}

// streamPage is the code page of one stream and its encoding.
type streamPage struct {
	n   int
	enc charset.Encoding
}

func pageOf(o *mapi.Object) streamPage {
	n, _ := o.CodePage()
	enc, ok := charset.CodePage(n)
	if !ok || mapi.IsUnicodeCodePage(n) {
		enc, _ = charset.CodePage(1252)
		n = 1252
	}
	return streamPage{n, enc}
}

// encodable returns the text of a string property in the code page, when that
// holds it.
func (p streamPage) encodable(o *mapi.Object, id mapi.ID) ([]byte, bool) {
	s, ok := o.String(id)
	if !ok {
		return nil, false
	}
	b, issues := p.enc.Encode(s)
	return b, len(issues) == 0
}

func (e *encoder) stream(nodes []*node, n *node) error {
	s, m := &n.stream, n.m
	page := pageOf(&m.Object)
	s.u32(signature)
	s.u16(e.cfg.key)
	if err := s.simple(LevelMessage, AttTnefVersion, binary.LittleEndian.AppendUint32(nil, version)); err != nil {
		return err
	}
	cp := binary.LittleEndian.AppendUint32(nil, uint32(page.n))
	if err := s.simple(LevelMessage, AttOemCodepage, append(cp, 0, 0, 0, 0)); err != nil {
		return err
	}
	if err := e.legacy(s, &m.Object, page, n.depth == 0); err != nil {
		return err
	}
	recipients, err := m.RecipientTable()
	if err != nil {
		return err
	}
	if !e.cfg.noRecipients && m.RecipientsIncomplete() {
		e.losses = append(e.losses, item.Loss{Family: item.FamilyMAPI, Name: "recipients", Path: lossPath(n.path),
			Kind: item.LossDropped, Code: mapi.DefectRecipientsIncomplete, Reason: "not every recipient was read"})
	}
	if len(recipients) > 0 && (n.depth > 0 || !e.cfg.noRecipients) {
		var rows blob
		rows.u32(uint32(len(recipients)))
		for i, r := range recipients {
			props, err := e.list(&r.Object, page, join(n.path, "recipient "+strconv.Itoa(i)), nil)
			if err != nil {
				return err
			}
			rows.append(props)
		}
		if err := s.attribute(LevelMessage, AttRecipTable, &rows); err != nil {
			return err
		}
	}
	props, err := e.list(&m.Object, page, n.path, nil)
	if err != nil {
		return err
	}
	if err := s.attribute(LevelMessage, AttMsgProps, props); err != nil {
		return err
	}
	for k, a := range n.attachments {
		var child *blob
		if c := n.children[k]; c >= 0 {
			child = &nodes[c].stream
		}
		if err := e.attachment(s, a, child, page, join(n.path, "attachment "+strconv.Itoa(k))); err != nil {
			return err
		}
		if child != nil {
			*child = blob{}
		}
	}
	// A limit left part of the message out when it was read; reading its
	// parts may be what found that.
	if slices.ContainsFunc(m.Defects(), func(d item.Defect) bool { return d.Code == DefectLimitReached }) {
		e.losses = append(e.losses, item.Loss{Family: item.FamilyMAPI, Name: "message", Path: lossPath(n.path),
			Kind: item.LossDropped, Code: DefectLimitReached, Reason: "the message was read short of a limit"})
	}
	return nil
}

func dateRecord(t time.Time) []byte {
	var b []byte
	for _, v := range []int{t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), int(t.Weekday())} {
		b = binary.LittleEndian.AppendUint16(b, uint16(v))
	}
	return b
}

func (e *encoder) dates(s *blob, o *mapi.Object, level Level, id AttributeID, property mapi.ID) error {
	t, ok := o.Time(property)
	if !ok || t.Year() < 1601 {
		return nil
	}
	return s.simple(level, id, dateRecord(t))
}

func (e *encoder) text(s *blob, o *mapi.Object, page streamPage, level Level, id AttributeID, property mapi.ID) error {
	b, ok := page.encodable(o, property)
	if !ok || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	return s.simple(level, id, append(b, 0))
}

// legacy writes the message attributes that stand for properties. Sender
// attributes are not written: the properties carry the sender whole.
func (e *encoder) legacy(s *blob, o *mapi.Object, page streamPage, outer bool) error {
	steps := []func() error{
		func() error { return e.text(s, o, page, LevelMessage, AttMessageClass, mapi.PidTagMessageClass) },
		func() error {
			return e.text(s, o, page, LevelMessage, AttOriginalMessageClass, mapi.PidTagOriginalMessageClass)
		},
		func() error {
			// An attached message's subject is in its properties (MS-OXTNEF
			// section 2.2.3.5).
			if !outer {
				return nil
			}
			return e.text(s, o, page, LevelMessage, AttSubject, mapi.PidTagSubject)
		},
		func() error { return e.dates(s, o, LevelMessage, AttDateSent, mapi.PidTagClientSubmitTime) },
		func() error { return e.dates(s, o, LevelMessage, AttDateRecd, mapi.PidTagMessageDeliveryTime) },
		func() error { return e.dates(s, o, LevelMessage, AttDateModified, mapi.PidTagLastModificationTime) },
		func() error { return e.dates(s, o, LevelMessage, AttDateStart, mapi.PidTagStartDate) },
		func() error { return e.dates(s, o, LevelMessage, AttDateEnd, mapi.PidTagEndDate) },
		func() error {
			v, ok := o.Int32(mapi.PidTagImportance)
			if !ok || v < 0 || v > 2 {
				return nil
			}
			return s.simple(LevelMessage, AttPriority, binary.LittleEndian.AppendUint16(nil, uint16(3-v)))
		},
		func() error {
			flags, ok := o.Int32(mapi.PidTagMessageFlags)
			if !ok {
				return nil
			}
			var status byte
			for _, m := range statusBits {
				if flags&m.flag != 0 {
					status |= m.status
				}
			}
			if flags&flagUnmodified == 0 {
				status |= statusModified
			}
			return s.simple(LevelMessage, AttMessageStatus, []byte{status, 0, 0, 0})
		},
		func() error {
			key, ok := o.Binary(mapi.PidTagSearchKey)
			if !ok || len(key) == 0 {
				return nil
			}
			text := strings.ToUpper(hex.EncodeToString(key))
			return s.simple(LevelMessage, AttMessageID, append([]byte(text), 0))
		},
		func() error {
			v, ok := o.Int32(mapi.PidTagOwnerAppointmentId)
			if !ok {
				return nil
			}
			return s.simple(LevelMessage, AttAidOwner, binary.LittleEndian.AppendUint32(nil, uint32(v)))
		},
		func() error {
			v, ok := o.Bool(mapi.PidTagResponseRequested)
			if !ok {
				return nil
			}
			data := []byte{0, 0}
			if v {
				data[0] = 1
			}
			return s.simple(LevelMessage, AttRequestRes, data)
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) attachment(s *blob, a *mapi.Attachment, child *blob, page streamPage, path string) error {
	o := &a.Object
	method := a.Method()
	rend := []byte{1, 0}
	if method == mapi.AttachOLE {
		rend[0] = 2
	}
	position, ok := o.Int32(mapi.PidTagRenderingPosition)
	if !ok {
		position = -1
	}
	rend = binary.LittleEndian.AppendUint32(rend, uint32(position))
	rend = append(rend, 0xFF, 0xFF, 0xFF, 0xFF) // no rendering size
	flags := uint32(0)
	if b, ok := o.Binary(mapi.PidTagAttachEncoding); ok && bytes.Equal(b, macBinary) {
		flags = 1
	}
	if err := s.simple(LevelAttachment, AttAttachRendData, binary.LittleEndian.AppendUint32(rend, flags)); err != nil {
		return err
	}
	// Data held by value goes in attAttachData, that of embedded messages and
	// OLE objects in the property list (MS-OXTNEF section 2.2.3.8).
	skip := map[mapi.ID]bool{}
	p, ok := o.Props.Get(mapi.PidTagAttachDataBinary)
	switch {
	case a.Missing:
		e.losses = append(e.losses, item.Loss{Family: item.FamilyMAPI, Name: lossName(mapi.PidTagAttachDataBinary), Path: lossPath(path),
			Kind: item.LossDropped, Code: CodeAttachmentIncomplete, Reason: "the data is not there"})
	case ok && p.Type() == mapi.TypeBinary && p.Count() > 0 && item.Incomplete(p.Value(0)):
		e.losses = append(e.losses, item.Loss{Family: item.FamilyMAPI, Name: lossName(mapi.PidTagAttachDataBinary), Path: lossPath(path),
			Kind: item.LossApproximated, Code: CodeAttachmentIncomplete, Reason: "part of the data is not there"})
	}
	if ok && p.Type() == mapi.TypeBinary && child == nil &&
		method != mapi.AttachEmbeddedMessage && method != mapi.AttachOLE {
		var data blob
		if err := data.value(p, 0); err != nil {
			return err
		}
		if err := s.attribute(LevelAttachment, AttAttachData, &data); err != nil {
			return err
		}
		skip[mapi.PidTagAttachDataBinary] = true
	}
	if err := e.text(s, o, page, LevelAttachment, AttAttachTitle, mapi.PidTagAttachLongFilename); err != nil {
		return err
	}
	if b, ok := o.Binary(mapi.PidTagAttachRendering); ok {
		if err := s.simple(LevelAttachment, AttAttachMetaFile, b); err != nil {
			return err
		}
	}
	if err := e.dates(s, o, LevelAttachment, AttAttachCreateDate, mapi.PidTagCreationTime); err != nil {
		return err
	}
	if err := e.dates(s, o, LevelAttachment, AttAttachModifyDate, mapi.PidTagLastModificationTime); err != nil {
		return err
	}
	if err := e.text(s, o, page, LevelAttachment, AttAttachTransportName, mapi.PidTagAttachTransportName); err != nil {
		return err
	}
	if a.Storage != nil {
		e.lose(path, mapi.PidTagAttachDataObject, item.LossDropped, "TNEF cannot carry an attached storage")
	}
	var object *blob
	if a.HasMessage() || a.Storage != nil {
		skip[mapi.PidTagAttachDataObject] = true
		if child != nil {
			object = &blob{}
			object.add([]byte(iidMessage))
			object.append(child)
		}
	}
	props, err := e.list(o, page, path, &listExtra{skip: skip, object: object})
	if err != nil {
		return err
	}
	return s.attribute(LevelAttachment, AttAttachment, props)
}

// value adds value i of a property.
func (b *blob) value(p mapi.Property, i int) error {
	if p.Lazy() {
		if c := p.Value(i); c != nil {
			return b.content(c)
		}
	}
	v, err := p.BytesAt(i)
	b.add(v)
	return err
}

type listExtra struct {
	skip   map[mapi.ID]bool
	object *blob // the value of PidTagAttachDataObject
}

// list encodes the properties of an object (MS-OXTNEF section 2.1.3.4).
func (e *encoder) list(o *mapi.Object, page streamPage, path string, extra *listExtra) (*blob, error) {
	var body blob
	count := uint32(0)
	own, _ := o.CodePage()
	for p := range o.Props.All() {
		if extra != nil && p.Name == nil && extra.skip[p.ID()] {
			continue
		}
		one, ok, err := e.property(o, p, own, page, path)
		if err != nil {
			return nil, err
		}
		if ok {
			body.append(one)
			count++
		}
	}
	if extra != nil && extra.object != nil {
		body.u16(uint16(mapi.TypeObject))
		body.u16(uint16(mapi.PidTagAttachDataObject))
		body.u32(1)
		body.u32(uint32(extra.object.n))
		n := extra.object.n
		body.append(extra.object)
		body.pad(n)
		count++
	}
	out := &blob{}
	out.u32(count)
	out.append(&body)
	return out, nil
}

// transcoded returns an 8-bit string property whose object has another code
// page than the stream, in a form the stream can hold.
func (e *encoder) transcoded(o *mapi.Object, p mapi.Property, page streamPage, path string) (mapi.Property, error) {
	t := mapi.TypeString8
	var narrowed, wide [][]byte
	for i := range p.Count() {
		v, err := p.BytesAt(i)
		if err != nil {
			return p, err
		}
		s, _ := o.Text(mapi.NewProperty(p.Key(), mapi.TypeString8, v), 0)
		b, issues := page.enc.Encode(s)
		if len(issues) > 0 {
			t = mapi.TypeUnicode
		}
		narrowed = append(narrowed, b)
		var w []byte
		for _, u := range utf16.Encode([]rune(s)) {
			w = binary.LittleEndian.AppendUint16(w, u)
		}
		wide = append(wide, w)
	}
	values := narrowed
	if t == mapi.TypeUnicode {
		values = wide
		e.lose(path, p.Key(), item.LossApproximated, "written as Unicode: the code page of the stream cannot hold it")
	}
	var out mapi.Property
	if p.Type().Multi() {
		out = mapi.NewMultiProperty(p.Key(), t|mapi.TypeMulti, values...)
	} else {
		var v []byte
		if len(values) > 0 {
			v = values[0]
		}
		out = mapi.NewProperty(p.Key(), t, v)
	}
	out.Tag = mapi.MakeTag(p.ID(), out.Type())
	out.Name = p.Name
	return out, nil
}

// carried reports whether the reader knows the size of values of the type.
func carried(t mapi.PropType) bool {
	switch element := t.Element(); element {
	case mapi.TypeString8, mapi.TypeUnicode, mapi.TypeBinary:
		return true
	case mapi.TypeObject, mapi.TypeNull, mapi.TypeUnspecified:
		return !t.Multi()
	default:
		return element.FixedSize() > 0
	}
}

// property encodes one property, or records why it cannot.
func (e *encoder) property(o *mapi.Object, p mapi.Property, own int, page streamPage, path string) (*blob, bool, error) {
	t, element := p.Type(), p.Type().Element()
	drop := func(reason string) (*blob, bool, error) {
		e.lose(path, p.Key(), item.LossDropped, reason)
		return nil, false, nil
	}
	switch {
	case element == mapi.TypeServerID || element == mapi.TypeRestriction || element == mapi.TypeRuleAction:
		return drop("TNEF cannot carry the type " + element.String())
	case !carried(t):
		return drop("TNEF cannot carry the type " + t.String())
	case p.Name == nil && p.ID().Named():
		return drop("a named property without its name")
	}
	if element == mapi.TypeString8 && own != page.n {
		var err error
		if p, err = e.transcoded(o, p, page, path); err != nil {
			return nil, false, err
		}
		t, element = p.Type(), p.Type().Element()
	}
	id := p.ID()
	if p.Name != nil {
		var ok bool
		if id, ok = e.named[*p.Name]; !ok {
			if len(e.named) >= 0x7FFF {
				return drop("too many named properties")
			}
			id = mapi.ID(0x8000 + len(e.named))
			e.named[*p.Name] = id
		}
	}
	b := &blob{}
	b.u16(uint16(t))
	b.u16(uint16(id))
	if n := p.Name; n != nil {
		b.add(n.Set[:])
		if n.Name == "" {
			b.u32(0)
			b.u32(n.LID)
		} else {
			var text []byte
			for _, u := range utf16.Encode([]rune(n.Name)) {
				text = binary.LittleEndian.AppendUint16(text, u)
			}
			text = append(text, 0, 0)
			b.u32(1)
			b.u32(uint32(len(text)))
			b.add(text)
			b.pad(int64(len(text)))
		}
	}
	if element == mapi.TypeNull || element == mapi.TypeUnspecified {
		return b, true, nil
	}
	var terminator []byte
	variable := false
	switch element {
	case mapi.TypeString8:
		variable, terminator = true, []byte{0}
	case mapi.TypeUnicode:
		variable, terminator = true, []byte{0, 0}
	case mapi.TypeBinary, mapi.TypeObject:
		variable = true
	}
	count := 1
	if t.Multi() {
		count = p.Count()
	}
	if variable || t.Multi() {
		b.u32(uint32(count))
	}
	for i := range count {
		var v blob
		if err := v.value(p, i); err != nil {
			return nil, false, err
		}
		if variable {
			v.add(terminator)
			if v.n > math.MaxUint32 {
				return drop("the value is too long")
			}
			b.u32(uint32(v.n))
			n := v.n
			b.append(&v)
			b.pad(n)
			continue
		}
		size := int64(element.FixedSize())
		if element == mapi.TypeBoolean {
			raw, err := p.BytesAt(i)
			if err != nil || len(raw) == 0 {
				return drop("the value has the wrong size")
			}
			v = blob{}
			v.add([]byte{raw[0], 0})
			size = 2
		}
		if v.n != size {
			return drop("the value has the wrong size")
		}
		b.append(&v)
		b.pad(size)
	}
	return b, true, nil
}
