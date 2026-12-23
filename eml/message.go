package eml

import (
	"cmp"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/internal/filetype"
	"recursiveai.org/go/onemail/item"
)

// Message is a parsed or built message: its entity tree, and the view of it as
// an [item.Item]. The view is read from the tree on each call, so it shows
// edits. A Message is not safe for concurrent use.
//
// The item view chooses bodies as follows. In multipart/alternative the last
// matching child wins (RFC 2046 section 5.1.4); multipart/related and
// multipart/signed are searched in their first child only; any other multipart
// gives the first match in order; message parts are not searched; a part
// marked "attachment" is never a body. Attachments are every other leaf and
// message part in document order, except another rendering of the body directly
// inside a multipart/alternative.
//
// Defects offsets are relative to the first byte of this message, which for an
// embedded message is not the first byte of the outer input.
type Message struct {
	// Root is the message's outermost entity.
	Root *Entity

	// What the options recorded about where the message came from.
	provenance item.Provenance
	dates      map[item.DateSource]item.Date
	found      []item.Defect
	maxDefects int
	truncated  bool

	unpacker Unpacker
	unpacked map[*Entity]*Unpacked
}

var _ item.Item = (*Message)(nil)

// Parse reads a message held in memory. The Message refers to data rather than
// copying it, so data must not be modified while the Message is in use.
//
// Malformed input is not an error: it is read as well as it can be and
// reported by [Message.Defects].
func Parse(data []byte, opts ...Option) (*Message, error) {
	s := &scanner{cfg: newConfig(opts), eof: true}
	size := int64(len(data))
	if size > s.cfg.limits.MaxTotalBytes {
		data, s.truncated = data[:s.cfg.limits.MaxTotalBytes], true
	}
	// A nil slice would read as "not in memory".
	if data == nil {
		data = []byte{}
	}
	s.buf = data
	return parse(s, &source{data: data}, size)
}

// ParseReaderAt reads a message of size bytes from r, such as an open file.
// Header blocks are read into memory; bodies stay in r and are read when asked
// for, so memory does not grow with their size. r must stay open and unchanged
// while the Message is in use. Only errors from r are returned.
func ParseReaderAt(r io.ReaderAt, size int64, opts ...Option) (*Message, error) {
	size = max(size, 0)
	s := &scanner{cfg: newConfig(opts), src: io.NewSectionReader(r, 0, size)}
	return parse(s, &source{ra: r}, size)
}

func parse(s *scanner, src *source, size int64) (*Message, error) {
	s.start()
	root, err := build(s, src)
	if err != nil {
		return nil, err
	}
	m := &Message{Root: root, maxDefects: s.cfg.limits.MaxDefects, truncated: s.truncated,
		dates: s.cfg.dates, found: s.cfg.defects, provenance: s.cfg.provenance, unpacker: s.cfg.unpacker}
	if m.provenance.Format == "" {
		m.provenance = item.Provenance{Format: item.FormatEML, Length: size, Index: -1}
	}
	return m, nil
}

// NewMessage returns a message with root as its outermost entity.
func NewMessage(root *Entity) *Message {
	return &Message{Root: root, maxDefects: DefaultLimits().MaxDefects,
		provenance: item.Provenance{Format: item.FormatEML, Offset: -1, Length: -1, Index: -1}}
}

// WriteTo writes the message. A message that has not been changed is written
// byte for byte as it was read. A truncated message is written only as far as
// it was read. Boundaries are chosen as for [Entity.WriteTo]. It implements
// io.WriterTo.
func (m *Message) WriteTo(w io.Writer) (int64, error) { return writeEntity(w, m.Root) }

// Truncated reports that input beyond Limits.MaxTotalBytes was not read.
func (m *Message) Truncated() bool { return m.truncated }

// Kind returns [item.KindMessage].
func (m *Message) Kind() item.Kind { return item.KindMessage }

// Subject returns the decoded Subject field.
func (m *Message) Subject() (string, bool) { return m.text("Subject") }

// From returns the mailboxes of the From field.
func (m *Message) From() []item.Address { return m.addresses("From") }

// Sender returns the mailbox of the Sender field.
func (m *Message) Sender() (item.Address, bool) {
	if a := m.addresses("Sender"); len(a) > 0 {
		return a[0], true
	}
	return item.Address{}, false
}

// To returns the mailboxes of the To field.
func (m *Message) To() []item.Address { return m.addresses("To") }

// Cc returns the mailboxes of the Cc field.
func (m *Message) Cc() []item.Address { return m.addresses("Cc") }

// Bcc returns the mailboxes of the Bcc field.
func (m *Message) Bcc() []item.Address { return m.addresses("Bcc") }

// ReplyTo returns the mailboxes of the Reply-To field.
func (m *Message) ReplyTo() []item.Address { return m.addresses("Reply-To") }

// Sent returns the date of the Date field.
func (m *Message) Sent() (item.Date, bool) {
	if f, ok := m.Root.Header.Lookup("Date"); ok {
		return f.Date()
	}
	return item.Date{}, false
}

// Date returns the Date field for [item.DateHeader], and otherwise what
// [WithDate] recorded.
func (m *Message) Date(source item.DateSource) (item.Date, bool) {
	if source == item.DateHeader {
		return m.Sent()
	}
	d, ok := m.dates[source]
	return d, ok
}

// MessageID returns the identifier in the Message-ID field.
func (m *Message) MessageID() string {
	if ids := m.ids("Message-ID"); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// InReplyTo returns the identifiers in the In-Reply-To field.
func (m *Message) InReplyTo() []string { return m.ids("In-Reply-To") }

// References returns the identifiers in the References field.
func (m *Message) References() []string { return m.ids("References") }

// ConversationTopic returns the decoded Thread-Topic field.
func (m *Message) ConversationTopic() (string, bool) { return m.text("Thread-Topic") }

// ConversationIndex returns the decoded Thread-Index field.
func (m *Message) ConversationIndex() []byte {
	f, ok := m.Root.Header.Lookup("Thread-Index")
	if !ok {
		return nil
	}
	s := transferState{encoding: EncodingBase64}
	index, _ := s.decode(nil, f.Raw(), true)
	return index
}

// TextBody returns the text/plain body, or nil.
func (m *Message) TextBody() (*item.Body, error) { return m.body("text/plain") }

// HTMLBody returns the text/html body, or nil.
func (m *Message) HTMLBody() (*item.Body, error) { return m.body("text/html") }

// RTFBody returns nil: MIME messages carry no rich text body of their own.
func (m *Message) RTFBody() (*item.Body, error) {
	return m.unpackedBody(func(u *Unpacked) *item.Body { return u.RTF }), nil
}

// Attachments returns the attachments. An attached message has an Embedded
// item, which is a *Message.
func (m *Message) Attachments() ([]item.Attachment, error) { return m.attachments() }

// Defects returns the defects of the whole tree and of the header fields the
// view reads.
func (m *Message) Defects() []item.Defect { return m.defects() }

// Provenance returns where the message came from; see [WithProvenance].
func (m *Message) Provenance() item.Provenance { return m.provenance }

func (m *Message) text(name string) (string, bool) {
	if f, ok := m.Root.Header.Lookup(name); ok {
		return f.Text(), true
	}
	return "", false
}

func (m *Message) ids(name string) []string {
	if f, ok := m.Root.Header.Lookup(name); ok {
		return f.IDs()
	}
	return nil
}

func (m *Message) addresses(name string) []item.Address {
	f, ok := m.Root.Header.Lookup(name)
	if !ok {
		return nil
	}
	var list []item.Address
	for _, a := range f.Addresses() {
		if a.Group {
			list = append(list, a.Members...)
		} else {
			list = append(list, item.Address{Name: a.Name, Addr: a.Addr})
		}
	}
	return list
}

// viewFields are the header fields the view reads.
var viewFields = []string{"Subject", "From", "Sender", "To", "Cc", "Bcc", "Reply-To",
	"Date", "Message-ID", "In-Reply-To", "References", "Thread-Topic"}

func (m *Message) defects() []item.Defect {
	list := slices.Clone(m.found)
	base, _ := m.Root.Range()
	base = max(base, 0)
	tree := len(list)
	// Of a tree that shares too much, each entity says its own once.
	entities, err := m.Root.entities()
	if err != nil {
		entities = m.Root.distinct()
	}
	for _, e := range entities {
		for _, d := range e.defects {
			d.Offset -= base
			list = append(list, d)
		}
	}
	slices.SortStableFunc(list[tree:], func(a, b item.Defect) int { return cmp.Compare(a.Offset, b.Offset) })
	for _, name := range viewFields {
		if f, ok := m.Root.Header.Lookup(name); ok {
			var d found
			f.valueDefects(&d)
			for _, x := range d {
				x.Offset -= base
				list = append(list, x)
			}
		}
	}
	for _, u := range m.allUnpacked() {
		list = append(list, u.Defects...)
	}
	if n := m.maxDefects; n > 0 && len(list) > n {
		list = list[:n+1]
		list[n].Code, list[n].Family = item.DefectLimitExceeded, Family
	}
	return list
}

// bodyEntity finds the part that holds the body of a type, or nil. See
// [Message] for the rules.
func (m *Message) bodyEntity(want string) (*Entity, error) {
	stack := []*Entity{m.Root}
	for seen := 1; len(stack) > 0; seen++ {
		// Only a tree that shares entities can go on for ever; it is asked
		// about once a walk is long.
		if seen == sharedFloor {
			if err := m.Root.checkShared(); err != nil {
				return nil, err
			}
		}
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch e.kind {
		case KindLeaf:
			if t := e.mediaType(); t == want {
				if d, _ := e.Disposition(); d != "attachment" {
					return e, nil
				}
			}
		case KindMultipart:
			if len(e.parts) == 0 {
				continue
			}
			switch t := e.mediaType(); t {
			case "multipart/alternative":
				// The last matching child wins, so it is looked at first.
				stack = append(stack, e.parts...)
			case "multipart/related", "multipart/signed":
				stack = append(stack, e.parts[0])
			default:
				for i := len(e.parts) - 1; i >= 0; i-- {
					stack = append(stack, e.parts[i])
				}
			}
		}
	}
	return nil, nil
}

func (m *Message) body(want string) (*item.Body, error) {
	e, err := m.bodyEntity(want)
	switch {
	case err != nil:
		return nil, err
	case e != nil:
		return e.textBody()
	}
	return m.unpackedBody(func(u *Unpacked) *item.Body {
		if want == "text/html" {
			return u.HTML
		}
		return u.Text
	}), nil
}

func (m *Message) attachments() ([]item.Attachment, error) {
	text, err := m.bodyEntity("text/plain")
	if err != nil {
		return nil, err
	}
	html, err := m.bodyEntity("text/html")
	if err != nil {
		return nil, err
	}
	type next struct {
		e           *Entity
		alternative bool
	}
	var list []item.Attachment
	stack := []next{{e: m.Root}}
	for seen := 1; len(stack) > 0; seen++ {
		if seen == sharedFloor {
			if err := m.Root.checkShared(); err != nil {
				return nil, err
			}
		}
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		e := n.e
		if e.kind == KindMultipart {
			t := e.mediaType()
			for i := len(e.parts) - 1; i >= 0; i-- {
				stack = append(stack, next{e.parts[i], t == "multipart/alternative"})
			}
			continue
		}
		if e == text || e == html {
			continue
		}
		if u := m.unpack(e); u != nil {
			list = append(list, u.Attachments...)
			continue
		}
		disposition, _ := e.Disposition()
		if mediaType := e.mediaType(); n.alternative && disposition != "attachment" &&
			strings.HasPrefix(mediaType, "text/") {
			continue
		}
		list = append(list, m.attachment(e, disposition))
	}
	return list, nil
}

func (m *Message) attachment(e *Entity, disposition string) item.Attachment {
	a := item.Attachment{FileName: e.FileName(), ContentID: e.ContentID(), Content: e.Content()}
	a.ContentType = e.mediaType()
	// Apple Mail keeps the content of some attachments of a partly
	// downloaded message elsewhere, and leaves the part empty with its length.
	if _, away := e.Header.Lookup("X-Apple-Content-Length"); away && e.kind == KindLeaf {
		if size, err := e.Body().Size(); err == nil && size == 0 {
			a.Missing = true
		}
	}
	a.Inline = disposition != "attachment" && a.ContentID != ""
	if f, ok := e.Header.Lookup("Content-Location"); ok {
		a.ContentLocation = f.Text()
	}
	// Only a type the part does not state, or the one that says nothing, is
	// guessed from the file name.
	if _, _, stated := e.statedType(); e.kind == KindLeaf && (!stated && !e.digest || a.ContentType == "application/octet-stream") {
		if t := filetype.ByName(a.FileName); t != "" {
			a.ContentType, a.ContentTypeInferred = t, true
		}
	}
	if inner := e.embedded; inner != nil {
		start, end := inner.Range()
		maxDefects := m.maxDefects
		a.Embedded = func() (item.Item, error) {
			p := item.Provenance{Format: item.FormatEML, Offset: start, Length: end - start, Index: -1}
			if start < 0 {
				p.Length = -1
			}
			return &Message{Root: inner, maxDefects: maxDefects, provenance: p, unpacker: m.unpacker}, nil
		}
	}
	return a
}
