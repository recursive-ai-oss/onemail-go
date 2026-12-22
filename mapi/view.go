package mapi

import (
	"slices"
	"strings"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/filetype"
	"recursiveai.org/go/onemail/item"
)

// Decoder turns bytes in a code page into text; a [charset.Encoding] is one.
type Decoder interface {
	Decode(b []byte) (string, []charset.Issue)
}

var _ item.Item = (*Message)(nil)

// Kinds by message class, matched by whole dot-separated segments.
var classKinds = []struct {
	class string
	kind  item.Kind
}{
	{"ipm.appointment", item.KindAppointment},
	{"ipm.contact", item.KindContact},
	{"ipm.task", item.KindTask},
	{"ipm.stickynote", item.KindNote},
	{"ipm.activity", item.KindJournal},
	{"ipm.distlist", item.KindDistributionList},
	{"ipm.note", item.KindMessage},
	{"ipm.post", item.KindMessage},
	{"ipm.schedule", item.KindMessage},
	{"ipm.taskrequest", item.KindMessage},
	{"ipm.recall", item.KindMessage},
	{"ipm.outlook.recall", item.KindMessage},
	{"ipm.sharing", item.KindMessage},
	{"report", item.KindMessage},
}

// classIs reports whether the message class is base or a subclass of it.
func classIs(class, base string) bool {
	return len(class) >= len(base) && asciiEqualFold(class[:len(base)], base) &&
		(len(class) == len(base) || class[len(base)] == '.')
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// Kind says what the message class makes the item: an IPM.Appointment is an
// appointment, and so on. A message with no class is a message.
func (m *Message) Kind() item.Kind {
	class := m.Class()
	if class == "" {
		return item.KindMessage
	}
	for _, k := range classKinds {
		if classIs(class, k.class) {
			return k.kind
		}
	}
	return item.KindOther
}

// Subject returns PidTagSubject without the two-character mark that Outlook
// uses to record where the normalized subject starts (MS-OXCMSG section
// 2.2.1.46).
func (m *Message) Subject() (string, bool) {
	s, ok := m.String(PidTagSubject)
	if len(s) >= 2 && s[0] == 1 {
		n := 1
		for n < len(s)-1 && s[n+1]&0xC0 == 0x80 {
			n++
		}
		s = s[n+1:]
	}
	return s, ok
}

// personIDs are the properties that together name one person.
type personIDs struct{ name, addressType, email, smtp ID }

var (
	representing = personIDs{PidTagSentRepresentingName, PidTagSentRepresentingAddressType,
		PidTagSentRepresentingEmailAddress, PidTagSentRepresentingSmtpAddress}
	sender = personIDs{PidTagSenderName, PidTagSenderAddressType, PidTagSenderEmailAddress, PidTagSenderSmtpAddress}
)

// party is a person as one object states it.
type party struct {
	name, addressType, email, smtp string
}

func (p party) empty() bool { return p.name == "" && p.email == "" && p.smtp == "" }

func (p party) exchange() bool { return asciiEqualFold(p.addressType, "EX") }

func (o *Object) party(ids personIDs) party {
	return party{o.text(ids.name), o.text(ids.addressType), o.text(ids.email), o.text(ids.smtp)}
}

func (r *Recipient) party() party {
	return party{r.DisplayName(), r.AddressType(), r.EmailAddress(), r.SMTPAddress()}
}

// resolver finds the SMTP address of Exchange addresses without a directory.
// Its tables are built when first needed.
type resolver struct {
	m       *Message
	byDN    map[string]string
	headers *eml.Header
	byName  map[string]string
	loaded  bool
}

func (r *resolver) address(p party, field string) item.Address {
	a := item.Address{Name: p.name, Addr: p.email}
	switch {
	case p.exchange():
		a.X500 = p.email
		smtp := p.smtp
		if smtp == "" {
			smtp = r.sameDN(p.email)
		}
		if smtp == "" && field != "" {
			smtp = r.onlyMailbox(field)
		}
		if smtp == "" {
			smtp = r.named(p.name)
		}
		if smtp != "" {
			a.Addr = smtp
		}
	case a.Addr == "" || p.addressType == "" && p.smtp != "":
		a.Addr = p.smtp
		if a.Addr == "" {
			a.Addr = p.email
		}
	}
	return a
}

// sameDN returns the SMTP address another party of the message states for the
// distinguished name.
func (r *resolver) sameDN(dn string) string {
	if dn == "" {
		return ""
	}
	if r.byDN == nil {
		r.byDN = map[string]string{}
		add := func(p party) {
			if !p.exchange() || p.email == "" || p.smtp == "" {
				return
			}
			key := strings.ToLower(p.email)
			if _, ok := r.byDN[key]; !ok {
				r.byDN[key] = p.smtp
			}
		}
		add(r.m.party(representing))
		add(r.m.party(sender))
		list, _ := r.m.RecipientTable()
		for _, x := range list {
			add(x.party())
		}
	}
	return r.byDN[strings.ToLower(dn)]
}

// transport returns the header fields the message was received with, or nil.
func (r *resolver) transport() *eml.Header {
	if !r.loaded {
		r.loaded = true
		r.headers = r.m.transportHeader()
	}
	return r.headers
}

// onlyMailbox returns the address of the named transport header field when it
// holds exactly one mailbox.
func (r *resolver) onlyMailbox(field string) string {
	h := r.transport()
	if h == nil {
		return ""
	}
	f, ok := h.Lookup(field)
	if !ok {
		return ""
	}
	if list := mailboxes(f); len(list) == 1 && strings.Contains(list[0].Addr, "@") {
		return list[0].Addr
	}
	return ""
}

// named returns the one address the transport header fields give a display
// name, or "" when there are none or several.
func (r *resolver) named(name string) string {
	h := r.transport()
	if h == nil || name == "" {
		return ""
	}
	if r.byName == nil {
		r.byName = map[string]string{}
		for _, field := range []string{"From", "To", "Cc", "Sender", "Reply-To"} {
			f, ok := h.Lookup(field)
			if !ok {
				continue
			}
			for _, a := range mailboxes(f) {
				if a.Name == "" || !strings.Contains(a.Addr, "@") {
					continue
				}
				key := strings.ToLower(a.Name)
				if old, ok := r.byName[key]; !ok {
					r.byName[key] = a.Addr
				} else if !asciiEqualFold(old, a.Addr) {
					r.byName[key] = ""
				}
			}
		}
	}
	return r.byName[strings.ToLower(name)]
}

func mailboxes(f eml.Field) []item.Address {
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

func (m *Message) transportHeader() *eml.Header {
	s, ok := m.String(PidTagTransportMessageHeaders)
	if !ok || s == "" {
		return nil
	}
	parsed, err := eml.Parse([]byte(s), eml.WithoutEmbeddedMessages())
	if err != nil {
		return nil
	}
	return &parsed.Root.Header
}

// authors returns the party the message is from and, when someone else sent it,
// the party that did.
func (m *Message) authors() (from, by party, fromField, byField string) {
	from, by = m.party(representing), m.party(sender)
	if from.empty() {
		return by, party{}, "From", ""
	}
	return from, by, "From", "Sender"
}

// From returns PidTagSentRepresenting*, or else PidTagSender* (MS-OXCMAIL
// section 2.1.3.1). An Exchange address is given as its SMTP address where the
// message itself tells it, with the distinguished name in X500.
func (m *Message) From() []item.Address {
	from, _, field, _ := m.authors()
	if from.empty() {
		return nil
	}
	r := resolver{m: m}
	return []item.Address{r.address(from, field)}
}

// Sender returns PidTagSender* when the message is sent on behalf of someone
// with a different address.
func (m *Message) Sender() (item.Address, bool) {
	from, by, fromField, byField := m.authors()
	if by.empty() {
		return item.Address{}, false
	}
	r := resolver{m: m}
	a, b := r.address(by, byField), r.address(from, fromField)
	if asciiEqualFold(a.Addr, b.Addr) {
		return item.Address{}, false
	}
	return a, true
}

// To returns the recipients of type [RecipientTo].
func (m *Message) To() []item.Address { return m.recipientList(RecipientTo) }

// Cc returns the recipients of type [RecipientCc].
func (m *Message) Cc() []item.Address { return m.recipientList(RecipientCc) }

// Bcc returns the recipients of type [RecipientBcc].
func (m *Message) Bcc() []item.Address { return m.recipientList(RecipientBcc) }

func (m *Message) recipientList(t RecipientType) []item.Address {
	// A table that cannot be read is reported by Defects.
	list, _ := m.RecipientTable()
	r := resolver{m: m}
	var out []item.Address
	for _, x := range list {
		if x.Type() == t {
			out = append(out, r.address(x.party(), ""))
		}
	}
	return out
}

// ReplyTo returns the one-off addresses of PidTagReplyRecipientEntries. Other
// kinds of entry need an address book and are left out.
func (m *Message) ReplyTo() []item.Address {
	b, ok := m.Binary(PidTagReplyRecipientEntries)
	if !ok {
		return nil
	}
	entries, _ := ParseEntryList(b)
	var out []item.Address
	var r resolver
	r.m = m
	for _, e := range entries {
		if o, err := ParseOneOff(e, m.Encoding()); err == nil {
			out = append(out, r.address(party{name: o.Name, addressType: o.AddressType, email: o.Address}, ""))
		}
	}
	return out
}

// Sent returns PidTagClientSubmitTime. Stored times are in UTC and say nothing
// about the author's zone, so ZoneKnown is false.
func (m *Message) Sent() (item.Date, bool) { return m.Date(item.DateClientSubmit) }

// Date returns PidTagClientSubmitTime, PidTagMessageDeliveryTime or
// PidTagCreationTime.
func (m *Message) Date(source item.DateSource) (item.Date, bool) {
	var id ID
	switch source {
	case item.DateClientSubmit:
		id = PidTagClientSubmitTime
	case item.DateDelivery:
		id = PidTagMessageDeliveryTime
	case item.DateCreation:
		id = PidTagCreationTime
	default:
		return item.Date{}, false
	}
	t, ok := m.Time(id)
	return item.Date{Time: t}, ok
}

// identifiers returns the message identifiers of a property, or of the
// transport header field of the given name when the property is absent.
func (m *Message) identifiers(id ID, field string) []string {
	if s, ok := m.String(id); ok {
		ids, _ := eml.ParseMessageIDs([]byte(s))
		return ids
	}
	if h := m.transportHeader(); h != nil {
		if f, ok := h.Lookup(field); ok {
			return f.IDs()
		}
	}
	return nil
}

// MessageID returns PidTagInternetMessageId.
func (m *Message) MessageID() string {
	if ids := m.identifiers(PidTagInternetMessageId, "Message-ID"); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// InReplyTo returns PidTagInReplyToId.
func (m *Message) InReplyTo() []string { return m.identifiers(PidTagInReplyToId, "In-Reply-To") }

// References returns PidTagInternetReferences.
func (m *Message) References() []string {
	return m.identifiers(PidTagInternetReferences, "References")
}

// ConversationTopic returns PidTagConversationTopic.
func (m *Message) ConversationTopic() (string, bool) { return m.String(PidTagConversationTopic) }

// ConversationIndex returns PidTagConversationIndex.
func (m *Message) ConversationIndex() []byte {
	b, _ := m.Binary(PidTagConversationIndex)
	return b
}

// textBody returns a body held as a string property.
func (m *Message) textBody(k Key, contentType string) *item.Body {
	p, ok := m.Props.Find(k, TypeUnicode, TypeString8)
	if !ok {
		return nil
	}
	body := &item.Body{ContentType: contentType, Charset: "utf-16le", Content: p.Value(0), Decode: utf16String}
	if p.Type() == TypeString8 {
		e := m.Encoding()
		body.Charset = e.Name()
		body.Decode = func(b []byte) string { return narrowString(b, e) }
	}
	return body
}

// TextBody returns PidTagBody, or nil when there is none.
func (m *Message) TextBody() (*item.Body, error) {
	return m.textBody(PidTagBody, "text/plain"), nil
}

// HTMLBody returns PidTagHtml, held as bytes in the charset of
// PidTagInternetCodepage, or else PidTagBodyHtml.
func (m *Message) HTMLBody() (*item.Body, error) {
	p, ok := m.Props.Find(PidTagHtml, TypeBinary)
	if !ok {
		return m.textBody(PidTagBodyHtml, "text/html"), nil
	}
	body := &item.Body{ContentType: "text/html", Content: p.Value(0)}
	if n, ok := m.Int32(PidTagInternetCodepage); ok && n == 1200 {
		body.Charset, body.Decode = "utf-16le", utf16String
		return body, nil
	}
	var e charset.Encoding
	if n, ok := m.Int32(PidTagInternetCodepage); ok {
		if found, ok := lookupCodePage(int(n)); ok {
			e = found
		} else {
			e = m.Encoding()
		}
	} else {
		e = m.Encoding()
	}
	body.Charset = e.Name()
	body.Decode = func(b []byte) string {
		s, _ := e.Decode(b)
		return s
	}
	return body, nil
}

// RTFCompressed returns PidTagRtfCompressed as stored (MS-OXRTFCP), or nil.
func (m *Message) RTFCompressed() item.Content {
	p, ok := m.Props.Find(PidTagRtfCompressed, TypeBinary)
	if !ok {
		return nil
	}
	return p.Value(0)
}

// RTFBody returns nil: the compressed form is given by
// [Message.RTFCompressed].
func (m *Message) RTFBody() (*item.Body, error) { return nil, nil }

// Attachments returns the attachment table as the item view shows it.
func (m *Message) Attachments() ([]item.Attachment, error) {
	list, err := m.AttachmentTable()
	out := make([]item.Attachment, 0, len(list))
	for _, a := range list {
		out = append(out, a.view())
	}
	return out, err
}

func (a *Attachment) view() item.Attachment {
	v := item.Attachment{FileName: a.FileName(), ContentID: a.ContentID(),
		ContentLocation: a.text(PidTagAttachContentLocation), Content: a.Data()}
	v.Inline = v.ContentID != "" && !asciiEqualFold(a.text(PidTagAttachContentDisposition), "attachment")
	if a.HasMessage() {
		v.Embedded = func() (item.Item, error) {
			m, err := a.Message()
			if m == nil {
				if err == nil {
					err = errNoMessage
				}
				return nil, err
			}
			return m, err
		}
		v.ContentType = "message/rfc822"
		return v
	}
	v.ContentType = strings.ToLower(strings.TrimSpace(a.MIMEType()))
	if v.ContentType == "" || v.ContentType == "application/octet-stream" {
		if t := filetype.ByName(v.FileName); t != "" {
			v.ContentType, v.ContentTypeInferred = t, true
		} else {
			v.ContentType = "application/octet-stream"
		}
	}
	return v
}

// Provenance returns where the message was read from; see [WithProvenance].
func (m *Message) Provenance() item.Provenance {
	p := m.provenance
	p.Folder = slices.Clip(p.Folder)
	return p
}
