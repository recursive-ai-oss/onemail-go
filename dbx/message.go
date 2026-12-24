package dbx

import (
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Status is the flag word of a message, as Outlook Express keeps it.
type Status uint32

// The bits whose meaning is known.
const (
	StatusDownloaded        Status = 0x1 // the text is in the store
	StatusDraft             Status = 0x8
	StatusFlagged           Status = 0x20
	StatusRead              Status = 0x80
	StatusMarkedForDownload Status = 0x100
	StatusNewsPosting       Status = 0x800
	StatusSigned            Status = 0x1000
	StatusHasAttachment     Status = 0x4000
	StatusAnswered          Status = 0x80000
	StatusForwarded         Status = 0x100000
	StatusThreadWatched     Status = 0x400000
	StatusThreadIgnored     Status = 0x800000
)

var statusNames = []struct {
	bit  Status
	name string
}{
	{StatusDownloaded, "body-downloaded"}, {StatusDraft, "draft"}, {StatusFlagged, "flagged"}, {StatusRead, "read"},
	{StatusMarkedForDownload, "marked-for-download"}, {StatusNewsPosting, "news-posting"}, {StatusSigned, "digitally-signed"},
	{StatusHasAttachment, "has-attachment"}, {StatusAnswered, "answered"}, {StatusForwarded, "forwarded"},
	{StatusThreadWatched, "thread-watched"}, {StatusThreadIgnored, "thread-ignored"},
}

// Has reports whether every bit in g is set.
func (f Status) Has(g Status) bool { return f&g == g }

// String returns the names of the known bits that are set, joined by "|".
func (f Status) String() string {
	var names []string
	for _, n := range statusNames {
		if f.Has(n.bit) {
			names = append(names, n.name)
		}
	}
	return strings.Join(names, "|")
}

// flags puts the status in the terms every store shares.
func (f Status) flags() item.Flags {
	var out item.Flags
	for _, m := range []struct {
		bit  Status
		flag item.Flags
	}{{StatusRead, item.FlagSeen}, {StatusAnswered, item.FlagAnswered}, {StatusFlagged, item.FlagFlagged},
		{StatusDraft, item.FlagDraft}, {StatusForwarded, item.FlagForwarded}} {
		if f.Has(m.bit) {
			out |= m.flag
		}
	}
	return out
}

// Message is a message record: what the store knows about one message. Listing
// does not read the text; Open, Raw and Item do.
//
// Fields come from the record, not from the message's own header, and are the
// zero value when the record lacks them, except where noted. Strings are decoded
// from windows-1252 and identifiers are as stored, with their angle brackets.
//
// A Message from a [File] can be read while the file is open. A Message from a
// [Store] opens its file each time and keeps nothing open. A Message is
// [item.Content]: its bytes.
type Message struct {
	// Index is the number the store gave the message.
	Index int
	// Position is the message's place in its file's index, from 0.
	Position int
	// Folder is the path of the folder in a [Store]; nil from a [File].
	Folder []string
	// Flags is what Status says in the terms every store shares.
	Flags item.Flags
	// Status is the store's own flag word.
	Status Status
	// Priority is 1 (high), 3 (normal) or 5 (low) as Outlook Express writes it,
	// 0 when absent.
	Priority int
	// Lines is the number of lines the record states, -1 when absent.
	Lines int
	// DeclaredLength is the length the record states, -1 when absent. It is not
	// reliable; the length of the text is what Size returns.
	DeclaredLength int
	// TextOffset is the file position of the first segment of the text, 0 when
	// the store holds no text.
	TextOffset int64
	// Sent, Received and Saved are in UTC, zero when absent.
	Sent, Received, Saved time.Time

	Subject          string
	OriginalSubject  string // the subject without reply and forward prefixes
	Sender           string // as in the From field
	SenderName       string
	SenderAddress    string
	RecipientName    string // the first recipient
	RecipientAddress string
	MessageID        string
	InReplyTo        string
	Account          string // the account the message belongs to

	// Record holds every field, including those not named above.
	Record *Record
	// Defects says what is wrong with the record. What is wrong with the text
	// is known once it is read: see TextReader.Chain.
	Defects []item.Defect

	open func() (*source, io.Closer, error)
}

var _ item.Content = (*Message)(nil)

func message(r *Record, position int) *Message {
	status := Status(r.number(0x01, 0))
	return &Message{
		Index:            r.number(0x00, 0),
		Position:         position,
		Flags:            status.flags(),
		Status:           status,
		Sent:             r.time(0x02),
		Lines:            r.number(0x03, -1),
		TextOffset:       int64(uint32(r.number(0x04, 0))),
		OriginalSubject:  r.text(0x05),
		Saved:            r.time(0x06),
		MessageID:        r.text(0x07),
		Subject:          r.text(0x08),
		Sender:           r.text(0x09),
		InReplyTo:        r.text(0x0a),
		SenderName:       r.text(0x0d),
		SenderAddress:    r.text(0x0e),
		Priority:         r.number(0x10, 0),
		DeclaredLength:   r.number(0x11, -1),
		Received:         r.time(0x12),
		RecipientName:    r.text(0x13),
		RecipientAddress: r.text(0x14),
		Account:          r.text(0x1a),
		Record:           r,
		Defects:          slices.Clone(r.Defects),
	}
}

func (m *Message) reader() (*TextReader, error) {
	s, closer, err := m.open()
	if err != nil {
		return nil, err
	}
	t := &TextReader{chain: newChain(s, m.TextOffset, int64(m.DeclaredLength), m.Record.Offset), closer: closer}
	t.chain.budget, t.chain.message = s.texts, m.Position
	return t, nil
}

// Open returns a [TextReader] over the message as stored, headers first. Close
// it when done.
func (m *Message) Open() (io.ReadCloser, error) {
	r, err := m.reader()
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Measure follows the text without reading it into memory and says how long it
// is and what is wrong with it.
func (m *Message) Measure() (Chain, error) {
	r, err := m.reader()
	if err != nil {
		return Chain{}, err
	}
	defer r.Close()
	return r.chain.measure()
}

// Size returns the length of the text, found by following it.
func (m *Message) Size() (int64, error) {
	c, err := m.Measure()
	return c.Length, err
}

// Raw returns the whole message as stored. A message without text is empty.
// Damage that cuts the text is not an error: see the File's or Store's Defects,
// or Measure for those of this message.
func (m *Message) Raw() ([]byte, error) {
	data, _, err := m.raw()
	return data, err
}

// raw reads the message and says what is wrong with its text.
func (m *Message) raw() ([]byte, Chain, error) {
	r, err := m.reader()
	if err != nil {
		return nil, Chain{}, err
	}
	defer r.Close()
	walk := newChain(r.chain.src, m.TextOffset, int64(m.DeclaredLength), m.Record.Offset)
	walk.budget, walk.message = r.chain.budget, m.Position
	c, err := walk.measure()
	if err != nil {
		return nil, c, err
	}
	data := make([]byte, c.Length)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, c, err
	}
	return data, c, nil
}

// Item parses the message. Its provenance names the folder and the message's
// Position, and its delivery, client-submit and creation dates are the record's
// Received, Sent and Saved. opts are passed to [eml.Parse]. A message without
// text parses as an empty message.
//
// The parsed message's Defects begin with what is wrong with the record and
// with the text, so that a damaged message does not look complete.
func (m *Message) Item(opts ...eml.Option) (*eml.Message, error) {
	data, chain, err := m.raw()
	if err != nil {
		return nil, err
	}
	all := []eml.Option{eml.WithProvenance(item.Provenance{
		Format: item.FormatDBX,
		Folder: slices.Clone(m.Folder),
		Offset: -1,
		Length: -1,
		Index:  int64(m.Position),
	})}
	for _, d := range []struct {
		source item.DateSource
		time   time.Time
	}{{item.DateDelivery, m.Received}, {item.DateClientSubmit, m.Sent}, {item.DateCreation, m.Saved}} {
		if !d.time.IsZero() {
			all = append(all, eml.WithDate(d.source, item.Date{Time: d.time, ZoneKnown: true}))
		}
	}
	all = append(all, eml.WithDefects(m.Defects...), eml.WithDefects(chain.Defects...))
	return eml.Parse(data, append(all, opts...)...)
}

// seekerAt serves ReadAt for a file that can only seek.
type seekerAt struct {
	mu sync.Mutex
	r  io.ReadSeeker
}

func (s *seekerAt) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(s.r, p)
}
