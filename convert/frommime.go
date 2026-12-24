package convert

import (
	"bytes"
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/rtf"
)

// FromMIME converts a message to an Outlook item by the rules of MS-OXCMAIL
// section 2.2.
//
// Header fields become properties; one that has no property of its own becomes
// a named property of PS_INTERNET_HEADERS, and the whole header block is kept
// in PidTagTransportMessageHeaders. The message's text/plain, text/html and
// unnamed text/rtf parts become its bodies and every other part an
// attachment, attached messages being converted in turn. A clear-signed
// message becomes one attachment holding the whole signed part (MS-OXOSMIME
// section 2.1.3.1). A TNEF part is unpacked into the item, header fields taking
// precedence.
//
// Content is read from the message when it is used, so the message must stay
// open and unchanged while the item is in use.
//
// The options are [WithLimits], [WithTNEFKept], [WithTNEFOptions] and
// [WithPartHandler]. An error means that the message's bytes could not be read,
// or is the part handler's.
func FromMIME(m *eml.Message, opts ...Option) (*mapi.Message, item.LossReport, error) {
	im := &importer{c: newConfig(opts)}
	out, err := im.message(m, "", 0)
	if err != nil {
		return nil, nil, err
	}
	return out, im.r.Report(), nil
}

type importer struct {
	c        *config
	r        reporter
	messages int
}

func (im *importer) mime(name, path string, kind item.LossKind, code item.Code, reason string) {
	im.r.Add(item.Loss{Family: item.FamilyMIME, Name: name, Path: path, Kind: kind, Code: code, Reason: reason})
}

func at(path, name string) string {
	if path == "" {
		return name
	}
	return path + "/" + name
}

func set(o *mapi.Object, p ...mapi.Property) {
	for _, x := range p {
		o.Props.Set(x)
	}
}

func setText(o *mapi.Object, k mapi.Key, s string) {
	if s != "" {
		o.Props.Set(mapi.String(k, s))
	}
}

// part is a leaf of a message, or an attached message.
type part struct {
	e           *eml.Entity
	kind        string // media type
	disposition string
	alternative bool // a child of multipart/alternative
}

// parts returns the leaves of a message in order, without walking multiparts
// nested deeper than the limit.
func (im *importer) parts(root *eml.Entity, path string) []part {
	type next struct {
		e           *eml.Entity
		depth       int
		alternative bool
	}
	var out []part
	stack := []next{{e: root}}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kind, _ := n.e.ContentType()
		if n.e.Kind() == eml.KindMultipart {
			if n.depth >= im.c.limits.MaxPartDepth {
				im.mime("Content-Type", path, item.LossDropped, CodePartsTooDeep, "multiparts nested too deeply")
				continue
			}
			children := n.e.Parts()
			for i := len(children) - 1; i >= 0; i-- {
				stack = append(stack, next{children[i], n.depth + 1, kind == "multipart/alternative"})
			}
			continue
		}
		disposition, _ := n.e.Disposition()
		out = append(out, part{e: n.e, kind: kind, disposition: disposition, alternative: n.alternative})
	}
	return out
}

// body returns the index of the part that is the body of a media type, or -1:
// the last one among alternatives, else the first.
func body(parts []part, kind string, taken []bool) int {
	found := -1
	for i, p := range parts {
		if taken[i] || p.kind != kind || p.disposition == "attachment" || p.e.Kind() != eml.KindLeaf {
			continue
		}
		if kind == "text/rtf" && p.e.FileName() != "" {
			continue
		}
		if found < 0 || p.alternative {
			found = i
		}
	}
	return found
}

// manyEntities is how far a walk goes before it asks whether the tree has an
// end: only one built in memory can share its entities without bound.
const manyEntities = 10_000

// sharedWithoutBound returns the error [eml.Message.Attachments] gives for a
// tree that shares entities without bound, having looked first at whether the
// tree is long enough to be one.
func sharedWithoutBound(m *eml.Message) error {
	n := 0
	for range m.Root.All() {
		if n++; n == manyEntities {
			_, err := m.Attachments()
			return err
		}
	}
	return nil
}

// message converts one message at a depth of embedding.
func (im *importer) message(m *eml.Message, path string, depth int) (*mapi.Message, error) {
	if err := sharedWithoutBound(m); err != nil {
		return nil, err
	}
	im.messages++
	out := mapi.NewMessage()
	root := m.Root
	// A header limit cuts address lists.
	if slices.ContainsFunc(root.Defects(), func(d item.Defect) bool {
		return d.Code == eml.DefectHeaderLimitExceeded || d.Code == eml.DefectHeaderFieldLimitExceeded
	}) {
		im.mime("recipients", path, item.LossDropped, mapi.DefectRecipientsIncomplete, "the header was read short of a limit")
	}
	rootType, rootParams := root.ContentType()
	class := "IPM.Note"
	switch rootType {
	case "multipart/signed":
		class = "IPM.Note.SMIME.MultipartSigned"
	case "application/pkcs7-mime", "application/x-pkcs7-mime":
		class = "IPM.Note.SMIME"
	case "multipart/report":
		switch strings.ToLower(rootParams.Get("report-type")) {
		case "delivery-status":
			class = "REPORT.IPM.Note.NDR"
		case "disposition-notification":
			class = "REPORT.IPM.Note.IPNRN"
		}
	}
	set(&out.Object, mapi.String(mapi.PidTagMessageClass, class))
	im.headers(out, &root.Header, path)

	if rootType == "multipart/signed" {
		return out, im.signed(out, root)
	}

	parts := im.parts(root, path)
	// The handler sees every leaf before it is classified.
	taken := make([]bool, len(parts))
	claimedAttachments := 0
	if h := im.c.partHandler; h != nil {
		for i, p := range parts {
			if p.e.Kind() != eml.KindLeaf {
				continue
			}
			before, err := out.AttachmentTable()
			if err != nil {
				return nil, err
			}
			n := len(before)
			if taken[i], err = h(p.e, out); err != nil {
				return nil, err
			}
			after, err := out.AttachmentTable()
			if err != nil {
				return nil, err
			}
			claimedAttachments += len(after) - n
		}
	}
	text, html, rich := body(parts, "text/plain", taken), body(parts, "text/html", taken), body(parts, "text/rtf", taken)

	var tnefs []tnefPart
	// attachments holds, in part order, what becomes of each other part.
	var attachments []pendingAttachment
	for i, p := range parts {
		if taken[i] || i == text || i == html || i == rich {
			continue
		}
		if !im.c.keepTNEF && p.e.Kind() == eml.KindLeaf {
			t, reason, err := im.tnef(p, &root.Header)
			if err != nil {
				return nil, err
			}
			if t != nil {
				tnefs = append(tnefs, *t)
				attachments = append(attachments, pendingAttachment{tnef: len(tnefs)})
				continue
			}
			if reason != "" {
				im.mime("Content-Type", path, item.LossApproximated, CodeTNEFNotUsed, reason)
				p.kind = "application/octet-stream"
			}
		}
		attachments = append(attachments, pendingAttachment{part: p})
	}

	if text >= 0 {
		s, err := parts[text].e.Text()
		if err != nil {
			return nil, err
		}
		set(&out.Object, mapi.String(mapi.PidTagBody, s))
	}
	if html >= 0 {
		if err := htmlBody(out, parts[html].e); err != nil {
			return nil, err
		}
	}
	if rich >= 0 {
		data, err := readAll(parts[rich].e.Content())
		if err != nil {
			return nil, err
		}
		set(&out.Object, mapi.Binary(mapi.PidTagRtfCompressed, rtf.Compress(data)))
	}
	switch {
	case html >= 0:
		set(&out.Object, mapi.Int32(mapi.PidTagNativeBody, 3))
	case rich >= 0:
		set(&out.Object, mapi.Int32(mapi.PidTagNativeBody, 2))
	case text >= 0:
		set(&out.Object, mapi.Int32(mapi.PidTagNativeBody, 1))
	}

	for _, t := range tnefs {
		if err := im.merge(out, t, path, html >= 0); err != nil {
			return nil, err
		}
	}
	for _, a := range attachments {
		list, err := out.AttachmentTable()
		if err != nil {
			return nil, err
		}
		if len(list)-claimedAttachments >= im.c.limits.MaxAttachments {
			im.mime("Content-Type", path, item.LossDropped, CodeLimitExceeded, "more attachments than the limit allows")
			break
		}
		if a.tnef > 0 {
			if err := im.tnefAttachments(out, tnefs[a.tnef-1], path); err != nil {
				return nil, err
			}
			continue
		}
		if err := im.attachment(out, a.part, path, depth, len(list), a.part.e == root); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type pendingAttachment struct {
	part part
	tnef int // 1-based index of the TNEF stream whose attachments go here
}

func readAll(c item.Content) ([]byte, error) {
	if c == nil {
		return nil, nil
	}
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// contentAway reports a part whose content Apple Mail keeps in a separate
// file, leaving the part empty with the length, as in a partly downloaded
// message.
func contentAway(e *eml.Entity) bool {
	if _, away := e.Header.Lookup("X-Apple-Content-Length"); !away || e.Kind() != eml.KindLeaf {
		return false
	}
	size, err := e.Body().Size()
	return err == nil && size == 0
}

// htmlBody stores an HTML part in its own charset when Windows has a code page
// for it, and as UTF-8 otherwise.
func htmlBody(out *mapi.Message, e *eml.Entity) error {
	_, params := e.ContentType()
	if enc, ok := charset.Lookup(params.Get("charset")); ok {
		if n := enc.CodePage(); n != 0 && n != 1200 && n != 1201 && n != 12000 && n != 12001 {
			data, err := readAll(e.Content())
			if err != nil {
				return err
			}
			set(&out.Object, mapi.Binary(mapi.PidTagHtml, data), mapi.Int32(mapi.PidTagInternetCodepage, int32(n)))
			return nil
		}
	}
	s, err := e.Text()
	if err != nil {
		return err
	}
	set(&out.Object, mapi.Binary(mapi.PidTagHtml, []byte(s)), mapi.Int32(mapi.PidTagInternetCodepage, 65001))
	return nil
}

// signed attaches the whole multipart/signed entity, with only the header
// fields that describe it (MS-OXOSMIME section 2.1.3.1).
func (im *importer) signed(out *mapi.Message, root *eml.Entity) error {
	var whole bytes.Buffer
	if _, err := root.WriteTo(&whole); err != nil {
		return err
	}
	raw := whole.Bytes()
	var head []byte
	for _, f := range fields(&root.Header) {
		if hasPrefixFold(f.Name(), "Content-") {
			head = append(append(append(append(head, f.Name()...), ':'), f.Raw()...), "\r\n"...)
		}
	}
	_, content, found := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !found {
		_, content, _ = bytes.Cut(raw, []byte("\n\n"))
	}
	data := append(append(head, "\r\n"...), content...)
	out.AddAttachment(mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
		mapi.String(mapi.PidTagAttachMimeTag, "multipart/signed"),
		mapi.String(mapi.PidTagAttachLongFilename, "smime.p7m"),
		mapi.String(mapi.PidTagAttachExtension, ".p7m"),
		mapi.Binary(mapi.PidTagAttachDataBinary, data),
	))
	return nil
}

func fields(h *eml.Header) []eml.Field { return slices.Collect(h.All()) }

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// subjectParts splits a subject into its prefix, such as "RE: ", and the rest:
// one to three characters other than digits, a colon and a space (MS-OXCMSG
// section 2.2.1.9).
func subjectParts(s string) (prefix, rest string) {
	n := 0
	for i, r := range s {
		if r == ':' {
			if n >= 1 && strings.HasPrefix(s[i+1:], " ") {
				return s[:i+2], s[i+2:]
			}
			break
		}
		if n++; n > 3 || unicode.IsDigit(r) || unicode.IsSpace(r) {
			break
		}
	}
	return "", s
}

// mappedOnce are the header fields that have properties of their own, of which
// only the first is used.
var mappedOnce = []string{"Subject", "From", "Sender", "To", "Cc", "Bcc", "Reply-To", "Date", "Message-ID", "In-Reply-To",
	"References", "Importance", "Priority", "X-Priority", "X-MSMail-Priority", "Sensitivity", "Keywords", "Thread-Topic",
	"Thread-Index", "Disposition-Notification-To", "Return-Receipt-To"}

// notGeneric reports whether a field never becomes a named property: it
// describes the MIME structure or the transport, and stays in the transport
// header block.
func notGeneric(name string) bool {
	for _, n := range []string{"MIME-Version", "Received", "Return-Path", "X-MS-TNEF-Correlator", "X-MS-TNEF-Correlation"} {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return hasPrefixFold(name, "Content-") && !strings.EqualFold(name, "Content-Class") && !strings.EqualFold(name, "Content-Language")
}

func exchangeInternal(name string) bool {
	return hasPrefixFold(name, "X-MS-Exchange-Organization-") || hasPrefixFold(name, "X-MS-Exchange-Forest-")
}

// latin1 returns b as text: UTF-8 when it is that, else byte for byte.
func latin1(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func brackets(ids []string) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString("<" + id + ">")
	}
	return b.String()
}

// person sets the properties that name a sender.
type person struct{ name, addressType, email, smtp mapi.ID }

var (
	representingIDs = person{mapi.PidTagSentRepresentingName, mapi.PidTagSentRepresentingAddressType,
		mapi.PidTagSentRepresentingEmailAddress, mapi.PidTagSentRepresentingSmtpAddress}
	senderIDs = person{mapi.PidTagSenderName, mapi.PidTagSenderAddressType,
		mapi.PidTagSenderEmailAddress, mapi.PidTagSenderSmtpAddress}
)

func (p person) set(o *mapi.Object, a item.Address) {
	name := a.Name
	if name == "" {
		name = a.Addr
	}
	set(o, mapi.String(p.name, name), mapi.String(p.addressType, "SMTP"), mapi.String(p.email, a.Addr))
}

func displayName(a item.Address) string {
	if a.Name != "" {
		return a.Name
	}
	return a.Addr
}

func (im *importer) headers(out *mapi.Message, h *eml.Header, path string) {
	o := &out.Object
	first := map[string]eml.Field{}
	var transport []byte
	named := map[string]bool{}
	for _, f := range fields(h) {
		name := f.Name()
		if exchangeInternal(name) {
			continue
		}
		transport = append(append(append(append(transport, name...), ':'), f.Raw()...), "\r\n"...)
		key := strings.ToLower(name)
		once := slices.ContainsFunc(mappedOnce, func(n string) bool { return strings.EqualFold(n, name) })
		if _, ok := first[key]; ok {
			if once || !notGeneric(name) {
				im.mime(name, path, item.LossDropped, CodeRepeatedHeaderNotMapped, "only the first field of the name is mapped")
			}
			continue
		}
		first[key] = f
		if once || notGeneric(name) || name == "" || named[key] {
			continue
		}
		named[key] = true
		// Add, not Set: the name is new, and a header can hold thousands.
		o.Props.Add(mapi.String(mapi.PropertyName{Set: mapi.PSInternetHeaders, Name: name}, f.Text()))
	}
	if len(transport) > 0 {
		set(o, mapi.String(mapi.PidTagTransportMessageHeaders, latin1(transport)))
	}
	field := func(name string) (eml.Field, bool) {
		f, ok := first[strings.ToLower(name)]
		return f, ok
	}
	value := func(name string) string {
		if f, ok := field(name); ok {
			return strings.TrimSpace(f.Text())
		}
		return ""
	}
	mailboxes := func(name string) []item.Address {
		f, ok := field(name)
		if !ok {
			return nil
		}
		var list []item.Address
		for _, a := range f.Addresses() {
			if a.Group {
				im.mime(f.Name(), path, item.LossApproximated, CodeGroupFlattened, "the group is replaced by its members")
				list = append(list, a.Members...)
			} else if a.Addr != "" || a.Name != "" {
				list = append(list, item.Address{Name: a.Name, Addr: a.Addr})
			}
			if len(list) > im.c.limits.MaxRecipients {
				break
			}
		}
		if len(list) > im.c.limits.MaxRecipients {
			im.mime(f.Name(), path, item.LossDropped, CodeLimitExceeded, "more addresses than the limit allows")
			list = list[:im.c.limits.MaxRecipients]
		}
		return list
	}

	if f, ok := field("Subject"); ok {
		s := f.Text()
		prefix, rest := subjectParts(s)
		set(o, mapi.String(mapi.PidTagSubject, s), mapi.String(mapi.PidTagSubjectPrefix, prefix),
			mapi.String(mapi.PidTagNormalizedSubject, rest))
	}

	from, sender := mailboxes("From"), mailboxes("Sender")
	if len(from) > 1 {
		im.mime("From", path, item.LossDropped, CodeExtraAuthorsNotMapped, "an item has one author")
	}
	if len(from) > 0 {
		representingIDs.set(o, from[0])
		if len(sender) == 0 {
			sender = from[:1]
		}
	}
	if len(sender) > 0 {
		senderIDs.set(o, sender[0])
	}

	row := 0
	for _, list := range []struct {
		field   string
		kind    mapi.RecipientType
		display mapi.ID
	}{{"To", mapi.RecipientTo, mapi.PidTagDisplayTo}, {"Cc", mapi.RecipientCc, mapi.PidTagDisplayCc}, {"Bcc", mapi.RecipientBcc, mapi.PidTagDisplayBcc}} {
		var names []string
		for _, a := range mailboxes(list.field) {
			if row >= im.c.limits.MaxRecipients {
				im.mime(list.field, path, item.LossDropped, CodeLimitExceeded, "more recipients than the limit allows")
				break
			}
			names = append(names, displayName(a))
			out.AddRecipient(mapi.NewRecipient(
				mapi.Int32(mapi.PidTagRowid, int32(row)),
				mapi.Int32(mapi.PidTagObjectType, 6),
				mapi.Int32(mapi.PidTagRecipientType, int32(list.kind)),
				mapi.String(mapi.PidTagDisplayName, displayName(a)),
				mapi.String(mapi.PidTagAddressType, "SMTP"),
				mapi.String(mapi.PidTagEmailAddress, a.Addr),
				mapi.String(mapi.PidTagSmtpAddress, a.Addr),
			))
			row++
		}
		setText(o, list.display, strings.Join(names, "; "))
	}

	if replies := mailboxes("Reply-To"); len(replies) > 0 {
		list := []byte{}
		var names []string
		size := 0
		for _, a := range replies {
			e := mapi.OneOff{Name: displayName(a), AddressType: "SMTP", Address: a.Addr}.EntryID()
			list = le32(list, len(e))
			list = append(list, e...)
			list = append(list, make([]byte, -len(e)&3)...)
			size += 4 + (len(e)+3)&^3
			names = append(names, displayName(a))
		}
		set(o, mapi.Binary(mapi.PidTagReplyRecipientEntries, append(le32(le32(nil, len(replies)), size), list...)),
			mapi.String(mapi.PidTagReplyRecipientNames, strings.Join(names, ";")))
	}

	if f, ok := field("Date"); ok {
		if d, ok := f.Date(); ok && !d.Time.IsZero() {
			set(o, mapi.Time(mapi.PidTagClientSubmitTime, d.Time.UTC()))
			if _, offset := d.Time.Zone(); d.ZoneKnown && offset != 0 {
				im.mime("Date", path, item.LossApproximated, CodeDateZoneNotStored, "times are stored in UTC")
			}
		}
	}
	// The first Received field is the last hop (RFC 5321 section 4.4).
	if f, ok := field("Received"); ok {
		raw := f.Raw()
		if i := bytes.LastIndexByte(raw, ';'); i >= 0 {
			if d, _ := eml.ParseDate(raw[i+1:]); !d.Time.IsZero() {
				set(o, mapi.Time(mapi.PidTagMessageDeliveryTime, d.Time.UTC()))
			}
		}
	}

	ids := func(name string) []string {
		if f, ok := field(name); ok {
			return f.IDs()
		}
		return nil
	}
	if list := ids("Message-ID"); len(list) > 0 {
		set(o, mapi.String(mapi.PidTagInternetMessageId, brackets(list[:1])))
	}
	if list := ids("In-Reply-To"); len(list) > 0 {
		if len(list) > 1 {
			im.mime("In-Reply-To", path, item.LossDropped, CodeInReplyToFirstOnly, "one identifier is kept")
		}
		set(o, mapi.String(mapi.PidTagInReplyToId, brackets(list[:1])))
	}
	setText(o, mapi.PidTagInternetReferences, brackets(ids("References")))

	if importance, ok := importanceOf(value); ok {
		set(o, mapi.Int32(mapi.PidTagImportance, importance))
	}
	for i, name := range sensitivities {
		if name != "" && strings.EqualFold(value("Sensitivity"), name) {
			set(o, mapi.Int32(mapi.PidTagSensitivity, int32(i)))
		}
	}
	if f, ok := field("Keywords"); ok {
		var words []string
		for w := range strings.SplitSeq(f.Text(), ",") {
			if w = strings.TrimSpace(w); w != "" {
				words = append(words, w)
			}
		}
		if len(words) > 0 {
			set(o, mapi.Strings(mapi.PidNameKeywords, words...))
		}
	}
	if f, ok := field("Thread-Topic"); ok {
		set(o, mapi.String(mapi.PidTagConversationTopic, f.Text()))
	}
	if v := value("Thread-Index"); v != "" {
		if index, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), "")); err == nil {
			set(o, mapi.Binary(mapi.PidTagConversationIndex, index))
		} else {
			im.mime("Thread-Index", path, item.LossDropped, CodeThreadIndexNotBase64, "the value is not base64")
		}
	}
	if _, ok := field("Disposition-Notification-To"); ok {
		set(o, mapi.Bool(mapi.PidTagReadReceiptRequested, true))
	}
	if _, ok := field("Return-Receipt-To"); ok {
		set(o, mapi.Bool(mapi.PidTagOriginatorDeliveryReportRequested, true))
	}
}

func le32(b []byte, v int) []byte { return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24)) }

var (
	importances   = [...]string{"Low", "Normal", "High"}
	sensitivities = [...]string{"", "Personal", "Private", "Company-Confidential"}
)

// importanceOf reads Importance, or else what other mailers write instead
// (MS-OXCMAIL section 2.2.3.2.9).
func importanceOf(value func(string) string) (int32, bool) {
	for _, name := range []string{"Importance", "X-MSMail-Priority"} {
		for i, v := range importances {
			if strings.EqualFold(value(name), v) {
				return int32(i), true
			}
		}
		if name == "Importance" {
			switch strings.ToLower(value("Priority")) {
			case "urgent":
				return 2, true
			case "normal":
				return 1, true
			case "non-urgent":
				return 0, true
			}
			if f := strings.Fields(value("X-Priority")); len(f) > 0 {
				if n, err := strconv.Atoi(f[0]); err == nil && n >= 1 && n <= 5 {
					switch {
					case n < 3:
						return 2, true
					case n > 3:
						return 0, true
					}
					return 1, true
				}
			}
		}
	}
	return 0, false
}

// partFields are the header fields of a part that attachment properties hold.
var partFields = []string{"Content-Type", "Content-Transfer-Encoding", "Content-Disposition", "Content-ID",
	"Content-Location", "Content-Description", "Content-Base", "MIME-Version"}

// extension returns the extension of a file name with its dot, or "".
func extension(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 || len(name)-i > 32 || strings.ContainsAny(name[i:], `/\ `) {
		return ""
	}
	return name[i:]
}

func (im *importer) attachment(out *mapi.Message, p part, path string, depth, index int, outermost bool) error {
	e := p.e
	where := at(path, "attachment["+strconv.Itoa(index)+"]")
	if contentAway(e) {
		im.mime("X-Apple-Content-Length", where, item.LossDropped, CodeAttachmentWithoutData, "the content is kept in a separate file")
		return nil
	}
	a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachNumber, int32(index)))
	o := &a.Object

	var inner *mapi.Message
	if child := e.Embedded(); child != nil {
		if depth >= im.c.limits.MaxEmbeddedDepth || im.messages >= im.c.limits.MaxMessages {
			im.mime("Content-Type", where, item.LossDropped, CodeEmbeddedMessageTooDeep, "too many attached messages")
			return nil
		}
		var err error
		if inner, err = im.message(eml.NewMessage(child), at(where, "message"), depth+1); err != nil {
			return err
		}
	}

	name := e.FileName()
	setText(o, mapi.PidTagAttachLongFilename, name)
	setText(o, mapi.PidTagDisplayName, name)
	setText(o, mapi.PidTagAttachExtension, extension(name))
	setText(o, mapi.PidTagAttachContentId, e.ContentID())
	if f, ok := e.Header.Lookup("Content-Location"); ok {
		setText(o, mapi.PidTagAttachContentLocation, f.Text())
	}
	if f, ok := e.Header.Lookup("Content-Description"); ok && name == "" {
		setText(o, mapi.PidTagDisplayName, f.Text())
	}
	if f, ok := e.Header.Lookup("Content-Disposition"); ok {
		setText(o, mapi.PidTagAttachContentDisposition, strings.TrimSpace(f.Text()))
	}
	if p.disposition != "attachment" && e.ContentID() != "" {
		set(o, mapi.Int32(mapi.PidTagAttachFlags, 4)) // ATT_MHTML_REF
	}
	// The header of the outermost entity is the message's, not a part's.
	if !outermost {
		for _, f := range fields(&e.Header) {
			if !slices.ContainsFunc(partFields, func(n string) bool { return strings.EqualFold(n, f.Name()) }) {
				im.mime(f.Name(), where, item.LossDropped, CodePartHeaderNotMapped, "attachments have no such property")
			}
		}
	}

	if inner != nil {
		set(o, mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
		if name == "" {
			if s, ok := inner.Subject(); ok {
				setText(o, mapi.PidTagDisplayName, s)
			}
		}
		a.SetMessage(inner)
	} else {
		_, stated := e.Header.Lookup("Content-Type")
		if stated || p.kind == "application/octet-stream" {
			setText(o, mapi.PidTagAttachMimeTag, p.kind)
		}
		content := e.Content()
		if content == nil {
			content = item.Bytes(nil)
		}
		set(o, mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
			mapi.NewLazyProperty(mapi.PidTagAttachDataBinary, mapi.TypeBinary, content))
	}
	out.AddAttachment(a)
	return nil
}
