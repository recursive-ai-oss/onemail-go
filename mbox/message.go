package mbox

import (
	"bytes"
	"io"
	"slices"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Message is one record of an mbox. It can be read while its [File] is open. A
// Message is [item.Content]: the message's bytes.
type Message struct {
	// Position is the message's place in the file, from 0.
	Position int
	// Offset is where the record starts, EnvelopeLength the length of its
	// envelope line with the line ending.
	Offset, EnvelopeLength int64
	// MessageOffset and MessageLength are the message as stored, still quoted.
	MessageOffset, MessageLength int64
	// RecordLength is the whole record: envelope line, message and separator.
	RecordLength int64
	// ContentLength is the header's length when it decided where the message
	// ends, -1 when the end was found by scanning.
	ContentLength int64
	// HeaderContentLength is what the header states, whether or not it was
	// used, -1 when it states no number.
	HeaderContentLength int64

	Envelope Envelope

	// Flags is what Status and XStatus say in the terms every store shares.
	Flags item.Flags
	// Status and XStatus are the header fields of those names.
	Status, XStatus string
	// GmailLabels and GmailThreadID are the X-Gmail-Labels and X-GM-THRID
	// fields of a Google Takeout export.
	GmailLabels   []string
	GmailThreadID string
	// Keywords is the X-Keywords field.
	Keywords []string

	// Defects says what is irregular about the record.
	Defects []item.Defect

	file    *File
	quoting *quoting // what reading removes, nil for nothing
}

var _ item.Content = (*Message)(nil)

// Record returns a reader of the whole record as it is in the file.
func (m *Message) Record() *io.SectionReader {
	return io.NewSectionReader(m.file.r, m.Offset, m.RecordLength)
}

func (m *Message) reader() io.Reader {
	stored := io.NewSectionReader(m.file.r, m.MessageOffset, m.MessageLength)
	if m.quoting == nil {
		return stored
	}
	return &quotedReader{r: stored, q: *m.quoting}
}

// Open returns a reader of the message, headers first, with quoting removed.
func (m *Message) Open() (io.ReadCloser, error) { return io.NopCloser(m.reader()), nil }

// Size returns the length of the message with quoting removed, which for a
// quoting variant means reading it.
func (m *Message) Size() (int64, error) {
	if m.quoting == nil {
		return m.MessageLength, nil
	}
	return io.Copy(io.Discard, m.reader())
}

// Raw returns the whole message, with quoting removed.
func (m *Message) Raw() ([]byte, error) {
	var b bytes.Buffer
	b.Grow(int(m.MessageLength) + bytes.MinRead)
	if _, err := b.ReadFrom(m.reader()); err != nil {
		return nil, err
	}
	if m.quoting == nil && int64(b.Len()) != m.MessageLength {
		// The file is shorter than it was.
		return nil, io.ErrUnexpectedEOF
	}
	return b.Bytes(), nil
}

// Item parses the message. Its provenance gives the stored message's place in
// the file, its delivery date is the envelope line's, and its defects include
// the record's, without their positions, which are in the file. opts are passed to [eml.Parse].
func (m *Message) Item(opts ...eml.Option) (*eml.Message, error) {
	data, err := m.Raw()
	if err != nil {
		return nil, err
	}
	defects := slices.Clone(m.Defects)
	for i := range defects {
		defects[i].Offset = -1
	}
	all := []eml.Option{
		eml.WithProvenance(item.Provenance{Format: item.FormatMbox, Offset: m.MessageOffset,
			Length: m.MessageLength, Index: int64(m.Position)}),
		eml.WithDefects(defects...),
	}
	if !m.Envelope.Date.Time.IsZero() {
		all = append(all, eml.WithDate(item.DateDelivery, m.Envelope.Date))
	}
	return eml.Parse(data, append(all, opts...)...)
}
