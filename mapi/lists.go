package mapi

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"time"
)

// MemberKind says what the entry ID of a distribution list member points to.
type MemberKind uint8

// The kinds.
const (
	// MemberUnknown is an entry ID this package does not know; its bytes are
	// kept.
	MemberUnknown MemberKind = iota
	// MemberOneOff holds its name and address in the entry ID.
	MemberOneOff
	// MemberContact is an address of a contact in the store.
	MemberContact
	// MemberList is another personal distribution list in the store.
	MemberList
	// MemberGALUser and MemberGALList are in the global address list.
	MemberGALUser
	MemberGALList
)

var memberNames = [...]string{"unknown", "one-off", "contact", "distribution-list", "gal-user", "gal-list"}

// String returns a lower-case name such as "one-off".
func (k MemberKind) String() string { return nameOf(memberNames[:], int(k)) }

// ListMember is one member of a personal distribution list.
type ListMember struct {
	Kind MemberKind
	// Name, AddressType and Address come from the member's one-off entry ID,
	// and are empty when the list holds none for it.
	Name, AddressType, Address string
	// SMTPAddress is the address when its type is SMTP.
	SMTPAddress string
	// ContactSlot says which electronic address of a contact is meant: 0 to 2
	// for the business, home and primary fax, 4 to 6 for the three email
	// addresses. It is -1 for other kinds.
	ContactSlot int
	// EntryID is the member's entry ID as stored.
	EntryID []byte
}

// DistributionList is what a personal distribution list says (MS-OXOCNTC
// section 2.2.2).
type DistributionList struct {
	Name    string
	Members []ListMember
}

// The provider identifier of a wrapped entry ID (MS-OXOCNTC section
// 2.2.2.2.4.1.1).
var wrappedProvider = GUID{0xC0, 0x91, 0xAD, 0xD3, 0x51, 0x9D, 0xCF, 0x11, 0xA4, 0xA9, 0x00, 0xAA, 0x00, 0x47, 0xFA, 0xA4}

// maxMembers bounds the members read from one list.
const maxMembers = 100_000

// DistributionList returns the view of a personal distribution list
// (IPM.DistList), and false for any other item. The member stream is read when
// there is one, and else the two multi-valued properties; a malformed entry is
// skipped, or kept as [MemberUnknown].
func (m *Message) DistributionList() (*DistributionList, bool) {
	if !m.classOneOf("IPM.DistList") {
		return nil, false
	}
	d := &DistributionList{Name: m.text(PidLidDistributionListName)}
	if d.Name == "" {
		d.Name = m.text(PidTagDisplayName)
	}
	decoder := m.Encoding()
	add := func(id, oneOff []byte) {
		d.Members = append(d.Members, listMember(id, oneOff, decoder))
	}
	if stream, ok := m.Binary(PidLidDistributionListStream); ok {
		readMemberStream(stream, add)
		return d, true
	}
	values := func(k Key) (out [][]byte) {
		if p, ok := m.Props.Find(k, TypeMulti|TypeBinary); ok {
			for i := range min(p.Count(), maxMembers) {
				b, _ := p.BytesAt(i)
				out = append(out, b)
			}
		}
		return out
	}
	oneOffs := values(PidLidDistributionListOneOffMembers)
	for i, id := range values(PidLidDistributionListMembers) {
		var one []byte
		if i < len(oneOffs) {
			one = oneOffs[i]
		}
		add(id, one)
	}
	return d, true
}

// readMemberStream reads PidLidDistributionListStream (MS-OXOCNTC section
// 2.2.2.2.4).
func readMemberStream(b []byte, add func(id, oneOff []byte)) {
	r := newBlobReader(b)
	r.take(12) // Versions and flags.
	count := r.u32()
	r.take(12) // Total sizes.
	sized := func() []byte {
		n := r.u32()
		if uint64(n) > uint64(r.left()) {
			r.failed = true
			return nil
		}
		return r.take(int(n))
	}
	for range min(count, maxMembers) {
		id := sized()
		one := sized()
		sized() // Extra member information, which is not used.
		if r.failed {
			return
		}
		add(id, one)
	}
}

func listMember(id, oneOff []byte, enc Decoder) ListMember {
	member := ListMember{ContactSlot: -1, EntryID: id}
	embedded := id
	if len(id) >= 21 && GUID(id[4:20]) == wrappedProvider {
		kind := id[20]
		embedded = id[21:]
		switch kind & 0x0F {
		case 0:
			member.Kind = MemberOneOff
		case 3:
			member.Kind, member.ContactSlot = MemberContact, int(kind>>4&7)
		case 4:
			member.Kind = MemberList
		case 5:
			member.Kind = MemberGALUser
		case 6:
			member.Kind = MemberGALList
		}
	}
	o, err := ParseOneOff(embedded, enc)
	if err == nil {
		member.Kind = MemberOneOff
	} else {
		o, err = ParseOneOff(oneOff, enc)
	}
	if err == nil {
		member.Name, member.AddressType, member.Address = o.Name, o.AddressType, o.Address
		if asciiEqualFold(o.AddressType, "SMTP") {
			member.SMTPAddress = o.Address
		}
	}
	return member
}

// listStreamThreshold is the size of either member property above which
// MS-OXOCNTC asks for the stream.
const listStreamThreshold = 15_000

// NewDistributionList returns a personal distribution list item with one-off
// members. Only Name, AddressType and Address of each member are used.
func NewDistributionList(name string, members []ListMember) *Message {
	m := NewMessage()
	ids := make([][]byte, len(members))
	size := 0
	checksum := ^uint32(0)
	for i, x := range members {
		ids[i] = OneOff{Name: x.Name, AddressType: x.AddressType, Address: x.Address, Flags: OneOffNoRichInfo}.EntryID()
		size += len(ids[i])
		checksum = crc32.Update(checksum, crc32.IEEETable, ids[i])
	}
	m.Props.Add(
		String(PidTagMessageClass, "IPM.DistList"),
		String(PidTagSubject, name),
		String(PidTagNormalizedSubject, name),
		String(PidTagDisplayName, name),
		String(PidLidDistributionListName, name),
		String(PidLidFileUnder, name),
	)
	if size > listStreamThreshold {
		m.Props.Add(Binary(PidLidDistributionListStream, memberStream(ids)))
		return m
	}
	m.Props.Add(
		NewMultiProperty(PidLidDistributionListMembers, TypeBinary, ids...),
		NewMultiProperty(PidLidDistributionListOneOffMembers, TypeBinary, ids...),
		// The CRC of MS-OXOCNTC section 3.1.5.11 starts at zero and is not
		// inverted, unlike that of hash/crc32.
		Int32(PidLidDistributionListChecksum, int32(^checksum)),
	)
	return m
}

func memberStream(ids [][]byte) []byte {
	le := binary.LittleEndian
	total := 0
	for _, id := range ids {
		total += len(id)
	}
	var b bytes.Buffer
	for _, v := range []uint32{1, 0, 0, uint32(len(ids)), uint32(total), uint32(total), 0} {
		b.Write(le.AppendUint32(nil, v))
	}
	for _, id := range ids {
		for range 2 {
			b.Write(le.AppendUint32(nil, uint32(len(id))))
			b.Write(id)
		}
		b.Write(make([]byte, 4))
	}
	b.Write(make([]byte, 8))
	return b.Bytes()
}

// NoteColor is the color of a sticky note (PidLidNoteColor, MS-OXONOTE section
// 2.2.1.1).
type NoteColor int32

// The colors.
const (
	NoteBlue NoteColor = iota
	NoteGreen
	NotePink
	NoteYellow
	NoteWhite
)

var noteColors = [...]string{"blue", "green", "pink", "yellow", "white"}

// String returns a lower-case name such as "yellow".
func (c NoteColor) String() string {
	if c < 0 || int(c) >= len(noteColors) {
		return ID(c).String()
	}
	return noteColors[c]
}

// Note is a sticky note (MS-OXONOTE). Pointer fields are nil when absent, and
// Color also when the stored number is none of the five.
type Note struct {
	Text  string
	Color *NoteColor
	// Width, Height, Left and Top place the note's window, in pixels.
	Width, Height, Left, Top *int32
}

// Note returns the view of a sticky note (IPM.StickyNote), and false for any
// other item.
func (m *Message) Note() (*Note, bool) {
	if !m.classOneOf("IPM.StickyNote") {
		return nil, false
	}
	n := &Note{Text: m.text(PidTagBody), Width: m.optional(PidLidNoteWidth), Height: m.optional(PidLidNoteHeight),
		Left: m.optional(PidLidNoteX), Top: m.optional(PidLidNoteY)}
	if v, ok := m.Int32(PidLidNoteColor); ok && v >= 0 && v <= int32(NoteWhite) {
		c := NoteColor(v)
		n.Color = &c
	}
	return n, true
}

// NewNote returns a sticky note item. A nil field of n is left out, except
// Color, which is yellow. The first line of the text is the subject.
func NewNote(n Note) *Message {
	color := NoteYellow
	if n.Color != nil && *n.Color >= NoteBlue && *n.Color <= NoteWhite {
		color = *n.Color
	}
	subject := n.Text
	for i, c := range subject {
		if c == '\r' || c == '\n' {
			subject = subject[:i]
			break
		}
	}
	m := NewMessage()
	m.Props.Add(
		String(PidTagMessageClass, "IPM.StickyNote"),
		String(PidTagSubject, subject),
		String(PidTagNormalizedSubject, subject),
		String(PidTagBody, n.Text),
		// The icon of a note of this color.
		Int32(PidTagIconIndex, 0x300+int32(color)),
		Int32(PidLidNoteColor, int32(color)),
	)
	for _, f := range []struct {
		name  PropertyName
		value *int32
	}{{PidLidNoteWidth, n.Width}, {PidLidNoteHeight, n.Height}, {PidLidNoteX, n.Left}, {PidLidNoteY, n.Top}} {
		if f.value != nil {
			m.Props.Add(Int32(f.name, *f.value))
		}
	}
	return m
}

// JournalEntry is what a journal item says (MS-OXOJRNL).
type JournalEntry struct {
	Subject string
	// Type is the kind of activity, such as "Phone call".
	Type, TypeDescription string
	// Start and End are instants in UTC, zero when absent.
	Start, End time.Time
	// Minutes is how long the activity took, or nil.
	Minutes   *int32
	Companies []string
	Notes     string
}

// Journal returns the view of a journal item (IPM.Activity), and false for any
// other item.
func (m *Message) Journal() (*JournalEntry, bool) {
	if !m.classOneOf("IPM.Activity") {
		return nil, false
	}
	j := &JournalEntry{Type: m.text(PidLidLogType), TypeDescription: m.text(PidLidLogTypeDesc),
		Start: m.utc(PidLidLogStart), End: m.utc(PidLidLogEnd), Minutes: m.optional(PidLidLogDuration),
		Notes: m.text(PidTagBody)}
	j.Subject, _ = m.Subject()
	j.Companies, _ = m.Strings(PidLidCompanies)
	return j, true
}
