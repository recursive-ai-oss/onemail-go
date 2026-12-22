package emlx

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Message is one .emlx file. A Message is [item.Content]: the message's bytes.
type Message struct {
	Layout
	// Metadata is what the property list says; the zero value when there is
	// none that can be read, which includes one over 1 MiB.
	Metadata Metadata
	// Flags is what the flag word says in the terms every store shares.
	Flags item.Flags

	// For a message of a [Bundle]: Number is the file's number, Path its
	// path in the bundle, Position its place in the listing, Partial reports
	// a .partial.emlx file, whose attachments Mail keeps in the directory
	// AttachmentsDir.
	Number         int64
	Path           string
	Position       int
	Partial        bool
	AttachmentsDir string

	open func() (io.ReaderAt, io.Closer, error)
}

var _ item.Content = (*Message)(nil)

// NewMessage reads a file of size bytes from r, which is used again when the
// message is read. The only errors are those of r. Any bytes give a Message:
// see its Defects.
func NewMessage(r io.ReaderAt, size int64) (*Message, error) {
	m := &Message{Position: -1, open: func() (io.ReaderAt, io.Closer, error) { return r, nil, nil }}
	return m, m.load(r, max(size, 0))
}

// Open reads the named file. The Message holds no open file: it is opened again
// to read the message.
func Open(name string) (*Message, error) {
	open := func() (io.ReaderAt, io.Closer, int64, error) {
		f, err := os.Open(name)
		if err != nil {
			return nil, nil, 0, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, nil, 0, err
		}
		return f, f, info.Size(), nil
	}
	r, closer, size, err := open()
	if err != nil {
		return nil, err
	}
	defer closer.Close()
	m := &Message{Position: -1, open: func() (io.ReaderAt, io.Closer, error) {
		r, closer, _, err := open()
		return r, closer, err
	}}
	return m, m.load(r, size)
}

func readAt(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (m *Message) load(r io.ReaderAt, size int64) error {
	head := make([]byte, min(size, maxCountLine))
	if err := readAt(r, head, 0); err != nil {
		return err
	}
	m.Layout = ParseLayout(head, size)
	// Without a count the trailer is the whole file, not a property list.
	if m.ByteCount < 0 || m.TrailerLength == 0 || m.TrailerLength > maxPlistBytes {
		return nil
	}
	trailer := make([]byte, m.TrailerLength)
	if err := readAt(r, trailer, m.TrailerOffset); err != nil {
		return err
	}
	if v, err := ParsePlist(trailer); err == nil {
		if values, ok := v.(map[string]any); ok {
			m.Metadata = metadata(values)
			m.Flags = FlagsFromWord(m.Metadata.FlagWord)
		}
	}
	return nil
}

type section struct {
	io.Reader
	closer io.Closer
}

func (s section) Close() error {
	if s.closer == nil {
		return nil
	}
	return s.closer.Close()
}

func (m *Message) section(off, length int64) (io.ReadCloser, error) {
	r, closer, err := m.open()
	if err != nil {
		return nil, err
	}
	return section{io.NewSectionReader(r, off, length), closer}, nil
}

func (m *Message) read(off, length int64) ([]byte, error) {
	r, closer, err := m.open()
	if err != nil {
		return nil, err
	}
	if closer != nil {
		defer closer.Close()
	}
	b := make([]byte, length)
	return b, readAt(r, b, off)
}

// Open returns a reader of the message.
func (m *Message) Open() (io.ReadCloser, error) { return m.section(m.MessageOffset, m.MessageLength) }

// Size returns the length of the message.
func (m *Message) Size() (int64, error) { return m.MessageLength, nil }

// Raw returns the whole message.
func (m *Message) Raw() ([]byte, error) { return m.read(m.MessageOffset, m.MessageLength) }

// Trailer returns a reader of what follows the message.
func (m *Message) Trailer() (io.ReadCloser, error) {
	return m.section(m.TrailerOffset, m.TrailerLength)
}

// Item parses the message. Its provenance gives the message's place in the file,
// its delivery and client-submit dates are the property list's, and its defects
// include the file's, without their positions. opts are passed to [eml.Parse].
func (m *Message) Item(opts ...eml.Option) (*eml.Message, error) {
	data, err := m.Raw()
	if err != nil {
		return nil, err
	}
	var defects []item.Defect
	for _, d := range m.Defects {
		d.Offset = -1
		defects = append(defects, d)
	}
	all := []eml.Option{
		eml.WithProvenance(item.Provenance{Format: item.FormatEMLX, Offset: m.MessageOffset,
			Length: m.MessageLength, Index: int64(m.Position)}),
		eml.WithDefects(defects...),
	}
	if t := m.Metadata.DateReceived; !t.IsZero() {
		all = append(all, eml.WithDate(item.DateDelivery, item.Date{Time: t, ZoneKnown: true}))
	}
	if t := m.Metadata.DateSent; !t.IsZero() {
		all = append(all, eml.WithDate(item.DateClientSubmit, item.Date{Time: t, ZoneKnown: true}))
	}
	return eml.Parse(data, append(all, opts...)...)
}

// WriteTo writes the file again: a count line without padding, the message and
// the trailer as they were. A file whose count line had no padding is
// reproduced exactly. It implements io.WriterTo.
func (m *Message) WriteTo(w io.Writer) (int64, error) {
	line := strconv.FormatInt(m.MessageLength, 10) + "\n"
	if m.ByteCount < 0 {
		line = "" // nothing was recognised: the file is all trailer
	}
	n, err := io.WriteString(w, line)
	total := int64(n)
	if err != nil {
		return total, err
	}
	r, err := m.section(m.MessageOffset, m.MessageLength+m.TrailerLength)
	if err != nil {
		return total, err
	}
	defer r.Close()
	copied, err := io.Copy(w, r)
	return total + copied, err
}

// Info is the state [Write] records with a message.
type Info struct {
	// Flags become Mail's flag word.
	Flags item.Flags
	// DateReceived and DateSent are recorded in whole seconds; zero leaves
	// them out.
	DateReceived, DateSent time.Time
}

// Write writes a new .emlx file holding message, byte for byte.
func Write(w io.Writer, message []byte, info Info) error {
	values := map[string]any{"flags": WordFromFlags(info.Flags)}
	if !info.DateReceived.IsZero() {
		values["date-received"] = info.DateReceived.Unix()
	}
	if !info.DateSent.IsZero() {
		values["date-sent"] = info.DateSent.Unix()
	}
	plist, err := MarshalPlist(values)
	if err != nil {
		return err
	}
	for _, part := range [][]byte{append(strconv.AppendInt(nil, int64(len(message)), 10), '\n'), message, plist} {
		if _, err := io.Copy(w, bytes.NewReader(part)); err != nil {
			return err
		}
	}
	return nil
}
