package mapi

import (
	"strings"
	"time"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// Object is what messages, recipients and attachments have in common: a bag of
// properties, and the rules that read them. It is used through [Message],
// [Recipient] and [Attachment].
type Object struct {
	// Props holds the properties. It may be changed.
	Props Bag

	parent   *Object
	declared int
	found    []item.Defect
	// lost is set by a DefectRecipientsIncomplete on a message.
	lost bool
}

// CodePage returns the Windows code page of the object's 8-bit strings and the
// rule that gave it. See [CodePageSource] for the order. Where the rule names a
// page there is no table for, the page returned is 1252, which is what
// [Object.Encoding] uses.
func (o *Object) CodePage() (int, CodePageSource) {
	n, source := o.statedCodePage()
	if _, ok := lookupCodePage(n); !ok {
		n = defaultCodePage
	}
	return n, source
}

func (o *Object) statedCodePage() (int, CodePageSource) {
	// A message can be made to contain itself, so the walk is bounded.
	for at, depth := o, 0; at != nil && depth <= 2*maxDefectDepth; at, depth = at.parent, depth+1 {
		n, source := at.ownCodePage()
		if source == 0 {
			continue
		}
		if at != o {
			source = CodePageEnclosing
		}
		return n, source
	}
	return defaultCodePage, CodePageDefault
}

func (o *Object) ownCodePage() (int, CodePageSource) {
	if o.declared > 0 {
		return o.declared, CodePageDeclared
	}
	if n, ok := o.Int32(PidTagMessageCodepage); ok && n > 0 {
		return int(n), CodePageMessage
	}
	if v, ok := o.Int32(PidTagMessageLocaleId); ok {
		if n := AnsiCodePage(uint32(v)); n > 0 {
			return n, CodePageLocale
		}
	}
	if n, ok := o.Int32(PidTagInternetCodepage); ok && n > 0 && !IsUnicodeCodePage(int(n)) {
		return int(n), CodePageInternet
	}
	return 0, 0
}

// SetCodePage declares the code page of the object's 8-bit strings, ahead of
// anything its properties say. Zero removes the declaration.
func (o *Object) SetCodePage(n int) { o.declared = n }

// Encoding returns the charset of the object's 8-bit strings: that of
// [Object.CodePage], or Windows-1252 when there is no table for it.
func (o *Object) Encoding() charset.Encoding {
	n, _ := o.CodePage()
	e, _ := lookupCodePage(n)
	return e
}

// String returns the text of a string property, decoding one stored in the
// code page with [Object.Encoding].
func (o *Object) String(k Key) (string, bool) {
	p, ok := o.Props.Get(k)
	if !ok {
		return "", false
	}
	return o.Text(p, 0)
}

// Text decodes value i of a string property of this object.
func (o *Object) Text(p Property, i int) (string, bool) {
	var e charset.Encoding
	if p.Type().Element() == TypeString8 {
		e = o.Encoding()
	}
	return p.Text(i, e)
}

// Strings returns the values of a string property, one or many.
func (o *Object) Strings(k Key) ([]string, bool) {
	p, ok := o.Props.Get(k)
	if !ok || !p.Type().IsString() {
		return nil, false
	}
	var e charset.Encoding
	if p.Type().Element() == TypeString8 {
		e = o.Encoding()
	}
	out := make([]string, 0, p.Count())
	for i := range p.Count() {
		s, ok := p.Text(i, e)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// text returns a string property, or "".
func (o *Object) text(k Key) string {
	s, _ := o.String(k)
	return s
}

// Int32 returns an int32, int16 or error property.
func (o *Object) Int32(k Key) (int32, bool) {
	p, ok := o.Props.Get(k)
	if !ok {
		return 0, false
	}
	return p.Int32()
}

// Bool returns a boolean property.
func (o *Object) Bool(k Key) (value, ok bool) {
	p, ok := o.Props.Get(k)
	if !ok {
		return false, false
	}
	return p.Bool()
}

// Float64 returns a floating-point property.
func (o *Object) Float64(k Key) (float64, bool) {
	p, ok := o.Props.Get(k)
	if !ok {
		return 0, false
	}
	return p.Float64()
}

// Time returns a time property in UTC.
func (o *Object) Time(k Key) (time.Time, bool) {
	p, ok := o.Props.Get(k)
	if !ok {
		return time.Time{}, false
	}
	return p.Time()
}

// Binary returns a binary property.
func (o *Object) Binary(k Key) ([]byte, bool) {
	p, ok := o.Props.Find(k, TypeBinary)
	if !ok {
		return nil, false
	}
	return p.Binary()
}

// AddDefect records something a container found wrong with the object, so that
// [Message.Defects] reports it.
func (o *Object) AddDefect(d item.Defect) {
	o.lost = o.lost || d.Code == DefectRecipientsIncomplete
	o.found = append(o.found, d)
}

// Message is a message or any other Outlook item. It implements [item.Item].
type Message struct {
	Object

	recipients      []*Recipient
	attachments     []*Attachment
	loadRecipients  func() ([]*Recipient, error)
	loadAttachments func() ([]*Attachment, error)
	recipientsErr   error
	attachmentsErr  error
	stale           func() error

	provenance item.Provenance
	maxDefects int
}

// Option configures [NewMessage].
type Option func(*Message)

// WithProperties gives the message its properties.
func WithProperties(b Bag) Option { return func(m *Message) { m.Props = b } }

// WithRecipients sets a function that reads the recipient table when it is
// first asked for. It is called at most once.
func WithRecipients(load func() ([]*Recipient, error)) Option {
	return func(m *Message) { m.loadRecipients = load }
}

// WithAttachments sets a function that reads the attachment table when it is
// first asked for. It is called at most once.
func WithAttachments(load func() ([]*Attachment, error)) Option {
	return func(m *Message) { m.loadAttachments = load }
}

// WithStaleCheck sets a function that reports, with an error, that what the
// message has not yet read can no longer be read: for a source that can lose
// it, such as a store being edited. [Message.Stale] asks it. The functions of
// [WithRecipients] and [WithAttachments] must report the same themselves.
func WithStaleCheck(check func() error) Option {
	return func(m *Message) { m.stale = check }
}

// Stale returns the reason why part of the message, its recipients,
// attachments or attached messages can no longer be read from where the
// message came from, and nil when nothing of it is known to be gone. A message
// built in memory or read from a file that does not change is never stale. It
// reads nothing. Writers and converters ask it before anything else, so that
// a stale message is refused rather than taken for a shorter one; a caller
// that uses methods without an error result on such a message should too.
//
// A property value says so for itself with a method Stale() error on its
// [item.Content], and a list that failed to load by the error of its table.
func (m *Message) Stale() error {
	if m == nil {
		return nil
	}
	var gone error
	values := func(o *Object) {
		for p := range o.Props.All() {
			if v, ok := p.lazy.(interface{ Stale() error }); ok && gone == nil {
				gone = v.Stale()
			}
		}
	}
	stack, seen := []*Message{m}, map[*Message]bool{}
	for len(stack) > 0 && gone == nil {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		pending := n.loadRecipients != nil || n.loadAttachments != nil
		// What failed to load stays failed.
		failed := []error{n.recipientsErr, n.attachmentsErr}
		values(&n.Object)
		for _, r := range n.recipients {
			values(&r.Object)
		}
		for _, a := range n.attachments {
			values(&a.Object)
			pending = pending || a.load != nil
			failed = append(failed, a.loadErr)
			if a.message != nil {
				stack = append(stack, a.message)
			}
		}
		for _, err := range failed {
			if gone == nil {
				gone = err
			}
		}
		if gone == nil && pending && n.stale != nil {
			gone = n.stale()
		}
	}
	return gone
}

// WithProvenance records where the message was read from. The default has no
// format and -1 for every number.
func WithProvenance(p item.Provenance) Option {
	return func(m *Message) { m.provenance = p }
}

// WithMaxDefects bounds the list [Message.Defects] returns, which then ends
// with [item.DefectLimitExceeded]. Zero keeps the default of 10,000; a
// negative number removes the limit.
func WithMaxDefects(n int) Option {
	return func(m *Message) {
		if n != 0 {
			m.maxDefects = n
		}
	}
}

// NewMessage returns a message. With no options it is empty.
func NewMessage(opts ...Option) *Message {
	m := &Message{provenance: item.Provenance{Offset: -1, Length: -1, Index: -1}, maxDefects: defaultMaxDefects}
	for _, o := range opts {
		o(m)
	}
	return m
}

// RecipientTable returns the recipients in table order. An error means the
// table could not be read; what was read is still returned.
func (m *Message) RecipientTable() ([]*Recipient, error) {
	if load := m.loadRecipients; load != nil {
		m.loadRecipients = nil
		list, err := load()
		for _, r := range list {
			r.parent = &m.Object
		}
		m.recipients, m.recipientsErr = append(list, m.recipients...), err
		if err != nil {
			m.AddDefect(item.Defect{Family: Family, Code: DefectRecipientsIncomplete, Offset: -1})
		}
	}
	return m.recipients, m.recipientsErr
}

// RecipientsIncomplete reports that the recipient table of this message was
// not read whole, so that recipients may be missing from it, or from their
// addresses (see [DefectRecipientsIncomplete]). It reads the table. Embedded
// messages answer for themselves.
func (m *Message) RecipientsIncomplete() bool {
	m.RecipientTable()
	return m.lost
}

// AttachmentTable returns the attachments in table order. [Message.Attachments]
// is the same list as the shared item view gives it.
func (m *Message) AttachmentTable() ([]*Attachment, error) {
	if load := m.loadAttachments; load != nil {
		m.loadAttachments = nil
		list, err := load()
		for _, a := range list {
			a.parent = &m.Object
		}
		m.attachments, m.attachmentsErr = append(list, m.attachments...), err
	}
	return m.attachments, m.attachmentsErr
}

// AddRecipient appends a recipient and returns it.
func (m *Message) AddRecipient(r *Recipient) *Recipient {
	m.RecipientTable()
	r.parent = &m.Object
	m.recipients = append(m.recipients, r)
	return r
}

// AddAttachment appends an attachment and returns it.
func (m *Message) AddAttachment(a *Attachment) *Attachment {
	m.AttachmentTable()
	a.parent = &m.Object
	m.attachments = append(m.attachments, a)
	return a
}

// Class returns PidTagMessageClass, such as "IPM.Note", or "".
func (m *Message) Class() string { return m.text(PidTagMessageClass) }

// RecipientType says in which list a recipient stands (PidTagRecipientType).
type RecipientType uint32

// The recipient types.
const (
	RecipientOriginator RecipientType = 0
	RecipientTo         RecipientType = 1
	RecipientCc         RecipientType = 2
	RecipientBcc        RecipientType = 3
)

// String returns "originator", "to", "cc", "bcc", or the number.
func (t RecipientType) String() string {
	switch t {
	case RecipientOriginator:
		return "originator"
	case RecipientTo:
		return "to"
	case RecipientCc:
		return "cc"
	case RecipientBcc:
		return "bcc"
	}
	return ID(t).String()
}

// Recipient is one row of a message's recipient table.
type Recipient struct{ Object }

// NewRecipient returns a recipient with the given properties.
func NewRecipient(props ...Property) *Recipient {
	return &Recipient{Object{Props: NewBag(props...)}}
}

// Type returns PidTagRecipientType without its flag bits (MS-OXCMSG section
// 2.2.1.11), or [RecipientOriginator] when it is absent.
func (r *Recipient) Type() RecipientType {
	v, _ := r.Int32(PidTagRecipientType)
	return RecipientType(uint32(v) & 0x0FFFFFFF)
}

// DisplayName returns PidTagDisplayName, or else PidTagRecipientDisplayName.
func (r *Recipient) DisplayName() string {
	if s := r.text(PidTagDisplayName); s != "" {
		return s
	}
	return r.text(PidTagRecipientDisplayName)
}

// AddressType returns PidTagAddressType, such as "SMTP" or "EX".
func (r *Recipient) AddressType() string { return r.text(PidTagAddressType) }

// EmailAddress returns PidTagEmailAddress, in the form of the address type.
func (r *Recipient) EmailAddress() string { return r.text(PidTagEmailAddress) }

// SMTPAddress returns PidTagSmtpAddress, or "".
func (r *Recipient) SMTPAddress() string { return r.text(PidTagSmtpAddress) }

// AttachMethod says how an attachment's content is held
// (PidTagAttachMethod, MS-OXCMSG section 2.2.2.9).
type AttachMethod uint32

// The methods.
const (
	AttachNone               AttachMethod = 0
	AttachByValue            AttachMethod = 1
	AttachByReference        AttachMethod = 2
	AttachByReferenceResolve AttachMethod = 3
	AttachByReferenceOnly    AttachMethod = 4
	AttachEmbeddedMessage    AttachMethod = 5
	AttachOLE                AttachMethod = 6
	AttachByWebReference     AttachMethod = 7
)

var attachMethods = [...]string{"none", "by-value", "by-reference", "by-reference-resolve",
	"by-reference-only", "embedded-message", "ole", "by-web-reference"}

// String returns a lower-case name such as "by-value", or the number.
func (m AttachMethod) String() string {
	if int(m) < len(attachMethods) {
		return attachMethods[m]
	}
	return ID(m).String()
}

// Storage is an attached object that is not a message, such as an OLE object,
// kept entry by entry as its file stored it.
type Storage struct {
	// ClassID is the class of the storage itself.
	ClassID GUID
	Entries []StorageEntry
}

// StorageEntry is a stream or a storage within a [Storage].
type StorageEntry struct {
	// Path names the entry from the storage down.
	Path []string
	// IsStorage marks a storage, which has no content of its own.
	IsStorage bool
	// ClassID is the class of a storage.
	ClassID GUID
	// Content is the bytes of a stream.
	Content item.Content
}

// Attachment is one row of a message's attachment table. Data held by value is
// the PidTagAttachDataBinary property; an embedded message is reached through
// [Attachment.Message].
type Attachment struct {
	Object
	// Storage is the attached object when it is neither bytes nor a message.
	Storage *Storage
	// Missing reports that the source holds content for the attachment that
	// could not be read, through damage or a limit, so that it has none here.
	// Its item view says so ([item.Attachment.Missing]).
	Missing bool

	message *Message
	load    func() (*Message, error)
	loadErr error
}

// NewAttachment returns an attachment with the given properties.
func NewAttachment(props ...Property) *Attachment {
	return &Attachment{Object: Object{Props: NewBag(props...)}}
}

// SetMessage makes m the message the attachment holds.
func (a *Attachment) SetMessage(m *Message) {
	a.message, a.load, a.loadErr = m, nil, nil
}

// SetMessageLoader makes the attachment hold a message that load reads when it
// is first asked for.
func (a *Attachment) SetMessageLoader(load func() (*Message, error)) {
	a.message, a.load, a.loadErr = nil, load, nil
}

// HasMessage reports whether the attachment holds a message, without reading
// it.
func (a *Attachment) HasMessage() bool { return a.message != nil || a.load != nil || a.loadErr != nil }

// Message returns the embedded message, or nil when there is none. A message
// without a code page of its own takes that of the message that holds it.
func (a *Attachment) Message() (*Message, error) {
	if load := a.load; load != nil {
		a.load = nil
		a.message, a.loadErr = load()
	}
	if a.message != nil {
		a.message.parent = &a.Object
	}
	return a.message, a.loadErr
}

// Method returns PidTagAttachMethod, or [AttachNone] when it is absent.
func (a *Attachment) Method() AttachMethod {
	v, _ := a.Int32(PidTagAttachMethod)
	return AttachMethod(v)
}

// FileName returns the long file name, or else the short one, or else the
// display name. It is untrusted text: do not use it as a path as it is.
func (a *Attachment) FileName() string {
	for _, id := range []ID{PidTagAttachLongFilename, PidTagAttachFilename, PidTagDisplayName} {
		if s := a.text(id); s != "" {
			return s
		}
	}
	return ""
}

// MIMEType returns PidTagAttachMimeTag as stored, or "". The item view's
// ContentType is a cleaned and, for a type that says nothing, inferred form.
func (a *Attachment) MIMEType() string { return a.text(PidTagAttachMimeTag) }

// ContentID returns PidTagAttachContentId without angle brackets.
func (a *Attachment) ContentID() string {
	s := strings.TrimSpace(a.text(PidTagAttachContentId))
	return strings.TrimSuffix(strings.TrimPrefix(s, "<"), ">")
}

// Data returns the bytes held by value, or nil when there are none.
func (a *Attachment) Data() item.Content {
	p, ok := a.Props.Find(PidTagAttachDataBinary, TypeBinary)
	if !ok {
		return nil
	}
	return p.Value(0)
}
