package eml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"recursiveai.org/go/onemail/item"
)

// Draft describes a new message. Fill in what it needs and call Message.
type Draft struct {
	From []Address
	// Sender is set when someone other than the author sends.
	Sender               *Address
	ReplyTo, To, Cc, Bcc []Address
	Subject              string
	Date                 time.Time // the current time when zero
	// MessageID is the identifier without angle brackets. When
	// empty, a random one is made with the domain of the first From address,
	// or "localhost" when that has none: mail without an identifier is often
	// taken for spam. To send none, delete the field from the built message.
	MessageID             string
	InReplyTo, References []string

	// Text and HTML are the body. With both, they are written as
	// multipart/alternative. Their line breaks are written as CRLF.
	Text, HTML string
	// Attachments are added in order. Inline ones are grouped with the HTML
	// body in a multipart/related.
	Attachments []Attachment
	// Header holds further fields, written after those above.
	Header Header
	// Boundary supplies multipart boundaries, as [WithBoundaries] does; nil
	// for random ones.
	Boundary func() string
	// UTF8Headers writes display names, the subject and file names as raw
	// UTF-8 (RFC 6532), for a transport with SMTPUTF8, instead of encoding
	// them.
	UTF8Headers bool
}

// Attachment is a file to attach to a [Draft].
type Attachment struct {
	// FileName is the file name shown to the recipient.
	FileName string
	// ContentType is the media type; application/octet-stream when empty.
	ContentType string
	// ContentID lets the HTML body refer to the attachment as "cid:...".
	ContentID string
	// Inline marks an attachment shown within the body.
	Inline bool
	// Content is read when the message is written; see [item.Bytes] and
	// [item.File].
	Content item.Content
}

var (
	errNoAuthor    = errors.New("eml: a message needs a From address")
	errNoRecipient = errors.New("eml: a message needs a To, Cc or Bcc address")
)

// Message builds the message. Its output is reproducible when Date, MessageID
// and Boundary are all set. It reads no attachment content; that happens when
// the message is written.
//
// It needs a From address and at least one recipient. A value that cannot be
// written safely, such as one holding a line break, gives an error matching
// [ErrInvalidHeader].
//
// A Bcc list is written to the header as a mail client's draft has it. Code
// that sends the message must remove the field first.
func (d *Draft) Message() (*Message, error) {
	if len(d.From) == 0 {
		return nil, errNoAuthor
	}
	if len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
		return nil, errNoRecipient
	}
	root, err := d.body()
	if err != nil {
		return nil, err
	}
	header, err := d.header()
	if err != nil {
		return nil, err
	}
	header.fields = append(header.fields, root.Header.fields...)
	header.changed = true
	root.Header = header
	return NewMessage(root), nil
}

func (d *Draft) header() (Header, error) {
	// Room for the fields written here, those of the body and the caller's, so
	// that the list is made once.
	h := Header{fields: make([]Field, 0, 14+len(d.Header.fields))}
	// The lines share one buffer, roomy enough for the fields of most messages.
	buf := make(fieldBuf, 0, 512)
	build := func(name, value string) error {
		var f Field
		var err error
		if buf, f, err = buf.add(name, value, "\r\n", foldWidth); err == nil {
			h.fields = append(h.fields, f)
		}
		return err
	}
	add := func(name, value string) error {
		value, err := wireValue(name, value)
		if err != nil {
			return err
		}
		return build(name, value)
	}
	date := d.Date
	if date.IsZero() {
		date = time.Now()
	}
	if err := add("Date", FormatDate(date)); err != nil {
		return h, err
	}
	var sender []Address
	if d.Sender != nil {
		sender = []Address{*d.Sender}
	}
	for _, a := range []struct {
		name string
		list []Address
	}{{"From", d.From}, {"Sender", sender}, {"Reply-To", d.ReplyTo}, {"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		if len(a.list) == 0 {
			continue
		}
		var f Field
		var err error
		if buf, f, err = buf.addresses(a.name, a.list, d.UTF8Headers, "\r\n"); err != nil {
			return h, err
		}
		h.fields = append(h.fields, f)
	}
	id := d.MessageID
	if id == "" {
		id = newMessageID(d.From[0])
	}
	for _, ids := range []struct {
		name string
		list []string
	}{{"Message-ID", []string{id}}, {"In-Reply-To", d.InReplyTo}, {"References", d.References}} {
		if len(ids.list) == 0 {
			continue
		}
		for _, id := range ids.list {
			if id == "" || strings.ContainsAny(id, " \t\r\n<>\x00") {
				return h, fmt.Errorf("%w: message identifier %q", ErrInvalidHeader, id)
			}
		}
		if err := add(ids.name, "<"+strings.Join(ids.list, "> <")+">"); err != nil {
			return h, err
		}
	}
	if d.Subject != "" {
		// A line break or other control character becomes a space, so that a
		// subject taken from elsewhere cannot add a header line.
		subject := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
				return ' '
			}
			return r
		}, d.Subject)
		if !d.UTF8Headers {
			subject = encodeText(subject, "Subject")
		}
		if err := build("Subject", subject); err != nil {
			return h, err
		}
	}
	if err := add("MIME-Version", "1.0"); err != nil {
		return h, err
	}
	h.fields = append(h.fields, d.Header.fields...)
	return h, nil
}

func newMessageID(from Address) string {
	domain := "localhost"
	addr := from.Addr
	if from.Group && len(from.Members) > 0 {
		addr = from.Members[0].Addr
	}
	if i := strings.LastIndexByte(addr, '@'); i >= 0 && i+1 < len(addr) {
		if d := addr[i+1:]; !strings.ContainsAny(d, " \t\r\n<>\x00") {
			domain = d
		}
	}
	return strings.TrimPrefix(randomBoundary(), "=_") + "@" + domain
}

// body builds the entities: mixed(related(alternative(text, html), inline),
// attached), leaving out every level that would hold one thing.
func (d *Draft) body() (*Entity, error) {
	var inline, attached []*Entity
	for _, a := range d.Attachments {
		in := a.Inline && d.HTML != ""
		part, err := d.attachment(a)
		if err != nil {
			return nil, err
		}
		if in {
			inline = append(inline, part)
		} else {
			attached = append(attached, part)
		}
	}
	var bodies []*Entity
	for _, b := range []struct{ text, subtype string }{{d.Text, "plain"}, {d.HTML, "html"}} {
		if b.text == "" && (b.subtype == "html" || d.HTML != "") {
			continue
		}
		part, err := textPart(b.text, b.subtype)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, part)
	}
	// The related group goes around the HTML, the last of the bodies.
	if len(inline) > 0 {
		related, err := d.multipart("related", append([]*Entity{bodies[len(bodies)-1]}, inline...))
		if err != nil {
			return nil, err
		}
		bodies[len(bodies)-1] = related
	}
	root := bodies[0]
	if len(bodies) > 1 {
		var err error
		if root, err = d.multipart("alternative", bodies); err != nil {
			return nil, err
		}
	}
	if len(attached) > 0 {
		return d.multipart("mixed", append([]*Entity{root}, attached...))
	}
	return root, nil
}

func (d *Draft) multipart(subtype string, parts []*Entity) (*Entity, error) {
	e, err := NewMultipart(subtype, parts...)
	if err != nil || d.Boundary == nil {
		return e, err
	}
	if err := e.SetBoundary(d.Boundary()); err != nil {
		return nil, err
	}
	e.chooser = d.Boundary
	return e, nil
}

func textPart(text, subtype string) (*Entity, error) {
	// Line ends become CRLF; a CR alone is left as it is.
	data := make([]byte, 0, len(text)+strings.Count(text, "\n"))
	for rest := text; ; {
		i := strings.IndexByte(rest, '\n')
		if i < 0 {
			data = append(data, rest...)
			break
		}
		data = append(append(data, strings.TrimSuffix(rest[:i], "\r")...), '\r', '\n')
		rest = rest[i+1:]
	}
	charset := "us-ascii"
	for _, c := range data {
		if c >= 0x80 {
			charset = "utf-8"
			break
		}
	}
	// As NewPart makes it, without parsing a type that is known to be good.
	f, err := newField("Content-Type", "text/"+subtype+"; charset="+charset, "\r\n", foldWidth)
	if err != nil {
		return nil, err
	}
	return &Entity{kind: KindLeaf, content: textContent(data), Header: Header{fields: []Field{f}, changed: true}}, nil
}

// textContent is a text body held in memory, which can be looked at without
// being opened.
type textContent []byte

func (t textContent) Open() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(t)), nil }
func (t textContent) Size() (int64, error)         { return int64(len(t)), nil }

func (d *Draft) attachment(a Attachment) (*Entity, error) {
	contentType := a.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	part, err := NewPart(contentType, a.Content)
	if err != nil {
		return nil, err
	}
	disposition := "attachment"
	if a.Inline {
		disposition = "inline"
	}
	var params Params
	if a.FileName != "" {
		params = Params{{Name: "filename", Value: a.FileName}}
	}
	var value string
	if d.UTF8Headers && safeValue(a.FileName) && !strings.Contains(a.FileName, "=?") && len(a.FileName) < maxLine/2 && a.FileName != "" {
		value = string(appendQuoted([]byte(disposition+"; filename="), a.FileName))
	} else if value, err = FormatParameters(disposition, params); err != nil {
		return nil, err
	}
	if err := part.Header.Set("Content-Disposition", value); err != nil {
		return nil, err
	}
	if a.ContentID != "" {
		if strings.ContainsAny(a.ContentID, " \t<>") {
			return nil, fmt.Errorf("%w: content identifier %q", ErrInvalidHeader, a.ContentID)
		}
		if err := part.Header.Set("Content-ID", "<"+a.ContentID+">"); err != nil {
			return nil, err
		}
	}
	return part, nil
}
