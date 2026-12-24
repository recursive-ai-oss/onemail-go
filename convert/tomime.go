package convert

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/mapisize"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/rtf"
	"recursiveai.org/go/onemail/tnef"
)

// ToMIME converts an Outlook message to a mail message by the rules of
// MS-OXCMAIL section 2.1.
//
// The header block is that of PidTagTransportMessageHeaders where the item has
// one, a received field being kept while it agrees with the properties and
// replaced where it does not; else it is built from the properties. The bodies
// and attachments become a new MIME structure, attached messages being
// converted in turn. A Bcc recipient is not written unless [WithBcc] is given.
// A clear-signed or opaque signed item gives back its signed entity.
//
// Multipart boundaries are derived from the content, so that the same item
// gives the same bytes; [WithBoundaries] supplies others. Attachment content is
// read when the message is written, so the item must stay open until then.
//
// The other options are [WithLimits], [WithoutTransportHeaders] and
// [WithTNEFMessage]. An error means that a table or content of the item could
// not be read.
func ToMIME(m *mapi.Message, opts ...Option) (*eml.Message, item.LossReport, error) {
	if err := m.Stale(); err != nil {
		return nil, nil, err
	}
	ex := &exporter{c: newConfig(opts), open: map[*mapi.Message]bool{}, seen: map[*mapi.Message]bool{}}
	ex.repeated = int64(ex.c.limits.MaxRepeatedBytes)
	root, err := ex.message(m, "", 0)
	if err != nil {
		return nil, nil, err
	}
	if err := ex.boundaries(root); err != nil {
		return nil, nil, err
	}
	return eml.NewMessage(root), ex.r.Report(), nil
}

type exporter struct {
	c        *config
	r        reporter
	messages int
	// open holds the messages being converted, each attached to the one
	// before it, so that one attached to itself is met only once.
	open map[*mapi.Message]bool
	// seen holds the attached messages converted so far; repeated is what is
	// left of Limits.MaxRepeatedBytes for writing one of them again.
	seen     map[*mapi.Message]bool
	repeated int64
}

// boundaries replaces the random boundaries of the multiparts that were made
// with ones from the options or from a digest of everything written.
func (ex *exporter) boundaries(root *eml.Entity) error {
	var made []*eml.Entity
	for e := range root.All() {
		if start, _ := e.Range(); e.Kind() == eml.KindMultipart && start < 0 {
			made = append(made, e)
		}
	}
	if len(made) == 0 {
		return nil
	}
	next := ex.c.boundaries
	if next == nil {
		h := sha256.New()
		for e := range root.All() {
			for _, f := range fields(&e.Header) {
				// The boundary itself is in Content-Type and random so far.
				if e.Kind() != eml.KindMultipart || !strings.EqualFold(f.Name(), "Content-Type") {
					h.Write(f.Raw())
				}
			}
			for _, c := range []item.Content{e.Content(), e.Body()} {
				if c == nil {
					continue
				}
				r, err := c.Open()
				if err != nil {
					return err
				}
				n, err := io.Copy(h, r)
				r.Close()
				if err != nil {
					return err
				}
				h.Write(binary.LittleEndian.AppendUint64(nil, uint64(n)))
				break
			}
		}
		digest := h.Sum(nil)
		n := 0
		next = func() string {
			n++
			sum := sha256.Sum256(binary.LittleEndian.AppendUint64(digest[:len(digest):len(digest)], uint64(n)))
			return fmt.Sprintf("=_%x", sum[:16])
		}
	}
	for _, e := range made {
		if err := e.SetBoundary(next()); err != nil {
			return err
		}
	}
	return nil
}

// signedRoot returns the entity a signed item holds (MS-OXOSMIME section 2.1),
// or nil when the item is not one.
func (ex *exporter) signedRoot(m *mapi.Message, class string) (*eml.Entity, error) {
	clearSigned := strings.EqualFold(class, "IPM.Note.SMIME.MultipartSigned")
	if !clearSigned && !strings.EqualFold(class, "IPM.Note.SMIME") {
		return nil, nil
	}
	list, err := m.AttachmentTable()
	if err != nil || len(list) != 1 || list[0].Data() == nil {
		return nil, err
	}
	data, err := readAll(list[0].Data())
	if err != nil {
		return nil, err
	}
	var root *eml.Entity
	if clearSigned {
		// An entity with bare line breaks could not be sent as it is.
		if pairs := bytes.Count(data, []byte("\r\n")); bytes.Count(data, []byte("\n")) != pairs || bytes.Count(data, []byte("\r")) != pairs {
			return nil, nil
		}
		parsed, err := eml.Parse(data)
		if err != nil {
			return nil, err
		}
		root = parsed.Root
		if t, _ := root.ContentType(); t != "multipart/signed" {
			return nil, nil
		}
		for i := root.Header.Len() - 1; i >= 0; i-- {
			switch f := root.Header.At(i); {
			case !hasPrefixFold(f.Name(), "Content-"):
				root.Header.Remove(i)
			case !plain(f) || !fieldName(f.Name()):
				return nil, nil
			}
		}
	} else {
		root, err = eml.NewPart("application/pkcs7-mime; smime-type=signed-data; name=smime.p7m", item.Bytes(data))
		if err != nil {
			return nil, err
		}
		if err := root.Header.Set("Content-Disposition", "attachment; filename=smime.p7m"); err != nil {
			return nil, err
		}
	}
	return root, nil
}

// message builds the entity of one message, header and body.
func (ex *exporter) message(m *mapi.Message, path string, depth int) (*eml.Entity, error) {
	ex.messages++
	ex.open[m] = true
	defer delete(ex.open, m)
	used := keys(mapi.PidTagMessageClass)
	class := text1(m, mapi.PidTagMessageClass)
	root, err := ex.signedRoot(m, class)
	if err != nil {
		return nil, err
	}
	signed := root != nil
	asTNEF := ex.c.tnefMessage && depth == 0 && !signed
	if !signed && !asTNEF && class != "" && !strings.EqualFold(class, "IPM.Note") {
		ex.r.property(mapi.PidTagMessageClass, path, item.LossDropped, CodeMessageClassNotCarried, "a message has no class")
	}

	header, addresses, err := ex.header(m, path, used)
	if err != nil {
		return nil, err
	}
	switch {
	case signed:
		used.add(mapi.PidTagHasAttachments)
	case asTNEF:
		root, err = ex.tnefBody(m, path, header)
	default:
		root, err = ex.body(m, path, depth, used)
	}
	if err != nil {
		return nil, err
	}

	if err := header.Set("MIME-Version", "1.0"); err != nil {
		return nil, err
	}
	// The message's fields stand before those of the body.
	if err := root.Header.InsertAll(0, fields(header)...); err != nil {
		return nil, err
	}

	// What a recipient row says beyond the address has no header field. In a
	// TNEF stream the outer message has no recipient table (MS-OXTNEF section
	// 2.1.3.5.2.2), so it is lost there too.
	recipients, err := m.RecipientTable()
	if err != nil {
		return nil, err
	}
	ex.r.recipients(m, at(path, "recipient"))
	derived := keys(mapi.PidTagRowid, mapi.PidTagObjectType, mapi.PidTagEntryId, mapi.PidTagSearchKey)
	for i, r := range limited(&ex.r, recipients, ex.c.limits.MaxRecipients, "PidTagRecipientType", at(path, "recipient")) {
		ex.r.sweep(&r.Object, at(path, "recipient"), addresses[i], derived, CodeNoInternetMapping)
	}
	if !asTNEF {
		ex.r.sweep(&m.Object, path, used, exportDerived, CodeNoInternetMapping)
	}
	// A limit left part of the message out when it was read; reading its
	// parts may be what found that.
	if slices.ContainsFunc(m.Defects(), func(d item.Defect) bool { return d.Code == pst.DefectLimitReached }) {
		ex.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "message", Path: path, Kind: item.LossDropped,
			Code: CodeLimitExceeded, Reason: "the message was read short of a limit"})
	}
	return root, nil
}

var exportDerived = keys(mapi.PidTagDisplayTo, mapi.PidTagDisplayCc, mapi.PidTagDisplayBcc, mapi.PidTagNativeBody,
	mapi.PidTagRtfInSync, mapi.PidTagInternetCodepage, mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject,
	mapi.PidTagReplyRecipientNames, mapi.PidTagHasAttachments)

// lineBreaks returns text ready for a text part, reporting line breaks that had
// to be changed.
func (ex *exporter) lineBreaks(s string, k mapi.Key, path string) string {
	out := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
	if out != s {
		ex.r.property(k, path, item.LossApproximated, CodeBodyLineBreaksNormalized, "line breaks are written as CR LF")
	}
	return out
}

// bodies are the bodies of a message as they are written.
type bodies struct {
	text, html, rtf []byte
	htmlCharset     string
}

func (ex *exporter) bodies(m *mapi.Message, path string, used keySet) (bodies, error) {
	var b bodies
	if s, ok := m.String(mapi.PidTagBody); ok {
		used.add(mapi.PidTagBody)
		b.text = []byte(ex.lineBreaks(s, mapi.PidTagBody, path))
	}
	if p, ok := m.Props.Find(mapi.PidTagHtml, mapi.TypeBinary); ok {
		data, err := p.Bytes()
		if err != nil {
			return b, err
		}
		used.add(mapi.PidTagHtml)
		b.html, b.htmlCharset = data, htmlCharset(m, data)
		if b.htmlCharset == "utf-16le" {
			s, _ := m.HTMLBody()
			if s != nil {
				text, err := s.Text()
				if err != nil {
					return b, err
				}
				b.html, b.htmlCharset = []byte(text), "utf-8"
			}
		}
	} else if s, ok := m.String(mapi.PidTagBodyHtml); ok {
		used.add(mapi.PidTagBodyHtml)
		b.html, b.htmlCharset = []byte(s), "utf-8"
	}

	compressed := m.RTFCompressed()
	if compressed == nil {
		return b, nil
	}
	used.add(mapi.PidTagRtfCompressed)
	data, err := readAll(compressed)
	if err != nil {
		return b, err
	}
	report := func(kind item.LossKind, code item.Code, reason string) {
		ex.r.property(mapi.PidTagRtfCompressed, path, kind, code, reason)
	}
	d, err := rtf.Decompress(data)
	if err != nil {
		report(item.LossDropped, CodeRTFUndecodable, "the rich text body does not decompress")
		return b, nil
	}
	kind := rtf.Detect(d.Data)
	switch {
	case kind == rtf.KindHTML && b.html == nil:
		if inner, err := rtf.Deencapsulate(d.Data); err == nil {
			b.html, b.htmlCharset = []byte(inner.Text), "utf-8"
			report(item.LossApproximated, CodeHTMLFromRTF, "the HTML the rich text wraps is written")
			return b, nil
		}
		report(item.LossDropped, CodeRTFUndecodable, "the HTML in the rich text cannot be read")
	case kind == rtf.KindText && b.text == nil:
		if inner, err := rtf.Deencapsulate(d.Data); err == nil {
			b.text = []byte(inner.Text)
			report(item.LossApproximated, CodeTextFromRTF, "the text the rich text wraps is written")
			return b, nil
		}
		report(item.LossDropped, CodeRTFUndecodable, "the text in the rich text cannot be read")
	case kind != rtf.KindHTML && kind != rtf.KindText && b.html == nil:
		b.rtf = d.Data
		report(item.LossApproximated, CodeRTFCarriedAsTextRTF, "written as a text/rtf part")
	default:
		report(item.LossDropped, CodeRTFRedundant, "another body is written")
	}
	return b, nil
}

// htmlCharset names the charset of the bytes of PidTagHtml.
func htmlCharset(m *mapi.Message, data []byte) string {
	if n, ok := m.Int32(mapi.PidTagInternetCodepage); ok {
		if n == 1200 {
			return "utf-16le"
		}
		if e, ok := charset.CodePage(int(n)); ok {
			return e.Name()
		}
	}
	if utf8.Valid(data) {
		return "utf-8"
	}
	return m.Encoding().Name()
}

// exported is one attachment as it is written.
type exported struct {
	e      *eml.Entity
	inline bool
}

func (ex *exporter) body(m *mapi.Message, path string, depth int, used keySet) (*eml.Entity, error) {
	b, err := ex.bodies(m, path, used)
	if err != nil {
		return nil, err
	}
	list, err := m.AttachmentTable()
	if err != nil {
		return nil, err
	}
	list = limited(&ex.r, list, ex.c.limits.MaxAttachments, "PidTagAttachDataBinary", path)
	var related, mixed []*eml.Entity
	for i, a := range list {
		x, err := ex.attachment(a, at(path, "attachment["+strconv.Itoa(i)+"]"), depth)
		if err != nil {
			return nil, err
		}
		switch {
		case x == nil:
		case x.inline && b.html != nil:
			related = append(related, x.e)
		default:
			mixed = append(mixed, x.e)
		}
	}

	var alternatives []*eml.Entity
	add := func(contentType string, data []byte) (*eml.Entity, error) {
		e, err := eml.NewPart(contentType, item.Bytes(data))
		if err == nil {
			alternatives = append(alternatives, e)
		}
		return e, err
	}
	if b.text != nil || b.html == nil && b.rtf == nil {
		if _, err := add("text/plain; charset=utf-8", b.text); err != nil {
			return nil, err
		}
	}
	if b.rtf != nil {
		if _, err := add("text/rtf", b.rtf); err != nil {
			return nil, err
		}
	}
	if b.html != nil {
		html, err := add("text/html; charset="+b.htmlCharset, b.html)
		if err != nil {
			return nil, err
		}
		if len(related) > 0 {
			whole, err := eml.NewMultipart("related", append([]*eml.Entity{html}, related...)...)
			if err != nil {
				return nil, err
			}
			alternatives[len(alternatives)-1] = whole
		}
	}
	root := alternatives[0]
	if len(alternatives) > 1 {
		if root, err = eml.NewMultipart("alternative", alternatives...); err != nil {
			return nil, err
		}
	}
	if len(mixed) > 0 {
		return eml.NewMultipart("mixed", append([]*eml.Entity{root}, mixed...)...)
	}
	return root, nil
}

// mediaType returns a usable media type, or false.
func mediaType(s string) (string, bool) {
	value, _, _ := eml.ParseParameters([]byte(s))
	value = strings.ToLower(strings.TrimSpace(value))
	major, minor, ok := strings.Cut(value, "/")
	token := func(s string) bool {
		return s != "" && len(s) <= 127 && strings.IndexFunc(s, func(r rune) bool {
			return r <= ' ' || r >= 0x7F || strings.ContainsRune(`()<>@,;:\"/[]?=`, r)
		}) < 0
	}
	return value, ok && token(major) && token(minor)
}

var attachmentDerived = keys(mapi.PidTagAttachNumber, mapi.PidTagAttachSize, mapi.PidTagAttachExtension,
	mapi.PidTagAttachFilename, mapi.PidTagDisplayName, mapi.PidTagRenderingPosition, mapi.PidTagRowid, mapi.PidTagObjectType)

func (ex *exporter) attachment(a *mapi.Attachment, path string, depth int) (*exported, error) {
	used := keys(mapi.PidTagAttachMethod)
	drop := func(code item.Code, reason string) {
		ex.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagAttachDataBinary", Path: path, Kind: item.LossDropped, Code: code, Reason: reason})
	}
	method := a.Method()
	if method >= 2 && method <= 4 || method == 7 {
		drop(CodeAttachmentByReference, "the content is elsewhere")
		return nil, nil
	}

	var e *eml.Entity
	var err error
	// name is the file name written; the properties it comes from are used.
	name := ""
	for _, id := range []mapi.ID{mapi.PidTagAttachLongFilename, mapi.PidTagAttachFilename, mapi.PidTagDisplayName} {
		if a.HasMessage() && id == mapi.PidTagDisplayName {
			break
		}
		if s, ok := a.String(id); ok && s != "" {
			name = cleanLine(s)
			used.add(id)
			break
		}
	}
	disposition := "attachment"
	stated, _ := a.String(mapi.PidTagAttachContentDisposition)
	if a.ContentID() != "" {
		disposition = "inline"
	}
	if flags, _ := a.Int32(mapi.PidTagAttachFlags); flags&4 != 0 {
		disposition = "inline"
		used.add(mapi.PidTagAttachFlags)
	}
	if v, _, _ := eml.ParseParameters([]byte(stated)); strings.EqualFold(v, "inline") || strings.EqualFold(v, "attachment") {
		disposition = strings.ToLower(v)
		used.add(mapi.PidTagAttachContentDisposition)
	}

	if a.HasMessage() {
		inner, err := a.Message()
		if err != nil {
			return nil, err
		}
		if inner == nil {
			drop(CodeAttachmentWithoutData, "the attached message cannot be read")
			return nil, nil
		}
		if ex.open[inner] {
			drop(CodeEmbeddedMessageTooDeep, "the message is attached to itself")
			return nil, nil
		}
		if depth >= ex.c.limits.MaxEmbeddedDepth || ex.messages >= ex.c.limits.MaxMessages {
			drop(CodeEmbeddedMessageTooDeep, "too many attached messages")
			return nil, nil
		}
		if ex.seen[inner] {
			// One message object attached many times is written each time.
			if size := mapisize.Of(inner); size <= ex.repeated {
				ex.repeated -= size
			} else {
				drop(CodeLimitExceeded, "the same message is attached too many times")
				return nil, nil
			}
		}
		ex.seen[inner] = true
		root, err := ex.message(inner, at(path, "message"), depth+1)
		if err != nil {
			return nil, err
		}
		if e, err = eml.NewMessagePart(eml.NewMessage(root)); err != nil {
			return nil, err
		}
	} else {
		data := a.Data()
		if data == nil {
			drop(CodeAttachmentWithoutData, "the attachment has no data")
			return nil, nil
		}
		if item.Incomplete(data) {
			if ex.c.wholeAttachments {
				drop(CodeAttachmentIncomplete, "part of the data is not there")
				return nil, nil
			}
			ex.r.property(mapi.PidTagAttachDataBinary, path, item.LossApproximated, CodeAttachmentIncomplete, "part of the data is not there")
		}
		if ex.c.wholeAttachments {
			ok, err := whole(data)
			if err != nil {
				return nil, err
			}
			if !ok {
				drop(CodeAttachmentWithoutData, "the attachment's data cannot be read whole")
				return nil, nil
			}
		}
		used.add(mapi.PidTagAttachDataBinary)
		kind := "application/octet-stream"
		if tag := a.MIMEType(); tag != "" {
			used.add(mapi.PidTagAttachMimeTag)
			switch t, ok := mediaType(tag); {
			case !ok:
				ex.r.property(mapi.PidTagAttachMimeTag, path, item.LossApproximated, CodeInvalidMediaType, "not a media type")
			case strings.HasPrefix(t, "multipart/") || strings.HasPrefix(t, "message/"):
				ex.r.property(mapi.PidTagAttachMimeTag, path, item.LossApproximated, CodeCompositeTypeOnFlatData, "the data is not such a structure")
			default:
				kind = t
			}
		}
		if name != "" {
			if v, err := eml.FormatParameters(kind, eml.Params{{Name: "name", Value: name}}); err == nil {
				kind = v
			}
		}
		if e, err = eml.NewPart(kind, data); err != nil {
			return nil, err
		}
		if err := e.SetContent(data, eml.EncodingBase64); err != nil {
			return nil, err
		}
	}

	var params eml.Params
	if name != "" {
		params = eml.Params{{Name: "filename", Value: name}}
	}
	value, err := eml.FormatParameters(disposition, params)
	if err != nil {
		return nil, err
	}
	if err := e.Header.Set("Content-Disposition", value); err != nil {
		return nil, err
	}
	if id := headerToken(a.ContentID()); id != "" {
		used.add(mapi.PidTagAttachContentId)
		if err := e.Header.Set("Content-ID", "<"+id+">"); err != nil {
			return nil, err
		}
	}
	if location, ok := a.String(mapi.PidTagAttachContentLocation); ok {
		if v := headerToken(location); v != "" {
			used.add(mapi.PidTagAttachContentLocation)
			if err := e.Header.Set("Content-Location", v); err != nil {
				return nil, err
			}
		}
	}
	ex.r.sweep(&a.Object, path, used, attachmentDerived, CodeNoInternetMapping)
	return &exported{e: e, inline: disposition == "inline" && a.ContentID() != ""}, nil
}

// headerToken returns s when it can stand in a header field as it is, and ""
// otherwise: printable ASCII without spaces or angle brackets, of a length that
// fits a line.
func headerToken(s string) string {
	if len(s) > 900 || strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r >= 0x7F || r == '<' || r == '>' }) >= 0 {
		return ""
	}
	return s
}

// tnefBody builds the TNEF form of a message (MS-OXCMAIL section 2.1.3.7): the
// plain text for readers without TNEF, and the whole item in winmail.dat.
func (ex *exporter) tnefBody(m *mapi.Message, path string, header *eml.Header) (*eml.Entity, error) {
	// The stream holds the bodies themselves, so nothing said about writing
	// them as MIME applies.
	reported := ex.r
	b, err := ex.bodies(m, path, keys())
	ex.r = reported
	if err != nil {
		return nil, err
	}
	if b.text == nil && (b.html != nil || b.rtf != nil) {
		ex.r.property(mapi.PidTagBody, path, item.LossApproximated, CodeTNEFPlainTextNotRendered, "the plain text part is empty")
	}
	text, err := eml.NewPart("text/plain; charset=utf-8", item.Bytes(b.text))
	if err != nil {
		return nil, err
	}

	// The stream carries the correlation key of the header field (MS-OXCMAIL
	// section 2.1.3.1), made from the item when it has none.
	key, ok := m.Binary(mapi.PidTagTnefCorrelationKey)
	written := headerToken(string(bytes.TrimRight(key, "\x00")))
	source := m
	if !ok {
		subject, _ := m.Subject()
		sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %d", subject, m.MessageID(), b.text, time1(m, mapi.PidTagClientSubmitTime).Unix()))
		written = fmt.Sprintf("%x", sum[:16])
		if source, err = withProperty(m, mapi.Binary(mapi.PidTagTnefCorrelationKey, []byte(written+"\x00"))); err != nil {
			return nil, err
		}
	}
	if written != "" {
		if err := header.Set("X-MS-TNEF-Correlator", written); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	losses, err := tnef.Write(&out, source, append([]tnef.Option{tnef.WithoutRecipients()}, ex.c.tnefOptions...)...)
	if err != nil {
		return nil, err
	}
	for _, l := range losses {
		l.Path = at(path, l.Path)
		ex.r.Add(l)
	}
	data, err := eml.NewPart(`application/ms-tnef; name="winmail.dat"`, item.Bytes(out.Bytes()))
	if err != nil {
		return nil, err
	}
	if err := data.Header.Set("Content-Disposition", "attachment; filename=winmail.dat"); err != nil {
		return nil, err
	}
	return eml.NewMultipart("mixed", text, data)
}

// withProperty returns a copy of a message with one more property, leaving the
// original as it is.
func withProperty(m *mapi.Message, p mapi.Property) (*mapi.Message, error) {
	recipients, err := m.RecipientTable()
	if err != nil {
		return nil, err
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		return nil, err
	}
	out := mapi.NewMessage()
	if n, source := m.CodePage(); source != mapi.CodePageDefault {
		out.SetCodePage(n)
	}
	for q := range m.Props.All() {
		out.Props.Add(q)
	}
	out.Props.Set(p)
	for _, r := range recipients {
		c := mapi.NewRecipient()
		for q := range r.Props.All() {
			c.Props.Add(q)
		}
		out.AddRecipient(c)
	}
	for _, a := range attachments {
		c := mapi.NewAttachment()
		for q := range a.Props.All() {
			c.Props.Add(q)
		}
		c.Storage, c.Missing = a.Storage, a.Missing
		if a.HasMessage() {
			inner, err := a.Message()
			if err != nil {
				return nil, err
			}
			c.SetMessage(inner)
		}
		out.AddAttachment(c)
	}
	return out, nil
}

// whole reports whether all of c can be read. The error is for a file that was
// closed, which says nothing about the content.
func whole(c item.Content) (bool, error) {
	size, err := c.Size()
	var n int64
	if err == nil {
		var r io.ReadCloser
		if r, err = c.Open(); err == nil {
			defer r.Close()
			n, err = io.Copy(io.Discard, r)
		}
	}
	if errors.Is(err, fs.ErrClosed) {
		return false, err
	}
	return err == nil && n >= size && !item.Incomplete(c), nil
}
