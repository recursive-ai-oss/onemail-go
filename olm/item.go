package olm

import (
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/internal/filetype"
	"recursiveai.org/go/onemail/internal/inmem"
	"recursiveai.org/go/onemail/item"
)

// Item is one record of an archive. It implements [item.Item].
//
// An item holds its record in memory; its attachments are read from the
// archive, which must still be open. It is safe for concurrent use.
type Item struct {
	record     *Element
	kind       item.Kind
	entry      string
	entryIndex int
	mail       bool
	prov       item.Provenance

	subject     *string
	from, to    []item.Address
	cc, bcc     []item.Address
	replyTo     []item.Address
	sender      *item.Address
	dates       [item.DateCreation + 1]*item.Date
	text, html  *string
	attachments []item.Attachment
	topic       *string
	index       []byte
	defects     []item.Defect
	maxDefects  int
}

var _ item.Item = (*Item)(nil)

// The elements that hold the subject, the categories and the attachments of
// each kind of record.
var subjectElements = map[string]string{
	"email": "OPFMessageCopySubject", "appointment": "OPFCalendarEventCopySummary",
	"contact": "OPFContactCopyDisplayName", "task": "OPFTaskCopyName", "note": "OPFNoteCopyTitle",
	"group": "OPFGroupCopyDisplayName",
}

var categoryLists = map[string]string{
	"email": "OPFMessageCopyCategoryList", "appointment": "OPFCalendarEventCopyCategoryList",
	"contact": "OPFContactCopyCategoryList", "task": "OPFTaskCopyCategoryList",
	"group": "OPFGroupCopyCategoryList",
}

var attachmentLists = map[string]struct{ list, element string }{
	"email":       {"OPFMessageCopyAttachmentList", "messageAttachment"},
	"appointment": {"OPFCalendarEventCopyAttachmentList", "appointmentAttachment"},
}

func (a *Archive) newItem(el *Element, l located, place int, folder []string, mail bool, index int64, damaged bool) (*Item, error) {
	it := &Item{
		record: el, kind: recordKinds[el.Name], entry: l.entry.Name, entryIndex: place, mail: mail,
		prov: item.Provenance{Format: item.FormatOLM, Folder: folder, Offset: l.entry.Offset,
			Length: l.length, Index: index},
		maxDefects: a.cfg.limits.MaxDefects,
	}
	lost := false
	// The zip entries the record's attachments are read from.
	var holds []string
	switch el.Name {
	case "email":
		it.from = it.addresses("OPFMessageCopyFromAddresses")
		it.to = it.addresses("OPFMessageCopyToAddresses")
		it.cc = it.addresses("OPFMessageCopyCCAddresses")
		it.bcc = it.addresses("OPFMessageCopyBCCAddresses")
		it.replyTo = it.addresses("OPFMessageCopyReplyToAddresses")
		if s := it.addresses("OPFMessageCopySenderAddress"); len(s) > 0 {
			it.sender = &s[0]
		}
		it.dates[item.DateClientSubmit] = it.date("OPFMessageCopySentTime")
		it.dates[item.DateDelivery] = it.date("OPFMessageCopyReceivedTime")
		it.emailBody()
		if t := el.Child("OPFMessageCopyThreadTopic"); t != nil {
			it.topic = &t.Text
		}
		if s := strings.Join(strings.Fields(el.ChildText("OPFMessageCopyThreadIndex")), ""); s != "" {
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				it.defect(DefectBadBase64)
			} else {
				it.index = b
			}
		}
	case "appointment":
		it.to = it.attendees()
		it.bodies("OPFCalendarEventCopyDescriptionPlain", "OPFCalendarEventCopyDescription")
	case "contact":
		it.bodies("OPFContactCopyNotesPlain", "OPFContactCopyNotes")
	case "task":
		it.bodies("OPFTaskCopyNotePlain", "OPFTaskCopyNote")
	case "note":
		it.bodies("", "OPFNoteCopyText")
		it.dates[item.DateCreation] = it.date("OPFNoteCopyCreationDate")
	}
	if s := el.ChildText(subjectElements[el.Name]); s != "" {
		it.subject = &s
	} else if el.Name == "contact" {
		var parts []string
		for _, n := range []string{"OPFContactCopyFirstName", "OPFContactCopyMiddleName", "OPFContactCopyLastName"} {
			if v := el.ChildText(n); v != "" {
				parts = append(parts, v)
			}
		}
		if len(parts) > 0 {
			s := strings.Join(parts, " ")
			it.subject = &s
		}
	} else if el.Name == "category" {
		if s, ok := el.Attr("OPFCategoryCopyName"); ok {
			it.subject = &s
		}
	}
	if names, ok := attachmentLists[el.Name]; ok {
		for _, at := range el.Child(names.list).ChildrenNamed(names.element) {
			attachment, gone, err := a.newAttachment(it, at)
			if err != nil {
				return nil, err
			}
			lost = lost || gone
			if c, ok := attachment.Content.(*content); ok {
				holds = append(holds, c.entry.Name)
			}
			it.attachments = append(it.attachments, attachment)
		}
	}
	if a.cfg.recovery {
		it.prov.Recovery = a.recoveryOf(it, l, damaged, lost && len(a.Damage()) > 0, holds)
	}
	return it, nil
}

func (a *Archive) newAttachment(it *Item, el *Element) (at item.Attachment, lost bool, err error) {
	at.FileName, _ = el.Attr("OPFAttachmentName")
	ct, _ := el.Attr("OPFAttachmentContentType")
	at.ContentType = strings.ToLower(strings.TrimSpace(ct))
	if at.ContentType == "" || at.ContentType == "application/octet-stream" {
		if t := filetype.ByName(at.FileName); t != "" {
			at.ContentType, at.ContentTypeInferred = t, true
		} else {
			at.ContentType = "application/octet-stream"
		}
	}
	at.ContentID, _ = el.Attr("OPFAttachmentContentID")
	at.ContentID = strings.TrimSuffix(strings.TrimPrefix(at.ContentID, "<"), ">")
	if s, ok := el.Attr("OPFAttachmentContentFileSize"); ok {
		if _, ok := number(s); !ok {
			it.defect(DefectBadNumber)
		}
	}
	url, _ := el.Attr("OPFAttachmentURL")
	e, err := a.attachment(url)
	if err != nil {
		return at, false, err
	}
	if e == nil {
		it.defect(DefectAttachmentMissing)
		at.Content, at.Missing = item.Bytes(nil), true
		return at, true, nil
	}
	if a.cfg.recovery {
		// Once for each entry, however many records name it.
		if _, done := a.checked.LoadOrStore(e.Name, true); !done {
			err := a.drainAttachment(e)
			// A file that cannot be read, closed for one, is not a damaged entry.
			if failed := a.src.failure(); failed != nil {
				return at, false, failed
			}
			if err != nil {
				a.entryFailed(e.Name, err)
				a.damage.add(Damage{Kind: DamagedEntry, Offset: e.Offset, Length: e.CompressedSize, Entry: e.Name})
			}
		}
		lost = a.damagedEntry(e.Name)
	}
	at.Content = &content{archive: a, entry: e}
	return at, lost, nil
}

func (a *Archive) drainAttachment(e *zip.Entry) error {
	r, err := e.Open()
	if err != nil {
		if a.src.failure() == nil {
			a.short.Store(e.Name, int64(0))
		}
		return err
	}
	defer r.Close()
	n, err := io.Copy(io.Discard, r)
	if err != nil && n < e.Size && a.src.failure() == nil {
		a.short.Store(e.Name, n)
	}
	return err
}

// content is an attachment file. Its size is the entry's.
type content struct {
	archive *Archive
	entry   *zip.Entry
}

func (c *content) Size() (int64, error) {
	// An entry found to be cut has, with recovery, what decoded of it.
	if n, short := c.archive.short.Load(c.entry.Name); short && c.archive.cfg.recovery {
		return n.(int64), nil
	}
	return c.entry.Size, nil
}

func (c *content) Open() (io.ReadCloser, error) {
	r, err := c.entry.Open()
	if err != nil {
		c.lacks(0)
		return nil, c.failed(err)
	}
	return &contentReader{r: r, c: c}, nil
}

// failed records why the entry could not be read and returns the error to give.
func (c *content) failed(err error) error {
	if c.archive.src.failure() == nil {
		c.archive.entryFailed(c.entry.Name, err)
	}
	if errors.Is(err, zip.ErrLimit) {
		return &item.LimitError{Limit: "expansion", Max: c.archive.cfg.limits.MaxExpansionRatio}
	}
	return err
}

// lacks records that reading the entry gave only n bytes before it failed.
// With recovery, what decoded is the content, so bytes that are all there but
// fail their checksum are not missing any; without it, nothing of an entry
// that fails can be relied on.
func (c *content) lacks(n int64) {
	if c.archive.src.failure() == nil && (n < c.entry.Size || !c.archive.cfg.recovery) {
		c.archive.short.Store(c.entry.Name, n)
	}
}

// Incomplete reports that the entry has been found to be cut or damaged, by
// reading it.
func (c *content) Incomplete() bool {
	_, short := c.archive.short.Load(c.entry.Name)
	return short
}

type contentReader struct {
	r io.ReadCloser
	c *content
	n int64
}

func (r *contentReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	// A reader or a file that the caller closed says nothing about the entry.
	if err != nil && err != io.EOF && !errors.Is(err, fs.ErrClosed) {
		r.c.lacks(r.n)
		err = r.c.failed(err)
		// With recovery, what decoded is the content.
		if r.c.archive.cfg.recovery && r.c.archive.src.failure() == nil {
			err = io.EOF
		}
	}
	return n, err
}

// Close may be called while a Read is running. A Read after it returns an
// error matching [fs.ErrClosed].
func (r *contentReader) Close() error { return r.r.Close() }

func (it *Item) defect(code item.Code) {
	d := item.Defect{Family: Family, Code: code, Offset: -1, File: it.entry}
	if slices.Contains(it.defects, d) || len(it.defects) > it.maxDefects {
		return
	}
	if len(it.defects) == it.maxDefects {
		d.Code = item.DefectLimitExceeded
	}
	it.defects = append(it.defects, d)
}

func (it *Item) address(name, addr string) (item.Address, bool) {
	if name == "" && addr == "" {
		return item.Address{}, false
	}
	if addr == "" {
		it.defect(DefectAddressMissing)
	}
	return item.Address{Name: name, Addr: addr}, true
}

func (it *Item) addresses(list string) []item.Address {
	var out []item.Address
	for _, e := range it.record.Child(list).ChildrenNamed("emailAddress") {
		name, _ := e.Attr("OPFContactEmailAddressName")
		addr, _ := e.Attr("OPFContactEmailAddressAddress")
		if a, ok := it.address(name, addr); ok {
			out = append(out, a)
		}
	}
	return out
}

func (it *Item) attendees() []item.Address {
	var out []item.Address
	for _, e := range it.record.Child("OPFCalendarEventCopyAttendeeList").ChildrenNamed("appointmentAttendee") {
		name, _ := e.Attr("OPFCalendarAttendeeName")
		addr, _ := e.Attr("OPFCalendarAttendeeAddress")
		if a, ok := it.address(name, addr); ok {
			out = append(out, a)
		}
	}
	return out
}

// noDate is the first year Outlook uses to mean that there is no date
// (MS-OXOCAL: 4501-01-01).
const noDate = 4501

func parseDate(s string) (item.Date, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return item.Date{Time: t, ZoneKnown: true}, true
	}
	t, err := time.Parse("2006-01-02T15:04:05", s)
	if err != nil {
		return item.Date{}, false
	}
	return item.Date{Time: t}, true
}

// date reads a date element, noting what is wrong or doubtful about it.
func (it *Item) date(element string) *item.Date {
	s := strings.TrimSpace(it.record.ChildText(element))
	if s == "" {
		return nil
	}
	d, ok := parseDate(s)
	switch {
	case !ok:
		it.defect(DefectBadDate)
		return nil
	case d.Time.Year() >= noDate:
		return nil
	case !d.ZoneKnown:
		it.defect(DefectAmbiguousDateZone)
	}
	return &d
}

func (it *Item) bodies(plain, html string) {
	if s := it.record.ChildText(plain); s != "" {
		it.text = &s
	}
	if s := it.record.ChildText(html); s != "" {
		it.html = &s
	}
}

func (it *Item) emailBody() {
	body := it.record.ChildText("OPFMessageCopyBody")
	html := it.record.ChildText("OPFMessageCopyHTMLBody")
	either := html
	if either == "" {
		either = body
	}
	if either == "" {
		return
	}
	flag, known := it.flag("OPFMessageGetHasHTML")
	if !known {
		it.defect(DefectAmbiguousBodyKind)
		flag = html != "" && body != html || looksLikeHTML(either)
	}
	if flag {
		it.html = &either
		return
	}
	if body == "" {
		body = html
	}
	it.text = &body
}

// flag reads a yes-or-no element. ok is false when it is absent or unreadable.
func (it *Item) flag(element string) (set, ok bool) {
	e := it.record.Child(element)
	if e == nil {
		return false, false
	}
	n, ok := number(e.Text)
	if !ok {
		it.defect(DefectBadNumber)
	}
	return n != 0, ok
}

var htmlMarks = []string{"<!doctype html", "<html", "<head", "<body", "<div", "<p>", "<p ", "<br", "<span", "<table", "<meta"}

// looksLikeHTML reports whether text holds a common HTML tag.
func looksLikeHTML(s string) bool {
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			return false
		}
		s = s[i:]
		head := s[:min(len(s), 16)]
		for _, m := range htmlMarks {
			if len(head) >= len(m) && strings.EqualFold(head[:len(m)], m) {
				return true
			}
		}
		s = s[1:]
	}
}

// Element returns the whole record. The caller must not modify it.
func (it *Item) Element() *Element { return it.record }

// EntryName returns the name of the zip entry holding the record.
func (it *Item) EntryName() string { return it.entry }

// EntryIndex returns the record's place among the records of its entry, from 0.
func (it *Item) EntryIndex() int { return it.entryIndex }

// InMailTree reports whether the record is filed among the mail folders.
func (it *Item) InMailTree() bool { return it.mail }

// Categories returns the names of the item's categories.
func (it *Item) Categories() []string {
	var out []string
	for _, c := range it.record.Child(categoryLists[it.record.Name]).ChildrenNamed("category") {
		if name, ok := c.Attr("OPFCategoryCopyName"); ok {
			out = append(out, name)
		}
	}
	return out
}

// MIMESource returns the message as it was sent, where the record holds it. It
// is the text of the XML element, so its line endings are LF.
func (it *Item) MIMESource() (string, bool) {
	e := it.record.Child("OPFMessageCopySource")
	if e == nil {
		return "", false
	}
	return e.Text, true
}

// Kind returns the sort of record. A category is [item.KindOther].
func (it *Item) Kind() item.Kind { return it.kind }

// Subject returns the subject, title or name of the record.
func (it *Item) Subject() (string, bool) { return value(it.subject) }

func value(s *string) (string, bool) {
	if s == nil {
		return "", false
	}
	return *s, true
}

// Sender returns the sender stated apart from the authors.
func (it *Item) Sender() (item.Address, bool) {
	if it.sender == nil {
		return item.Address{}, false
	}
	return *it.sender, true
}

// From returns the authors of a message.
func (it *Item) From() []item.Address { return it.from }

// To returns the recipients of a message, or the attendees of an appointment.
func (it *Item) To() []item.Address { return it.to }

// Cc returns the copy recipients.
func (it *Item) Cc() []item.Address { return it.cc }

// Bcc returns the blind copy recipients.
func (it *Item) Bcc() []item.Address { return it.bcc }

// ReplyTo returns where replies are asked to go.
func (it *Item) ReplyTo() []item.Address { return it.replyTo }

// Sent returns when a message was submitted.
func (it *Item) Sent() (item.Date, bool) { return it.Date(item.DateClientSubmit) }

// Date returns a message's submit or delivery time, or a note's creation time.
func (it *Item) Date(source item.DateSource) (item.Date, bool) {
	if int(source) >= len(it.dates) || it.dates[source] == nil {
		return item.Date{}, false
	}
	return *it.dates[source], true
}

// identifiers reads an element of a message that holds message identifiers.
func (it *Item) identifiers(element string) []string {
	if it.record.Name != "email" {
		return nil
	}
	return strings.FieldsFunc(it.record.ChildText(element), func(r rune) bool {
		return r == '<' || r == '>' || r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

// MessageID returns the message identifier without angle brackets.
func (it *Item) MessageID() string {
	if ids := it.identifiers("OPFMessageCopyMessageID"); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// InReplyTo returns the identifiers of the messages answered.
func (it *Item) InReplyTo() []string { return it.identifiers("OPFMessageCopyInReplyTo") }

// References returns the identifiers of the thread.
func (it *Item) References() []string { return it.identifiers("OPFMessageCopyReferences") }

// ConversationTopic returns the thread topic of a message.
func (it *Item) ConversationTopic() (string, bool) { return value(it.topic) }

// ConversationIndex returns the thread index of a message.
func (it *Item) ConversationIndex() []byte { return it.index }

func body(contentType string, s *string) *item.Body {
	if s == nil {
		return nil
	}
	return &item.Body{ContentType: contentType, Charset: "utf-8", Content: inmem.Text(*s)}
}

// TextBody returns the plain text body. The file holds characters, not bytes of
// a charset, so bodies are given as UTF-8.
func (it *Item) TextBody() (*item.Body, error) { return body("text/plain", it.text), nil }

// HTMLBody returns the HTML body.
func (it *Item) HTMLBody() (*item.Body, error) { return body("text/html", it.html), nil }

// RTFBody returns nil: archives hold no rich text.
func (it *Item) RTFBody() (*item.Body, error) { return nil, nil }

// Attachments returns the attachments of a message or appointment. One whose
// file is missing is listed with empty content.
func (it *Item) Attachments() ([]item.Attachment, error) { return it.attachments, nil }

// Defects returns what was repaired or doubtful in this record.
func (it *Item) Defects() []item.Defect { return slices.Clone(it.defects) }

// Provenance says where the record is: its folder, and the range of the file
// its zip entry covers.
func (it *Item) Provenance() item.Provenance { return it.prov }
