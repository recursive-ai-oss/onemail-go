package convert

import (
	"bytes"
	"encoding/hex"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/tnef"
)

// tnefPart is a TNEF stream of a message.
type tnefPart struct {
	file         *tnef.File
	trailingCRLF bool
}

var tnefSignature = []byte{0x78, 0x9F, 0x3E, 0x22}

// isTNEF reports whether a part is to be read as TNEF: by its type, its name
// or, for any application type, its first bytes.
func isTNEF(p part) (bool, error) {
	if p.kind == "application/ms-tnef" || p.kind == "application/vnd.ms-tnef" || strings.EqualFold(p.e.FileName(), "winmail.dat") {
		return true, nil
	}
	if !strings.HasPrefix(p.kind, "application/") || p.e.Content() == nil {
		return false, nil
	}
	content := p.e.Content()
	// An encoded body need not be decoded whole to see how it starts.
	if start, ok := content.(interface{ Prefix([]byte) (int, bool) }); ok {
		var head [4]byte
		if n, ok := start.Prefix(head[:]); ok {
			return n == len(head) && bytes.Equal(head[:], tnefSignature), nil
		}
	}
	r, err := content.Open()
	if err != nil {
		return false, err
	}
	defer r.Close()
	head := make([]byte, len(tnefSignature))
	_, err = io.ReadFull(r, head)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return false, nil
	}
	return bytes.Equal(head, tnefSignature), err
}

// DefectTNEFTrailingCRLF, of the TNEF family, reports a stream followed by a
// line break, which was passed over.
const DefectTNEFTrailingCRLF item.Code = "ambiguous-tnef-trailing-cr-lf"

// UnpackTNEF, given to [eml.WithUnpacker], shows a message's TNEF part as
// Outlook does: what the stream holds takes the part's place. A part that
// [FromMIME] would not unpack, because it is damaged or belongs to another
// message (MS-OXCMAIL section 2.2.3.8), stays an attachment.
func UnpackTNEF(header *eml.Header, e *eml.Entity) *eml.Unpacked {
	kind, _ := e.ContentType()
	im := &importer{c: newConfig(nil)}
	// A part that cannot be read is left as it is, for whoever reads it to see
	// the error.
	t, _, err := im.tnef(part{e: e, kind: kind}, header)
	if err != nil || t == nil {
		return nil
	}
	m := t.file.Message()
	u := &eml.Unpacked{}
	if u.Attachments, err = m.Attachments(); err != nil {
		return nil
	}
	if u.Text, err = m.TextBody(); err != nil {
		return nil
	}
	if u.HTML, err = m.HTMLBody(); err != nil {
		return nil
	}
	if u.RTF, err = m.RTFBody(); err != nil {
		return nil
	}
	if t.trailingCRLF {
		u.Defects = []item.Defect{{Family: tnef.Family, Code: DefectTNEFTrailingCRLF, Offset: -1}}
	}
	return u
}

// tnef reads a part as TNEF. It returns nil for a part that is not TNEF, and
// nil with a reason for one that is but must not be unpacked (MS-OXCMAIL
// section 2.2.3.8).
func (im *importer) tnef(p part, h *eml.Header) (*tnefPart, string, error) {
	if ok, err := isTNEF(p); !ok || err != nil {
		return nil, "", err
	}
	data, err := readAll(p.e.Content())
	if err != nil {
		return nil, "", err
	}
	parse := func(data []byte) *tnef.File {
		f, err := tnef.Parse(data, im.c.tnefOptions...)
		if err != nil {
			return nil
		}
		return f
	}
	f := parse(data)
	if f == nil {
		return nil, "not a TNEF stream", nil
	}
	has := func(f *tnef.File, code item.Code) bool {
		return slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == code })
	}
	t := &tnefPart{file: f}
	// Some mailers end the stream with a line break, which is no reason to
	// lose what it holds.
	if has(f, tnef.DefectTrailingBytes) && bytes.HasSuffix(data, []byte("\r\n")) {
		if shorter := parse(data[:len(data)-2]); shorter != nil && !has(shorter, tnef.DefectTrailingBytes) {
			t.file, t.trailingCRLF, f = shorter, true, shorter
		}
	}
	for _, code := range []item.Code{tnef.DefectTruncatedAttribute, tnef.DefectTrailingBytes, tnef.DefectChecksumMismatch,
		tnef.DefectLimitReached, tnef.DefectUnexpectedVersion, tnef.DefectTruncatedProperties} {
		if has(f, code) {
			return nil, "the stream is damaged: " + string(code), nil
		}
	}
	if !correlates(h, f.Message()) {
		return nil, "the correlation key is not the message's", nil
	}
	return t, "", nil
}

// correlates reports whether the X-MS-TNEF-Correlator field matches the key of
// a stream. Where either has none there is nothing to compare.
func correlates(h *eml.Header, m *mapi.Message) bool {
	var want string
	for _, name := range []string{"X-MS-TNEF-Correlator", "X-MS-TNEF-Correlation"} {
		if f, ok := h.Lookup(name); ok {
			want = strings.TrimSpace(f.Text())
			break
		}
	}
	key, ok := m.Binary(mapi.PidTagTnefCorrelationKey)
	if !ok {
		key = []byte(text1(m, mapi.PidTagTnefCorrelationKey))
	}
	got := string(bytes.TrimRight(key, "\x00"))
	if want == "" || got == "" {
		return true
	}
	if strings.TrimRight(want, "\x00") == got {
		return true
	}
	decoded, err := hex.DecodeString(want)
	return err == nil && string(bytes.TrimRight(decoded, "\x00")) == got
}

// propertyGroups are properties that come from one header field: when the
// header set any of a group, the stream's others are not used either.
var propertyGroups = [][]mapi.ID{
	{mapi.PidTagSubject, mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject},
	{mapi.PidTagSenderEntryId, mapi.PidTagSenderName, mapi.PidTagSenderSearchKey, mapi.PidTagSenderAddressType,
		mapi.PidTagSenderEmailAddress, mapi.PidTagSenderSmtpAddress},
	{mapi.PidTagSentRepresentingEntryId, mapi.PidTagSentRepresentingName, mapi.PidTagSentRepresentingSearchKey,
		mapi.PidTagSentRepresentingAddressType, mapi.PidTagSentRepresentingEmailAddress, mapi.PidTagSentRepresentingSmtpAddress},
	{mapi.PidTagReplyRecipientEntries, mapi.PidTagReplyRecipientNames},
}

// sameValue reports whether two properties say the same, strings being
// compared as text.
func sameValue(a *mapi.Object, p mapi.Property, b *mapi.Object, q mapi.Property) bool {
	if s, ok := a.Text(p, 0); ok && p.Count() == 1 {
		t, ok := b.Text(q, 0)
		return ok && s == t && q.Count() == 1
	}
	return p.Equal(q)
}

// merge adds what a TNEF stream says to the message built from the header.
func (im *importer) merge(out *mapi.Message, t tnefPart, path string, mimeHTML bool) error {
	m := t.file.Message()
	im.mime("Content-Type", path, item.LossInternal, CodeTNEFPartUnpacked, "the content is in the item")
	if t.trailingCRLF {
		im.mime("Content-Type", path, item.LossInternal, CodeTNEFTrailingCRLFIgnored, "a line break follows the stream")
	}

	// The stream's 8-bit strings keep its code page. A second stream with
	// another one has its strings stored as Unicode.
	page, _ := m.CodePage()
	own, source := out.CodePage()
	if source == mapi.CodePageDefault {
		out.SetCodePage(page)
		own = page
	}

	// A stream may hold very many properties, so what the header set is
	// looked up in a table and new properties are appended.
	existing := map[mapi.Key]mapi.Property{}
	set := map[mapi.Key]bool{}
	for p := range out.Props.All() {
		existing[p.Key()], set[p.Key()] = p, true
	}
	// replace holds the stream's values for properties the header set too.
	replace := map[mapi.Key]mapi.Property{}
	for _, group := range propertyGroups {
		if slices.ContainsFunc(group, func(id mapi.ID) bool { return set[id] }) {
			for _, id := range group {
				set[id] = true
			}
		}
	}
	var add []mapi.Property
	for p := range m.Props.All() {
		k := p.Key()
		before, have := existing[k]
		switch {
		case k == mapi.Key(mapi.PidTagMessageClass):
			class, _ := m.Text(p, 0)
			ours := text1(out, mapi.PidTagMessageClass)
			if class != "" && ours == "IPM.Note" && !strings.EqualFold(class, ours) {
				replace[k] = p
				im.mime("Content-Type", path, item.LossInternal, CodeTNEFMessageClassUsed, "the stream says what the item is")
			}
			continue
		case k == mapi.Key(mapi.PidTagNativeBody) || k == mapi.Key(mapi.PidTagInternetCodepage):
			if !mimeHTML {
				replace[k] = p
				continue
			}
		}
		if !set[k] {
			add = append(add, p)
		} else if !have || !sameValue(&m.Object, p, &out.Object, before) {
			im.r.Add(item.Loss{Family: item.FamilyMAPI, Name: lossName(k, &p), Path: path, Kind: item.LossOverridden,
				Code: CodeTNEFPropertyIgnored, Reason: "the header fields take precedence"})
		}
	}
	unicode := func(p mapi.Property) mapi.Property {
		if p.Type() == mapi.TypeString8 && page != own {
			if s, ok := m.Text(p, 0); ok {
				return mapi.String(p.Key(), s)
			}
		}
		return p
	}
	for _, k := range []mapi.Key{mapi.PidTagMessageClass, mapi.PidTagNativeBody, mapi.PidTagInternetCodepage} {
		if p, ok := replace[k]; ok {
			out.Props.Set(unicode(p))
		}
	}
	for _, p := range add {
		out.Props.Add(unicode(p))
	}
	if text1(out, mapi.PidTagMessageClass) == "" {
		out.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	}
	if mimeHTML {
		out.Props.Set(mapi.Int32(mapi.PidTagNativeBody, 3))
	}

	mine, err := out.RecipientTable()
	if err != nil {
		return err
	}
	theirs, err := m.RecipientTable()
	if err != nil {
		return err
	}
	theirs = limited(&im.r, theirs, im.c.limits.MaxRecipients, "PidTagRecipientType", "recipient")
	address := func(r *mapi.Recipient) string {
		if a := r.SMTPAddress(); a != "" {
			return strings.ToLower(a)
		}
		return strings.ToLower(r.EmailAddress())
	}
	if len(mine) == 0 {
		// The stream's rows are all there is to go by.
		im.r.recipients(m, at(path, "recipient"))
		for _, r := range theirs {
			n, _ := r.CodePage()
			r.SetCodePage(n)
			out.AddRecipient(r)
		}
		return nil
	}
	known := map[string]bool{}
	for _, r := range mine {
		known[address(r)] = true
	}
	for _, r := range theirs {
		if !known[address(r)] {
			im.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagEmailAddress", Path: at(path, "recipient"), Kind: item.LossDropped,
				Code: CodeTNEFRecipientIgnored, Reason: "the header names the recipients"})
		}
	}
	return nil
}

// tnefAttachments adds the attachments of a stream.
func (im *importer) tnefAttachments(out *mapi.Message, t tnefPart, path string) error {
	theirs, err := t.file.Message().AttachmentTable()
	if err != nil {
		return err
	}
	for _, a := range theirs {
		mine, err := out.AttachmentTable()
		if err != nil {
			return err
		}
		if len(mine) >= im.c.limits.MaxAttachments {
			im.mime("Content-Type", path, item.LossDropped, CodeLimitExceeded, "more attachments than the limit allows")
			return nil
		}
		n, _ := a.CodePage()
		a.SetCodePage(n)
		out.AddAttachment(a)
	}
	return nil
}
