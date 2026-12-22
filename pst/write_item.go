package pst

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// The defects a writer records: what of an item it added, changed or left out.
// Each code is recorded once.
const (
	// DefectPropertyAdded: a property a store needs was not on the item.
	DefectPropertyAdded item.Code = "property-added"
	// DefectPropertyAdjusted: a property was written with another value or type.
	DefectPropertyAdjusted item.Code = "property-adjusted"
	// DefectNamedPropertyUnmapped: a property in the named range has no name.
	DefectNamedPropertyUnmapped item.Code = "named-property-unmapped"
	// DefectNamedPropertyLimit: the store holds no more property names.
	DefectNamedPropertyLimit item.Code = "named-property-limit"
	// DefectDuplicateProperty: a property is there twice. The first is kept.
	DefectDuplicateProperty item.Code = "duplicate-property"
	// DefectUnsupportedType: a property's type or size cannot be stored, or an
	// attached object is neither bytes nor a message.
	DefectUnsupportedType item.Code = "unsupported-type"
	// DefectTooManyChildren: recipients, attachments or table columns beyond
	// what a message holds.
	DefectTooManyChildren item.Code = "too-many-children"
)

const (
	maxChildren = 1<<16 - 1
	// maxNames is the named range less its last identifier, and the two names
	// a map may need to have something in every stream.
	maxNames = 0x7fff - 2
	// maxDepth is the most levels of embedded messages a writer can be set to.
	maxDepth = 1000
	// maxRowValue is the longest value copied into a table row.
	maxRowValue = 1 << 16
)

// The properties a writer treats by their identifiers.
const (
	pidMessageClass    = 0x001a
	pidSubject         = 0x0037
	pidSubmitTime      = 0x0039
	pidRecipientType   = 0x0c15
	pidDisplayBcc      = 0x0e02
	pidDisplayCc       = 0x0e03
	pidDisplayTo       = 0x0e04
	pidMessageFlags    = 0x0e07
	pidMessageSize     = 0x0e08
	pidMessageStatus   = 0x0e17
	pidAttachSize      = 0x0e20
	pidDisplayName     = 0x3001
	pidCreationTime    = 0x3007
	pidModifiedTime    = 0x3008
	pidSearchKey       = 0x300b
	pidAttachData      = 0x3701
	pidAttachMethod    = 0x3705
	pidRenderingPos    = 0x370b
	pidMessageCodePage = 0x3ffd

	flagRead          = 0x01
	flagHasAttachment = 0x10
)

// field is a property ready to be written.
type field struct {
	id    uint16
	t     mapi.PropType
	value item.Content // nil when empty
}

func bytesField(id uint16, t mapi.PropType, b []byte) field { return field{id, t, item.Bytes(b)} }

func int32Field(id uint16, v int32) field {
	return bytesField(id, mapi.TypeInt32, le.AppendUint32(nil, uint32(v)))
}

func timeField(id uint16, v time.Time) field {
	return bytesField(id, mapi.TypeTime, le.AppendUint64(nil, mapi.FileTime(v)))
}

func textField(id uint16, s string) field { return bytesField(id, mapi.TypeUnicode, utf16le(s)) }

func utf16le(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// fields is the properties of one object, in the order given, one of each
// identifier.
type fields struct {
	list []field
	at   map[uint16]int
}

func newFields() *fields { return &fields{at: map[uint16]int{}} }

func (f *fields) get(id uint16) (field, bool) {
	i, ok := f.at[id]
	if !ok {
		return field{}, false
	}
	return f.list[i], true
}

func (f *fields) set(v field) {
	if i, ok := f.at[v.id]; ok {
		f.list[i] = v
		return
	}
	f.at[v.id] = len(f.list)
	f.list = append(f.list, v)
}

// short returns the value of a property of at most maxRowValue bytes.
func (f field) short() ([]byte, bool, error) {
	if f.value == nil {
		return nil, true, nil
	}
	n, err := f.value.Size()
	if err != nil || n > maxRowValue {
		return nil, false, err
	}
	r, err := f.value.Open()
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	b := make([]byte, n)
	_, err = io.ReadFull(r, b)
	return b, err == nil, err
}

// nameTable gives named properties their identifiers in a store, from 0x8000
// in the order they are first seen.
type nameTable struct {
	ids   map[mapi.PropertyName]uint16
	names []mapi.PropertyName
	// base is the number of indexes a file being edited already uses; names
	// holds those given since.
	base int
}

func (t *nameTable) id(n mapi.PropertyName, limit int) (uint16, bool) {
	if id, ok := t.ids[n]; ok {
		return id, true
	}
	if t.base+len(t.names) >= limit {
		return 0, false
	}
	if t.ids == nil {
		t.ids = map[mapi.PropertyName]uint16{}
	}
	id := uint16(0x8000 + t.base + len(t.names))
	t.ids[n], t.names = id, append(t.names, n)
	return id, true
}

// itemWriter writes messages and their parts as blocks. It is what a new store
// and a changed one have in common.
type itemWriter struct {
	blocks *ndb.BlockBuilder
	names  nameTable
	// newNID gives the node identifier of the next message or attachment of a
	// type.
	newNID func(ndb.NIDType) ndb.NID
	// useSubnode records the highest index of a value subnode used.
	useSubnode func(ndb.NID)

	required  bool
	timestamp time.Time
	depth     int // levels of embedded messages kept
	report    func(item.Code)
}

// subnodes counts the subnodes made within one node.
type subnodes struct {
	w *itemWriter
	n uint32
}

func (s *subnodes) next() ndb.NID {
	s.n++
	id := ndb.NID(s.n<<5) | ndb.NID(ndb.NIDTypeLTP)
	if s.w.useSubnode != nil {
		s.w.useSubnode(id)
	}
	return id
}

// convert turns an object's properties into the form a store holds them in.
// Names are given identifiers, and what cannot be stored is reported and left
// out.
func (w *itemWriter) convert(o *mapi.Object, skipData bool) (*fields, error) {
	out := newFields()
	for p := range o.Props.All() {
		var id uint16
		switch {
		case p.Name != nil:
			var ok bool
			if id, ok = w.names.id(*p.Name, maxNames); !ok {
				w.report(DefectNamedPropertyLimit)
				continue
			}
		case p.ID() >= 0x8000:
			w.report(DefectNamedPropertyUnmapped)
			continue
		default:
			id = uint16(p.ID())
		}
		t := p.Type()
		if id == ltp.ColumnRowID || id == ltp.ColumnRowVersion || skipData && id == pidAttachData {
			continue
		}
		if _, ok := out.get(id); ok {
			w.report(DefectDuplicateProperty)
			continue
		}
		value, size, err := stored(p)
		if err != nil {
			return nil, err
		}
		// An object is written by whoever holds what it refers to.
		if t == mapi.TypeObject || !ltp.Storable(t, size) {
			w.report(DefectUnsupportedType)
			continue
		}
		out.set(field{id, t, value})
	}
	return out, nil
}

// stored returns a property's value as a store holds it, and its length.
func stored(p mapi.Property) (item.Content, int64, error) {
	t := p.Type()
	if !t.Multi() {
		v := p.Value(0)
		if v == nil {
			return nil, 0, nil
		}
		n, err := v.Size()
		return v, n, err
	}
	if p.Count() == 0 {
		return nil, 0, nil
	}
	// Fixed-size values are packed; others follow a count and the offset of
	// each (MS-PST section 2.3.3.4).
	var values [][]byte
	total := 0
	for i := range p.Count() {
		b, err := p.BytesAt(i)
		if err != nil {
			return nil, 0, err
		}
		values = append(values, b)
		total += len(b)
	}
	var out []byte
	if n := t.Element().FixedSize(); n > 0 {
		for _, v := range values {
			if len(v) != n {
				// A size no type takes, so that it is reported.
				return nil, -1, nil
			}
		}
	} else {
		at := 4 + 4*len(values)
		out = le.AppendUint32(make([]byte, 0, at+total), uint32(len(values)))
		for _, v := range values {
			out = le.AppendUint32(out, uint32(at))
			at += len(v)
		}
	}
	for _, v := range values {
		out = append(out, v...)
	}
	return item.Bytes(out), int64(len(out)), nil
}

// unicodeFields rewrites the 8-bit strings that the tables hold as Unicode,
// which would otherwise leave their columns empty.
func (w *itemWriter) unicodeFields(o *mapi.Object, f *fields, columns []mapi.Tag) error {
	for i, v := range f.list {
		if v.t != mapi.TypeString8 || !hasColumn(columns, mapi.MakeTag(mapi.ID(v.id), mapi.TypeUnicode)) {
			continue
		}
		b, ok, err := v.short()
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		s, _ := o.Text(mapi.NewProperty(mapi.ID(v.id), mapi.TypeString8, b), 0)
		f.list[i] = textField(v.id, s)
		w.report(DefectPropertyAdjusted)
	}
	return nil
}

// add sets a property the item lacks, when required properties are wanted.
func (w *itemWriter) add(f *fields, v field) {
	if _, ok := f.get(v.id); !ok && w.required {
		f.set(v)
		w.report(DefectPropertyAdded)
	}
}

// written is a message or attachment as it was written.
type written struct {
	data, sub ndb.BID
	// size is the bytes in the data trees of the node and all its subnodes.
	size int64
	// fields are the properties of the node, for the rows of tables.
	fields *fields
}

// finishTable finishes a table that is a subnode, returning its entry and the
// bytes of its data.
func (w *itemWriter) finishTable(t *ltp.TableBuilder, nid ndb.NID) (ndb.Subnode, int64, error) {
	n, err := t.Finish()
	if err != nil {
		return ndb.Subnode{}, 0, err
	}
	sub, err := w.blocks.Subnodes(n.Subnodes)
	return ndb.Subnode{NID: nid, Data: n.Data, Sub: sub}, n.Length, err
}

// message writes a message and everything under it. nid is its node, which the
// search key is made from, and depth the number of messages it is embedded in.
func (w *itemWriter) message(m *mapi.Message, nid ndb.NID, depth int) (written, error) {
	var out written
	recipients, err := m.RecipientTable()
	if err != nil {
		return out, err
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		return out, err
	}
	if len(recipients) > maxChildren {
		recipients = recipients[:maxChildren]
		w.report(DefectTooManyChildren)
	}
	if len(attachments) > maxChildren {
		attachments = attachments[:maxChildren]
		w.report(DefectTooManyChildren)
	}
	f, err := w.convert(&m.Object, false)
	if err != nil {
		return out, err
	}
	if err := w.unicodeFields(&m.Object, f, contentsColumns); err != nil {
		return out, err
	}
	var subs []ndb.Subnode
	node := &subnodes{w: w}

	table, size, display, err := w.recipients(recipients)
	if err != nil {
		return out, err
	}
	subs = append(subs, table)
	below := size

	entries, size, err := w.attachments(attachments, depth)
	if err != nil {
		return out, err
	}
	subs = append(subs, entries...)
	below += size
	hasAttachments := len(entries) > 0

	if err := w.requiredFields(f, m, nid, display, hasAttachments); err != nil {
		return out, err
	}
	carried, hadSize := f.get(pidMessageSize)

	pc := ltp.NewPropertyBuilder(w.blocks, node.next)
	for _, v := range f.list {
		if v.id == pidMessageSize {
			continue
		}
		if err := pc.Set(v.id, v.t, v.value); err != nil {
			return out, err
		}
	}
	// The size of the value subnodes counts too, and Finish knows them.
	if hadSize || w.required {
		if err := pc.SetTotalSize(pidMessageSize, below); err != nil {
			return out, err
		}
	}
	n, err := pc.Finish()
	if err != nil {
		return out, err
	}
	out.size = below + n.Length
	if hadSize || w.required {
		size := int32Field(pidMessageSize, int32(min(out.size, 1<<31-1)))
		if hadSize {
			have, _, err := carried.short()
			if err != nil {
				return out, err
			}
			want, _, _ := size.short()
			if carried.t != mapi.TypeInt32 || !bytes.Equal(have, want) {
				w.report(DefectPropertyAdjusted)
			}
		} else {
			w.report(DefectPropertyAdded)
		}
		f.set(size)
	}
	out.data, out.fields = n.Data, f
	out.sub, err = w.blocks.Subnodes(append(subs, n.Subnodes...))
	return out, err
}

// requiredFields adds what MS-PST says every message has, and keeps the
// message class and the attachment flag right.
func (w *itemWriter) requiredFields(f *fields, m *mapi.Message, nid ndb.NID, display [4]string, hasAttachments bool) error {
	w.add(f, textField(pidMessageClass, "IPM.Note"))
	var flags int32
	if hasAttachments {
		flags = flagHasAttachment
	}
	if have, ok := f.get(pidMessageFlags); ok && have.t == mapi.TypeInt32 {
		b, _, err := have.short()
		if err != nil {
			return err
		}
		old := int32(le.Uint32(b))
		if v := old&^flagHasAttachment | flags; v != old {
			f.set(int32Field(pidMessageFlags, v))
			w.report(DefectPropertyAdjusted)
		}
	} else {
		w.add(f, int32Field(pidMessageFlags, flags))
	}
	w.add(f, int32Field(pidMessageStatus, 0))
	for kind, id := range [4]uint16{0, pidDisplayTo, pidDisplayCc, pidDisplayBcc} {
		if id != 0 && display[kind] != "" {
			w.add(f, textField(id, display[kind]))
		}
	}
	when := w.timestamp
	if t, ok := m.Time(mapi.ID(pidModifiedTime)); ok {
		when = t
	} else if t, ok := m.Time(mapi.ID(pidSubmitTime)); ok {
		when = t
	}
	w.add(f, timeField(pidCreationTime, when))
	w.add(f, timeField(pidModifiedTime, when))
	if _, ok := f.get(pidSearchKey); !ok && w.required {
		subject, _ := m.String(mapi.ID(pidSubject))
		name, _ := m.String(mapi.ID(pidMessageClass))
		h := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%s", nid, name, subject))
		w.add(f, bytesField(pidSearchKey, mapi.TypeBinary, h[:16]))
	}
	// A reader needs a code page for the 8-bit strings that stay.
	if _, ok := f.get(pidMessageCodePage); !ok && slices.ContainsFunc(f.list, func(v field) bool {
		return v.t.Element() == mapi.TypeString8
	}) {
		if cp, _ := m.CodePage(); cp > 0 {
			f.set(int32Field(pidMessageCodePage, int32(cp)))
			w.report(DefectPropertyAdded)
		}
	}
	return nil
}

// cells returns the cells a row of a table takes from an object's properties.
func cells(columns []ltp.Column, f *fields) ([]ltp.Cell, error) {
	var out []ltp.Cell
	for i, c := range columns {
		v, ok := f.get(c.ID)
		if !ok || v.t != c.Type {
			continue
		}
		b, ok, err := v.short()
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, ltp.Cell{Column: i, Value: item.Bytes(b)})
		}
	}
	return out, nil
}

// recipients writes the recipient table, and returns the display lists by
// recipient type.
func (w *itemWriter) recipients(list []*mapi.Recipient) (ndb.Subnode, int64, [4]string, error) {
	var display [4]string
	var names [4][]string
	columns := slices.Clone(recipientColumns)
	have := map[mapi.Tag]bool{}
	for _, t := range columns {
		have[t] = true
	}
	rows := make([]*fields, len(list))
	for i, r := range list {
		f, err := w.convert(&r.Object, false)
		if err != nil {
			return ndb.Subnode{}, 0, display, err
		}
		if err := w.unicodeFields(&r.Object, f, recipientColumns); err != nil {
			return ndb.Subnode{}, 0, display, err
		}
		// A table with a recipient of no type is measured wrongly by Outlook's
		// repair tool.
		w.add(f, int32Field(pidRecipientType, 1))
		kept := f.list[:0]
		for _, v := range f.list {
			t := mapi.MakeTag(mapi.ID(v.id), v.t)
			if !have[t] {
				if len(columns) >= 253 {
					w.report(DefectTooManyChildren)
					continue
				}
				have[t] = true
				columns = append(columns, t)
			}
			kept = append(kept, v)
		}
		rows[i] = &fields{list: kept, at: map[uint16]int{}}
		for j, v := range kept {
			rows[i].at[v.id] = j
		}
		if kind := int(r.Type()); kind > 0 && kind < 4 {
			names[kind] = append(names[kind], r.DisplayName())
		}
	}
	for i := range names {
		display[i] = strings.Join(names[i], "; ")
	}
	node := &subnodes{w: w}
	t, err := ltp.NewTableBuilder(w.blocks, columns, ltp.TableOptions{Ascending: true, NextSubnode: node.next})
	if err != nil {
		return ndb.Subnode{}, 0, display, err
	}
	for i, f := range rows {
		// A recipient's values are whole, however long.
		var row []ltp.Cell
		for j, c := range t.Columns() {
			if v, ok := f.get(c.ID); ok && v.t == c.Type {
				row = append(row, ltp.Cell{Column: j, Value: v.value})
			}
		}
		// Rows are numbered from one: Outlook's repair tool takes a row
		// numbered zero for damage and rebuilds the table. The row identifier
		// (TCROWID, MS-PST section 2.3.4.3.1) is otherwise free.
		if err := t.AddRow(uint32(i)+1, row); err != nil {
			return ndb.Subnode{}, 0, display, err
		}
	}
	sub, size, err := w.finishTable(t, nidRecipientTable)
	return sub, size, display, err
}

// attachments writes the attachments of a message and their table, returning
// the subnodes of the message that they are.
func (w *itemWriter) attachments(list []*mapi.Attachment, depth int) ([]ndb.Subnode, int64, error) {
	var subs []ndb.Subnode
	var total int64
	var table *ltp.TableBuilder
	node := &subnodes{w: w}
	for _, a := range list {
		if a.HasMessage() && depth >= w.depth {
			w.report(DefectEmbeddingTooDeep)
			continue
		}
		nid := w.newNID(ndb.NIDTypeAttachment)
		out, err := w.attachment(a, depth)
		if err != nil {
			return nil, 0, err
		}
		subs = append(subs, ndb.Subnode{NID: nid, Data: out.data, Sub: out.sub})
		total += out.size
		if table == nil {
			table, err = ltp.NewTableBuilder(w.blocks, attachmentColumns, ltp.TableOptions{Ascending: true, NextSubnode: node.next})
			if err != nil {
				return nil, 0, err
			}
		}
		row, err := cells(table.Columns(), out.fields)
		if err != nil {
			return nil, 0, err
		}
		if err := table.AddRow(uint32(nid), row); err != nil {
			return nil, 0, err
		}
	}
	if table == nil {
		return nil, 0, nil
	}
	sub, size, err := w.finishTable(table, nidAttachmentTable)
	return append(subs, sub), total + size, err
}

func (w *itemWriter) attachment(a *mapi.Attachment, depth int) (written, error) {
	var out written
	embedded := a.HasMessage()
	f, err := w.convert(&a.Object, embedded)
	if err != nil {
		return out, err
	}
	if err := w.unicodeFields(&a.Object, f, attachmentColumns); err != nil {
		return out, err
	}
	node := &subnodes{w: w}
	var inner ndb.Subnode
	var innerSize int64
	method := int32(1)
	if embedded {
		method = 5
		m, err := a.Message()
		if err != nil {
			return out, err
		}
		if m == nil {
			return out, errors.New("pst: an attached message is missing")
		}
		nid := w.newNID(ndb.NIDTypeNormalMessage)
		msg, err := w.message(m, nid, depth+1)
		if err != nil {
			return out, err
		}
		inner, innerSize = ndb.Subnode{NID: nid, Data: msg.data, Sub: msg.sub}, msg.size
	} else if a.Storage != nil {
		w.report(DefectUnsupportedType)
	}
	w.add(f, int32Field(pidAttachMethod, method))
	w.add(f, int32Field(pidRenderingPos, -1))

	// The attachment's size is that of its values, this one's four bytes among
	// them, and an embedded message whole. Outlook's repair tool reports any
	// other figure.
	size := innerSize + 4
	for _, v := range f.list {
		if v.id != pidAttachSize && v.value != nil {
			n, err := v.value.Size()
			if err != nil {
				return out, err
			}
			size += n
		}
	}
	sized := int32Field(pidAttachSize, int32(min(size, 1<<31-1)))
	if _, ok := f.get(pidAttachSize); ok {
		f.set(sized)
	} else {
		w.add(f, sized)
	}

	pc := ltp.NewPropertyBuilder(w.blocks, node.next)
	for _, v := range f.list {
		if err := pc.Set(v.id, v.t, v.value); err != nil {
			return out, err
		}
	}
	var subs []ndb.Subnode
	if embedded {
		if err := pc.SetObject(pidAttachData, inner.NID, uint32(min(innerSize, 1<<31-1))); err != nil {
			return out, err
		}
		subs = append(subs, inner)
	}
	n, err := pc.Finish()
	if err != nil {
		return out, err
	}
	out.data, out.fields, out.size = n.Data, f, n.Length+innerSize
	out.sub, err = w.blocks.Subnodes(append(subs, n.Subnodes...))
	return out, err
}
