package convert

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
	"recursiveai.org/go/onemail/sniff"
	"recursiveai.org/go/onemail/tnef"
)

func pstNID(n uint32) ndb.NID { return ndb.NID(n) }

type itemClass uint8

const (
	classMessage itemClass = iota
	classCalendar
	classContact
	classOther
)

func hasClass(class, want string) bool {
	return len(class) >= len(want) && strings.EqualFold(class[:len(want)], want) &&
		(len(class) == len(want) || class[len(want)] == '.')
}

func (s *srcItem) class() itemClass {
	switch {
	case s.text != nil && s.card:
		return classContact
	case s.text != nil:
		return classCalendar
	case s.mapi != nil:
		c := s.mapi.Class()
		switch {
		case hasClass(c, "IPM.Appointment"), hasClass(c, "IPM.Task"):
			return classCalendar
		case hasClass(c, "IPM.Contact"), hasClass(c, "IPM.DistList"):
			return classContact
		}
	case s.olm != nil:
		switch s.olm.Kind() {
		case item.KindMessage:
			return classMessage
		case item.KindAppointment, item.KindTask, item.KindNote:
			return classCalendar
		case item.KindContact, item.KindDistributionList:
			return classContact
		}
		return classOther
	}
	return classMessage
}

// encode puts an item in the form of the target. A nil entry comes with the
// reason the item is skipped, or with an error.
func (c *config) encode(s *srcItem, to Target) (*StoreEntry, SkipReason, error) {
	e := &StoreEntry{Kind: EntryMessage, Folder: s.folder, Subject: s.subject(), Flags: s.flags, Keywords: s.keywords,
		Received: s.arrival(), Sent: s.sent(), Item: s.view, classes: s.classes, ipm: s.ipm}
	if s.view != nil {
		if from := s.view.From(); len(from) > 0 {
			e.Sender = from[0].Addr
		}
	}
	class := s.class()
	var err error
	switch {
	case to.mailStore() && (class == classCalendar || class == classContact):
		if c.store.skipOther {
			return nil, SkipOtherItems, nil
		}
		if class == classCalendar {
			err = c.calendarEntry(s, e, TargetICS)
		} else {
			err = c.cardEntry(s, e, TargetVCard)
		}
	case to.mailStore():
		if class == classOther {
			return nil, SkipNotMail, nil
		}
		err = c.messageEntry(s, e)
	case to.calendar():
		if class != classCalendar {
			return nil, SkipNotCalendarItem, nil
		}
		err = c.calendarEntry(s, e, to)
	case to.card():
		if class != classContact {
			return nil, SkipNotContactItem, nil
		}
		err = c.cardEntry(s, e, to)
	default:
		switch {
		case s.text != nil:
			return nil, SkipNotMail, nil
		case s.olm != nil && class == classOther:
			return nil, SkipNotMail, nil
		case s.olm != nil && (class != classMessage || to == TargetTNEF):
			return nil, SkipNotMAPIConvertible, nil
		}
		err = c.propertyEntry(s, e, to)
	}
	if err != nil {
		return nil, "", err
	}
	return e, "", nil
}

func (c *config) options() []Option {
	return []Option{func(to *config) { *to = *c }}
}

func buffered(write func(io.Writer) error) (item.Content, error) {
	var b bytes.Buffer
	if err := write(&b); err != nil {
		return nil, err
	}
	return item.Bytes(b.Bytes()), nil
}

func writerTo(w io.WriterTo) (item.Content, error) {
	return buffered(func(to io.Writer) error { _, err := w.WriteTo(to); return err })
}

// messageEntry gives the message of an item as MIME.
func (c *config) messageEntry(s *srcItem, e *StoreEntry) (err error) {
	e.Extension = ".eml"
	switch {
	case s.mime != nil:
		e.Content = s.raw
		return nil
	case s.mapi != nil:
		m, losses, err := ToMIME(s.mapi, c.options()...)
		if err != nil {
			return err
		}
		e.Losses = losses
		e.Content, err = writerTo(m)
		return err
	}
	m, losses, err := c.olmMessage(s.olm, c.bcc)
	if err != nil {
		return err
	}
	e.Losses = losses
	e.Content, err = writerTo(m)
	return err
}

func formLosses(e *StoreEntry, family item.Family, losses []cl.Loss) {
	for _, l := range losses {
		e.Losses = append(e.Losses, item.Loss{Family: family, Name: l.Property, Kind: item.LossApproximated,
			Code: l.Code, Reason: "the form cannot carry it as it was"})
	}
}

// inForm rewrites an iCalendar or vCard stream in one of its JSON or XML forms.
func inForm(e *StoreEntry, text []byte, to Target) error {
	var out []byte
	var losses []cl.Loss
	family := item.FamilyICalendar
	switch to {
	case TargetICS:
		e.Content, e.Extension = item.Bytes(text), ".ics"
		return nil
	case TargetVCard:
		e.Content, e.Extension = item.Bytes(text), ".vcf"
		return nil
	}
	doc, err := cl.Parse(text)
	if err != nil {
		return err
	}
	switch to {
	case TargetJCal:
		out, losses = doc.JSON()
	case TargetXCal:
		out, losses = doc.XCal()
	case TargetJCard:
		out, losses = doc.JSON()
		family = item.FamilyVCard
	case TargetXCard:
		out, losses = doc.XCard()
		family = item.FamilyVCard
	}
	e.Content, e.Extension = item.Bytes(out), "."+string(to)
	formLosses(e, family, losses)
	return nil
}

func (c *config) calendarEntry(s *srcItem, e *StoreEntry, to Target) error {
	e.Kind = EntryCalendar
	text := s.text
	if text == nil {
		var cal *calendar.Calendar
		var err error
		if s.mapi != nil {
			cal, e.Losses, err = ToICalendar(s.mapi, c.options()...)
		} else {
			cal, e.Losses, err = OLMToICalendar(s.olm, c.options()...)
		}
		if err != nil {
			return err
		}
		content, err := writerTo(cal)
		if err != nil {
			return err
		}
		if text, err = readContent(content); err != nil {
			return err
		}
	}
	return inForm(e, text, to)
}

func (c *config) cardEntry(s *srcItem, e *StoreEntry, to Target) error {
	e.Kind = EntryContact
	text := s.text
	if text == nil {
		var file *contact.File
		var err error
		if s.mapi != nil {
			file, e.Losses, err = ToVCard(s.mapi, c.options()...)
		} else {
			file, e.Losses, err = OLMToVCard(s.olm, c.options()...)
		}
		if err != nil {
			return err
		}
		content, err := writerTo(file)
		if err != nil {
			return err
		}
		if text, err = readContent(content); err != nil {
			return err
		}
	}
	return inForm(e, text, to)
}

// propertyEntry gives an item as Outlook properties, and as MSG or TNEF.
func (c *config) propertyEntry(s *srcItem, e *StoreEntry, to Target) error {
	m := s.mapi
	switch {
	case m != nil:
	case s.mime != nil:
		var err error
		if m, e.Losses, err = FromMIME(s.mime, c.options()...); err != nil {
			return err
		}
		applyState(m, s, e)
		cutByLimits(s.mime, e)
	default:
		// An Outlook item keeps blind recipients, so the message it is made
		// from has them.
		view, losses, err := c.olmMessage(s.olm, true)
		if err != nil {
			return err
		}
		var more item.LossReport
		if m, more, err = FromMIME(view, c.options()...); err != nil {
			return err
		}
		e.Losses = append(losses, more...)
		applyState(m, s, e)
	}
	e.Message = m
	lose := func(name, code, reason string) {
		e.Losses = append(e.Losses, item.Loss{Family: item.FamilyMAPI, Name: name, Kind: item.LossApproximated,
			Code: item.Code(code), Reason: reason})
	}
	switch to {
	case TargetMSG:
		var b bytes.Buffer
		findings, err := msg.Write(&b, m)
		if err != nil {
			return err
		}
		e.Losses = append(e.Losses, MessageFileLosses(findings)...)
		e.Content, e.Extension = item.Bytes(b.Bytes()), ".msg"
	case TargetTNEF:
		var b bytes.Buffer
		losses, err := tnef.Write(&b, m, c.tnefOptions...)
		if err != nil {
			return err
		}
		for _, l := range losses {
			name := l.Object
			if l.Key != nil {
				name = strings.TrimPrefix(name+" "+fmt.Sprint(l.Key), " ")
			}
			lose(name, string(CodeTNEFWriterLimit), l.Reason)
		}
		e.Content, e.Extension = item.Bytes(b.Bytes()), ".tnef"
	}
	return nil
}

// MessageFileLosses puts what [msg.Write] changed or left out in writing a
// message file into the form of a loss report. The writer's rewrites that lose
// no content are [item.LossInternal].
func MessageFileLosses(findings []msg.Finding) item.LossReport {
	var out item.LossReport
	for _, f := range findings {
		kind := item.LossDropped
		switch f.Code {
		// Nothing of content: an empty string says no more than a missing one.
		case msg.FindingPropertyAdjusted, msg.FindingStringConverted, msg.FindingEmptyStringDropped:
			kind = item.LossInternal
		case msg.FindingDuplicateProperty, msg.FindingStringNotRepresentable, msg.FindingUnsupportedCodePage,
			msg.FindingFixedValueResized, msg.FindingOddStringLength:
			kind = item.LossApproximated
		}
		out = append(out, item.Loss{Family: item.FamilyMAPI, Name: f.Property, Kind: kind, Code: f.Code,
			Reason: f.String(), Path: f.Location})
	}
	return out
}

// cutByLimits reports a message that the reader's limits did not read whole:
// what is made from its structure then lacks part of it.
func cutByLimits(m *eml.Message, e *StoreEntry) {
	for _, d := range m.Defects() {
		switch d.Code {
		case eml.DefectTotalSizeLimitExceeded, eml.DefectDepthLimitExceeded, eml.DefectEntityLimitExceeded,
			eml.DefectHeaderLimitExceeded, eml.DefectHeaderFieldLimitExceeded:
			e.Losses = append(e.Losses, item.Loss{Family: item.FamilyMIME, Name: string(d.Code), Kind: item.LossDropped,
				Code: CodeLimitExceeded, Reason: "part of the message is over a limit of the reader"})
			return
		}
	}
}

// Values of PidTagMessageFlags, PidTagFlagStatus and PidTagLastVerbExecuted
// (MS-OXCMSG section 2.2.1.6, MS-OXOFLAG section 2.2.1.1 and MS-OXOMSG
// section 2.2.2.35).
const (
	mfRead         = 0x1
	mfUnsent       = 0x8
	flagFollowUp   = 2
	verbReply      = 102
	verbReplyAll   = 103
	verbForward    = 104
	tagFlagStatus  = mapi.PidTagFlagStatus
	tagLastVerb    = mapi.PidTagLastVerbExecuted
	tagMessageFlag = mapi.PidTagMessageFlags
)

// mapiState reads the flags and categories an Outlook item keeps.
func mapiState(m *mapi.Message) (item.Flags, []string) {
	var f item.Flags
	if v, ok := m.Int32(tagMessageFlag); ok {
		if v&mfRead != 0 {
			f |= item.FlagSeen
		}
		if v&mfUnsent != 0 {
			f |= item.FlagDraft
		}
	}
	if v, ok := m.Int32(tagFlagStatus); ok && v == flagFollowUp {
		f |= item.FlagFlagged
	}
	switch v, _ := m.Int32(tagLastVerb); v {
	case verbReply, verbReplyAll:
		f |= item.FlagAnswered
	case verbForward:
		f |= item.FlagForwarded
	}
	keywords, _ := m.Strings(mapi.PidNameKeywords)
	return f, keywords
}

// applyState keeps in the properties what a mail store recorded of a message.
func applyState(m *mapi.Message, s *srcItem, e *StoreEntry) {
	if s.stateful {
		v, _ := m.Int32(tagMessageFlag)
		v &^= mfRead | mfUnsent
		if s.flags.Has(item.FlagSeen) {
			v |= mfRead
		}
		if s.flags.Has(item.FlagDraft) {
			v |= mfUnsent
		}
		m.Props.Set(mapi.Int32(tagMessageFlag, v))
		if s.flags.Has(item.FlagFlagged) {
			m.Props.Set(mapi.Int32(tagFlagStatus, flagFollowUp))
		}
		switch {
		case s.flags.Has(item.FlagForwarded):
			m.Props.Set(mapi.Int32(tagLastVerb, verbForward))
		case s.flags.Has(item.FlagAnswered):
			m.Props.Set(mapi.Int32(tagLastVerb, verbReply))
		}
		if s.flags.Has(item.FlagDeleted) || s.flags.Has(item.FlagAnswered|item.FlagForwarded) {
			e.lose("flags", item.LossDropped, CodeFlagsNotCarried, "an Outlook item has no property for every flag")
		}
	}
	if len(s.keywords) > 0 {
		m.Props.Set(mapi.Strings(mapi.PidNameKeywords, s.keywords...))
	}
	if _, ok := m.Date(item.DateDelivery); !ok && !s.received.IsZero() {
		m.Props.Set(mapi.Time(mapi.PidTagMessageDeliveryTime, s.received))
	}
}

// olmMessage is the MIME form of a mail record of an Outlook for Mac archive:
// its own source where it holds one, and otherwise what its fields say.
func (c *config) olmMessage(it *olm.Item, bcc bool) (*eml.Message, item.LossReport, error) {
	if src, ok := it.MIMESource(); ok && sniff.Bytes([]byte(src)) == item.FormatEML {
		m, err := eml.Parse([]byte(src), c.store.mime...)
		return m, nil, err
	}
	m, losses, err := c.viewMIME(it)
	if err != nil {
		return nil, nil, err
	}
	if !bcc && len(it.Bcc()) > 0 {
		m.Root.Header.Del("Bcc")
		losses = append(losses, item.Loss{Family: item.Family(olm.Family), Name: "Bcc", Kind: item.LossDropped,
			Code: CodeBccNotWritten, Reason: "blind recipients are written only when asked"})
	}
	for _, x := range it.Unmapped() {
		losses = append(losses, item.Loss{Family: item.Family(olm.Family), Name: x.Name, Kind: item.LossDropped,
			Code: CodeUnmapped, Reason: "has no header or part in a message"})
	}
	return m, losses, nil
}

const maxViewDepth = 8

// ItemToMIME builds a message from what every item answers: subject, people,
// dates, identifiers, bodies and attachments. It is for items with no MIME of
// their own and no Outlook properties, such as the records of Outlook for Mac;
// use [ToMIME] for an Outlook item. Bcc is written, as a mail client's saved
// copy has it. An RTF body and properties of the item's own format are not
// carried. The result has a Date field only when the item has a date.
func ItemToMIME(it item.Item, opts ...Option) (*eml.Message, item.LossReport, error) {
	return newConfig(opts).viewMIME(it)
}

func (c *config) viewMIME(it item.Item) (*eml.Message, item.LossReport, error) {
	return c.viewAt(it, 0)
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return ' '
		}
		return r
	}, s)
}

func addresses(list []item.Address) []eml.Address {
	var out []eml.Address
	for _, a := range list {
		out = append(out, eml.Address{Name: clean(a.Name), Addr: clean(a.Addr)})
	}
	return out
}

func identifier(s string) string {
	s = strings.Trim(clean(s), "<> ")
	return strings.ReplaceAll(s, " ", "")
}

func (c *config) viewAt(it item.Item, depth int) (*eml.Message, item.LossReport, error) {
	var losses item.LossReport
	lose := func(name string, code item.Code, reason string) {
		losses = append(losses, item.Loss{Family: item.Family(it.Provenance().Format), Name: name, Kind: item.LossDropped,
			Code: code, Reason: reason})
	}
	d := &eml.Draft{From: addresses(it.From()), To: addresses(it.To()), Cc: addresses(it.Cc()),
		Bcc: addresses(it.Bcc()), ReplyTo: addresses(it.ReplyTo())}
	subject, hasSubject := it.Subject()
	d.Subject = clean(subject)
	if a, ok := it.Sender(); ok && (len(d.From) == 0 || d.From[0].Addr != a.Addr) {
		d.Sender = &eml.Address{Name: clean(a.Name), Addr: clean(a.Addr)}
	}
	// A draft needs a date, an author, a recipient and an identifier; what
	// the item does not have is taken out again.
	var missing []string
	sent, ok := it.Sent()
	if d.Date = sent.Time; !ok || d.Date.IsZero() {
		d.Date = time.Unix(0, 0).UTC()
		missing = append(missing, "Date")
	}
	placeholder := []eml.Address{{Addr: "nobody@invalid"}}
	if len(d.From) == 0 {
		d.From = placeholder
		missing = append(missing, "From")
	}
	if len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
		d.To = placeholder
		missing = append(missing, "To")
	}
	if d.MessageID = identifier(it.MessageID()); d.MessageID == "" {
		d.MessageID = "none@invalid"
		missing = append(missing, "Message-ID")
	}
	if !hasSubject {
		missing = append(missing, "Subject")
	}
	for _, v := range it.InReplyTo() {
		d.InReplyTo = append(d.InReplyTo, identifier(v))
	}
	for _, v := range it.References() {
		d.References = append(d.References, identifier(v))
	}
	digest := sha256.New()
	for _, b := range []struct {
		get func() (*item.Body, error)
		to  *string
	}{{it.TextBody, &d.Text}, {it.HTMLBody, &d.HTML}} {
		body, err := b.get()
		if err != nil {
			return nil, nil, err
		}
		if body == nil {
			continue
		}
		if *b.to, err = body.Text(); err != nil {
			return nil, nil, err
		}
		io.WriteString(digest, *b.to)
		digest.Write([]byte{0})
	}
	list, err := it.Attachments()
	if err != nil {
		return nil, nil, err
	}
	for _, a := range list {
		at := eml.Attachment{Name: clean(a.FileName), ContentType: clean(a.ContentType), ContentID: identifier(a.ContentID),
			Inline: a.Inline, Content: a.Content}
		if at.Content == nil && a.Embedded != nil && depth < maxViewDepth {
			inner, err := a.Embedded()
			if err != nil {
				return nil, nil, err
			}
			m, more, err := c.viewAt(inner, depth+1)
			if err != nil {
				return nil, nil, err
			}
			losses = append(losses, more...)
			if at.Content, err = writerTo(m); err != nil {
				return nil, nil, err
			}
			at.ContentType = "message/rfc822"
		}
		if at.Content == nil {
			lose(a.FileName, CodeAttachmentWithoutData, "the attachment has no data")
			continue
		}
		r, err := at.Content.Open()
		if err != nil {
			lose(a.FileName, CodeAttachmentWithoutData, "the attachment's data cannot be read")
			continue
		}
		// The boundaries are made from all the content, so no content can
		// hold one.
		_, err = io.Copy(digest, r)
		r.Close()
		if err != nil {
			return nil, nil, err
		}
		io.WriteString(digest, at.Name+"\x00"+at.ContentType+"\x00"+at.ContentID+"\x00")
		d.Attachments = append(d.Attachments, at)
	}
	sum := digest.Sum(nil)
	d.Boundary = c.boundaries
	if d.Boundary == nil {
		n := 0
		d.Boundary = func() string {
			n++
			return fmt.Sprintf("=_onemail_%x_%d", sum[:12], n)
		}
	}
	m, err := d.Message()
	if err != nil {
		return nil, nil, err
	}
	for _, name := range missing {
		m.Root.Header.Del(name)
	}
	return m, losses, nil
}

// sourceOf makes a store item of one item held by itself.
func sourceOf(it item.Item) (*srcItem, error) {
	var s *srcItem
	switch v := it.(type) {
	case *eml.Message:
		raw, err := writerTo(v)
		if err != nil {
			return nil, err
		}
		s = &srcItem{mime: v, view: v, raw: raw}
	case *mapi.Message:
		s = mapiItem(v, nil)
	case *pst.Message:
		s = mapiItem(v.Message, nil)
	case *olm.Item:
		s = &srcItem{olm: v, view: v, keywords: v.Categories()}
	case *contact.Card:
		file := cl.New()
		if err := file.Root.Add(v.Component); err != nil {
			return nil, err
		}
		s = &srcItem{text: file.Encode(), card: true, view: v}
	case *calendar.Component:
		doc := cl.New()
		root, err := cl.NewComponent("VCALENDAR")
		if err != nil {
			return nil, err
		}
		if _, err := root.Set("VERSION", "2.0"); err != nil {
			return nil, err
		}
		if _, err := root.Set("PRODID", calendar.ProductID); err != nil {
			return nil, err
		}
		if err := root.Add(v.Component); err != nil {
			return nil, err
		}
		if err := doc.Root.Add(root); err != nil {
			return nil, err
		}
		s = &srcItem{text: doc.Encode(), view: v}
	default:
		return nil, fmt.Errorf("%w: items of type %T", ErrSource, it)
	}
	s.keywords = slices.Clip(s.keywords)
	return s, nil
}
