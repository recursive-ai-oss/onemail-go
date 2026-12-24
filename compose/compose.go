package compose

import (
	"bytes"
	cryptorand "crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"
	"unicode"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/losslog"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// Result is a composed message and what was noted while composing it.
type Result struct {
	// Message is the new message. Recipients, further fields and parts can be
	// added before it is written.
	Message *eml.Message
	// Subject, To and Cc are what was written.
	Subject string
	To, Cc  []item.Address
	// Unaddressable holds recipients with an Exchange address only, which
	// are not written.
	Unaddressable []item.Address
	// Defects lists what was left out or repaired, each code once.
	Defects []item.Defect
	// Report is what the [Exporter] said it did not carry; nil without one.
	Report item.LossReport
}

var errNilOriginal = errors.New("compose: no original")

// Reply makes a reply to the sender of original. Errors are failures to read
// the original or the random source, and option values that cannot be written
// (matching [eml.ErrInvalidHeader]); damage in the original is reported in
// [Result.Defects].
func Reply(original item.Item, opts ...Option) (*Result, error) {
	return compose(original, reply, opts)
}

// ReplyAll makes a reply to the sender and all recipients of original. It
// fails as [Reply] does.
func ReplyAll(original item.Item, opts ...Option) (*Result, error) {
	return compose(original, replyAll, opts)
}

// Forward makes a forward of original, inline or with [AsAttachment]. It has no
// recipients. It fails as [Reply] does.
func Forward(original item.Item, opts ...Option) (*Result, error) {
	return compose(original, forward, opts)
}

type verb uint8

const (
	reply verb = iota
	replyAll
	forward
)

type composer struct {
	config
	res     Result
	seeded  bool // the caller gave the random source
	now     time.Time
	carried int64 // of Limits.MaxCarriedBytes
	rebuilt int   // messages rebuilt from the shared view
	// tooBig holds the attached Outlook messages that did not fit in what was
	// left to carry: one attached many times is converted once.
	tooBig map[*mapi.Message]bool
	losses losslog.Log
}

func (c *composer) defect(code item.Code) {
	if !slices.ContainsFunc(c.res.Defects, func(d item.Defect) bool { return d.Code == code }) {
		c.res.Defects = append(c.res.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
	}
}

func (c *composer) randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(c.random, b)
	return b, err
}

func newComposer(opts []Option) *composer {
	c := &composer{config: config{replyPrefix: "Re: ", forwardPrefix: "Fwd: "}}
	for _, o := range opts {
		o(&c.config)
	}
	c.limits = c.limits.resolved()
	if c.seeded = c.random != nil; !c.seeded {
		c.random = cryptorand.Reader
	}
	if c.now = c.date; c.now.IsZero() {
		c.now = time.Now()
	}
	return c
}

// limitReached is the code of a defect by which a reader of any format says a
// limit left part of an item out.
const limitReached item.Code = "limit-reached"

func compose(orig item.Item, v verb, opts []Option) (*Result, error) {
	if orig == nil {
		return nil, errNilOriginal
	}
	if m, ok := mapi.Of(orig); ok {
		if err := m.Stale(); err != nil {
			return nil, err
		}
	}
	c := newComposer(opts)

	original, _ := orig.Subject()
	stripped := StripPrefixes(original)
	prefix := c.replyPrefix
	if v == forward {
		prefix = c.forwardPrefix
	}
	c.res.Subject = strings.TrimRightFunc(oneLine(prefix)+stripped, unicode.IsSpace)

	r := c.newRecipients()
	if v != forward {
		r.reply(orig, v == replyAll)
	}
	c.res.To, c.res.Cc, c.res.Unaddressable = r.to, r.cc, r.unaddressable

	h := headers{subject: c.res.Subject, date: c.now, to: written(r.to), cc: written(r.cc), id: c.messageID}
	if c.from != nil {
		h.from = []eml.Address{{Name: c.from.Name, Addr: c.from.Addr}}
	}
	if err := c.thread(orig, v, stripped, &h); err != nil {
		return nil, err
	}
	if h.id == "" && c.messageIDDomain != "" {
		b, err := c.randomBytes(16)
		if err != nil {
			return nil, err
		}
		h.id = hex.EncodeToString(b) + "@" + c.messageIDDomain
	}

	root, err := c.content(orig, v)
	if err != nil {
		return nil, err
	}
	if c.res.Message, err = c.message(h, root); err != nil {
		return nil, err
	}
	// Looked at last: reading the original's parts may be what finds that a
	// limit left something of it out.
	if slices.ContainsFunc(orig.Defects(), func(d item.Defect) bool { return d.Code == limitReached }) {
		c.defect(DefectOriginalIncomplete)
	}
	if recipientsLost(orig, r.consulted, v == forward, c.asAttached) {
		c.defect(DefectOriginalIncomplete)
	}
	c.res.Report = c.losses.Report()
	return &c.res, nil
}

// recipientsLost reports that recipients the new message depends on did not
// all read: those a reply goes to, or those a forward lists or carries.
func recipientsLost(orig item.Item, consulted, forwarded, attached bool) bool {
	if m, ok := mapi.Of(orig); ok {
		return (consulted || forwarded) && m.RecipientsIncomplete()
	}
	// A header limit of a MIME message cuts address lists. Attached, the
	// message keeps its bytes.
	if m, ok := orig.(*eml.Message); ok && m.Root != nil && (consulted || forwarded && !attached) {
		return slices.ContainsFunc(m.Root.Defects(), func(d item.Defect) bool {
			return d.Code == eml.DefectHeaderLimitExceeded || d.Code == eml.DefectHeaderFieldLimitExceeded
		})
	}
	return false
}

// thread fills the fields that place the new message in the original's
// conversation.
func (c *composer) thread(orig item.Item, v verb, stripped string, h *headers) error {
	// Outlook gives a forward of its own items the threading of a reply.
	// Whatever holds an Outlook item, it has a recipient table.
	_, outlook := orig.(interface {
		RecipientTable() ([]*mapi.Recipient, error)
	})
	index := orig.ConversationIndex()
	threads := outlook || len(index) > 0

	if v != forward || threads {
		refs := orig.References()
		if len(refs) == 0 {
			// RFC 5322 section 3.6.4: In-Reply-To stands in when it holds one.
			if irt := orig.InReplyTo(); len(irt) == 1 {
				refs = irt
			}
		}
		refs = slices.DeleteFunc(slices.Clone(refs), func(id string) bool { return !c.writableID(id) })
		if parent := orig.MessageID(); parent == "" {
			c.defect(DefectParentHasNoMessageID)
		} else if c.writableID(parent) {
			h.inReplyTo = []string{parent}
			if len(refs) == 0 || refs[len(refs)-1] != parent {
				refs = append(refs, parent)
			}
		}
		if most := c.limits.MaxReferences; len(refs) > most {
			c.defect(DefectReferencesTruncated)
			refs = append(refs[:1], refs[len(refs)-most+1:]...)
		}
		h.references = refs
	}

	if c.config.index == IndexNever || c.config.index == IndexAuto && !threads {
		return nil
	}
	topic, _ := orig.ConversationTopic()
	if topic == "" {
		topic = stripped
	}
	h.topic = oneLine(topic)

	if len(index) > 0 {
		if _, err := ParseConversationIndex(index); err != nil || len(index) > indexMax {
			c.defect(DefectConversationIndexInvalid)
		} else if len(index)+indexLevel > indexFull {
			c.defect(DefectConversationIndexFull)
			h.index = index
			return nil
		} else {
			b, err := c.randomBytes(1)
			if err != nil {
				return err
			}
			next, clamped, err := AppendConversationIndex(index, c.now, b[0])
			if err != nil {
				return err
			}
			if clamped {
				c.defect(DefectConversationIndexTimeClamped)
			}
			h.index = next
			return nil
		}
	}
	b, err := c.randomBytes(16)
	if err != nil {
		return err
	}
	h.index = NewConversationIndex(c.now, [16]byte(b))
	return nil
}

func (c *composer) writableID(id string) bool {
	ok := id != "" && len(id) <= 512 && strings.IndexFunc(id, func(r rune) bool {
		return r == '<' || r == '>' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
	if !ok {
		c.defect(DefectInvalidMessageIDDropped)
	}
	return ok
}

// content builds the new message's parts.
func (c *composer) content(orig item.Item, v verb) (*eml.Entity, error) {
	var b bodies
	var err error
	attached := v == forward && c.asAttached
	if !c.noQuote && !attached {
		if b, err = c.original(orig); err != nil {
			return nil, err
		}
	}

	// An inline forward says what it forwards even when there is no body.
	banner := v == forward && !attached && !c.noQuote
	quoted := b.hasText || b.hasHTML
	wantText, wantHTML := b.hasText, b.hasHTML
	if !quoted {
		wantHTML = c.html != ""
		wantText = c.text != "" || !wantHTML || banner
	}

	var text, page strings.Builder
	author := lineFeeds(c.text)
	// An author who gave HTML alone is heard in the plain part too.
	if author == "" && c.html != "" && wantText {
		author = display.Text(c.html, display.WithTextLimits(display.Limits{MaxInput: -1, MaxOutput: -1})).Text
	}
	for _, line := range lines(author) {
		if b.flowed {
			ownLine(&text, line)
		} else {
			text.WriteString(line + "\n")
		}
	}
	if c.html != "" {
		page.WriteString(c.html)
	} else {
		page.WriteString(textHTML(c.text))
	}
	if (quoted || banner) && text.Len() > 0 {
		text.WriteByte('\n')
	}

	switch {
	case banner:
		block := c.headerBlock(orig)
		for _, line := range block {
			if b.flowed {
				ownLine(&text, line)
			} else {
				text.WriteString(line + "\n")
			}
		}
		text.WriteByte('\n')
		for _, line := range lines(b.text) {
			text.WriteString(line + "\n")
		}
		page.WriteString("<div>")
		for i, line := range block {
			if i > 0 {
				page.WriteString("<br>\n")
			}
			page.WriteString(html.EscapeString(line))
		}
		page.WriteString("</div>\n<br>\n")
		page.WriteString(bodyContent(b.html))
	case quoted:
		line := c.attributionLine(orig)
		if line != "" {
			if b.flowed {
				ownLine(&text, line)
			} else {
				text.WriteString(line + "\n")
			}
			page.WriteString("<div>" + html.EscapeString(line) + "</div>\n")
		}
		for _, l := range lines(b.text) {
			quoteLine(&text, l, b.flowed)
		}
		page.WriteString(`<blockquote type="cite">` + bodyContent(b.html) + "</blockquote>\n")
	}

	var textPart, htmlPart *eml.Entity
	if wantText {
		var extra string
		if b.flowed {
			extra = "; format=flowed"
			if b.delsp {
				extra += "; delsp=yes"
			}
		}
		if textPart, err = newTextPart("plain", text.String(), extra); err != nil {
			return nil, err
		}
	}
	if wantHTML {
		if htmlPart, err = newTextPart("html", page.String(), ""); err != nil {
			return nil, err
		}
	}

	var related, mixed []*eml.Entity
	if attached {
		part, err := c.attachedMessage(orig)
		if err != nil {
			return nil, err
		}
		if part != nil {
			mixed = append(mixed, part)
		}
	} else {
		var shown map[string]bool
		if b.hasHTML {
			shown = cidReferences(b.html)
		}
		if len(shown) > 0 || v == forward || c.attach {
			list, err := orig.Attachments()
			if err != nil {
				return nil, err
			}
			for _, a := range list {
				if a.ContentID != "" && !writableContentID(a.ContentID) {
					if shown[a.ContentID] || v == forward || c.attach {
						c.defect(DefectInvalidMessageIDDropped)
					}
					a.ContentID = ""
				}
				inline := a.ContentID != "" && shown[a.ContentID]
				if !inline && v != forward && !c.attach {
					continue
				}
				part, err := c.carry(a, inline, 0)
				switch {
				case err != nil:
					return nil, err
				case part == nil:
				case inline:
					related = append(related, part)
				default:
					mixed = append(mixed, part)
				}
			}
		}
	}
	return c.assemble(textPart, htmlPart, related, mixed)
}

// attributionLine is the line above a reply's quote.
func (c *composer) attributionLine(orig item.Item) string {
	if c.attribution != nil {
		return oneLine(*c.attribution)
	}
	who := names(orig.From(), 20)
	sent, dated := orig.Sent()
	switch {
	case !dated && who == "":
		return ""
	case !dated:
		return who + " wrote:"
	case who == "":
		who = "an unknown sender"
	}
	return "On " + eml.FormatDate(sent.Time) + ", " + who + " wrote:"
}

// headerBlock is what an inline forward says about the original.
func (c *composer) headerBlock(orig item.Item) []string {
	banner := "Forwarded message"
	if c.banner != nil {
		banner = oneLine(*c.banner)
	}
	block := []string{"---------- " + banner + " ----------"}
	add := func(name, value string) {
		if value != "" {
			block = append(block, name+": "+value)
		}
	}
	add("From", names(orig.From(), c.limits.MaxRecipients))
	if sent, ok := orig.Sent(); ok {
		add("Date", eml.FormatDate(sent.Time))
	}
	subject, _ := orig.Subject()
	add("Subject", oneLine(subject))
	add("To", names(orig.To(), c.limits.MaxRecipients))
	add("Cc", names(orig.Cc(), c.limits.MaxRecipients))
	return block
}

// names writes up to most people as text.
func names(list []item.Address, most int) string {
	var out []string
	for _, a := range list[:min(len(list), most)] {
		name, addr := strings.TrimSpace(oneLine(a.Name)), oneLine(a.Addr)
		if a.X500 != "" && !strings.Contains(addr, "@") {
			addr = ""
		}
		switch {
		case name != "" && addr != "":
			out = append(out, name+" <"+addr+">")
		case name != "" || addr != "":
			out = append(out, name+addr)
		}
	}
	return strings.Join(out, ", ")
}

func newTextPart(subtype, text, extra string) (*eml.Entity, error) {
	text = strings.ReplaceAll(lineFeeds(text), "\n", "\r\n")
	charset := "us-ascii"
	if strings.IndexFunc(text, func(r rune) bool { return r >= 0x80 }) >= 0 {
		charset = "utf-8"
	}
	return eml.NewPart("text/"+subtype+"; charset="+charset+extra, item.Bytes([]byte(text)))
}

// assemble nests the parts as mixed(alternative(text, related(html)), attached),
// leaving out every level that would hold one thing.
func (c *composer) assemble(text, page *eml.Entity, related, mixed []*eml.Entity) (*eml.Entity, error) {
	var err error
	if len(related) > 0 && page != nil {
		if page, err = c.multipart("related", append([]*eml.Entity{page}, related...)); err != nil {
			return nil, err
		}
	} else {
		mixed = append(related, mixed...)
	}
	root := text
	switch {
	case root == nil:
		root = page
	case page != nil:
		if root, err = c.multipart("alternative", []*eml.Entity{text, page}); err != nil {
			return nil, err
		}
	}
	if len(mixed) > 0 {
		return c.multipart("mixed", append([]*eml.Entity{root}, mixed...))
	}
	return root, nil
}

func (c *composer) multipart(subtype string, parts []*eml.Entity) (*eml.Entity, error) {
	e, err := eml.NewMultipart(subtype, parts...)
	if err != nil || !c.seeded {
		return e, err
	}
	b, err := c.randomBytes(16)
	if err != nil {
		return nil, err
	}
	return e, e.SetBoundary("=_" + hex.EncodeToString(b))
}

// headers is what the new message's header block says.
type headers struct {
	from, replyTo, to, cc []eml.Address
	subject               string
	date                  time.Time // no Date field when zero
	id                    string
	inReplyTo, references []string
	topic                 string
	index                 []byte
}

func written(list []item.Address) []eml.Address {
	var out []eml.Address
	for _, a := range list {
		out = append(out, eml.Address{Name: a.Name, Addr: a.Addr})
	}
	return out
}

// message puts a header block on root. [eml.Draft] writes the fields, so that
// composed and new messages are written alike; it insists on an author, a
// recipient, an identifier and a date, so those not wanted are removed again.
func (c *composer) message(h headers, root *eml.Entity) (*eml.Message, error) {
	nobody := []eml.Address{{Addr: "nobody@invalid"}}
	d := eml.Draft{From: h.from, ReplyTo: h.replyTo, To: h.to, Cc: h.cc, Subject: h.subject, Date: h.date,
		MessageID: h.id, InReplyTo: h.inReplyTo, References: h.references, UTF8Headers: c.utf8}
	if len(d.From) == 0 {
		d.From = nobody
	}
	d.Bcc = nobody
	if d.MessageID == "" {
		d.MessageID = "none@invalid"
	}
	if d.Date.IsZero() || d.Date.Year() < 1900 || d.Date.Year() > 9999 {
		d.Date = time.Unix(0, 0)
		h.date = time.Time{}
	}
	// A Subject that cannot be written as it stands is encoded below; until
	// then a placeholder holds its place.
	var encodeSubject bool
	if d.Subject != "" {
		if c.utf8 {
			encodeSubject = !foldable("Subject", d.Subject)
		} else {
			_, err := eml.NewField("Subject", d.Subject)
			encodeSubject = err != nil
		}
		if encodeSubject {
			d.Subject = "x"
		}
	}
	if h.topic != "" {
		if err := addTopic(&d.Header, h.topic, c.utf8); err != nil {
			return nil, err
		}
	}
	if h.index != nil {
		if err := d.Header.Add("Thread-Index", base64.StdEncoding.EncodeToString(h.index)); err != nil {
			return nil, err
		}
	}
	draft, err := d.Message()
	if err != nil {
		return nil, err
	}
	fields := &draft.Root.Header
	if encodeSubject {
		f, err := encodedField("Subject", h.subject)
		if err != nil {
			return nil, err
		}
		i := 0
		for g := range fields.All() {
			if strings.EqualFold(g.Name(), "Subject") {
				if err := fields.Replace(i, f); err != nil {
					return nil, err
				}
				break
			}
			i++
		}
	}
	fields.Del("Bcc")
	if len(h.from) == 0 {
		fields.Del("From")
	}
	if h.id == "" {
		fields.Del("Message-ID")
	}
	if h.date.IsZero() {
		fields.Del("Date")
	}
	var own []eml.Field
	for f := range fields.All() {
		if len(f.Name()) >= 8 && strings.EqualFold(f.Name()[:8], "Content-") {
			continue
		}
		own = append(own, f)
	}
	// These stand before the fields of the body.
	if err := root.Header.InsertAll(0, own...); err != nil {
		return nil, err
	}
	return eml.NewMessage(root), nil
}

// addTopic writes Thread-Topic, as raw UTF-8 when that is wanted and fits one
// line.
func addTopic(h *eml.Header, topic string, raw bool) error {
	const name = "Thread-Topic"
	if raw && !strings.Contains(topic, "=?") && len(topic) < 900 {
		// Header.Add encodes what is not ASCII; a field that was read is kept.
		m, err := eml.Parse([]byte(name + ": " + topic + "\r\n\r\n"))
		if err != nil {
			return err
		}
		if f, ok := m.Root.Header.Lookup(name); ok {
			return h.Insert(h.Len(), f)
		}
	}
	if err := h.Add(name, topic); !errors.Is(err, eml.ErrInvalidHeader) {
		return err
	}
	f, err := encodedField(name, topic)
	if err != nil {
		return err
	}
	return h.Insert(h.Len(), f)
}

// carry makes the part for one attachment of the original, or nil when it is
// left out. depth counts the rebuilt messages around it.
func (c *composer) carry(a item.Attachment, inline bool, depth int) (*eml.Entity, error) {
	mediaType := strings.ToLower(a.ContentType)
	// A name may not end the header line it is written in.
	a.FileName = oneLine(strings.ToValidUTF8(a.FileName, "_"))
	var part *eml.Entity
	var err error
	switch {
	case a.Missing, a.Content != nil && item.Incomplete(a.Content):
		// The bytes are not all there: an empty or cut part would pass for
		// the file.
		c.defect(DefectAttachmentSkipped)
		return nil, nil
	case a.Content != nil && mediaType == "message/rfc822":
		data, ok, terr := c.take(a.Content)
		if !ok {
			return nil, terr
		}
		m, perr := eml.Parse(data)
		if perr != nil {
			c.defect(DefectAttachmentSkipped)
			return nil, nil
		}
		part, err = eml.NewMessagePart(m)
	case a.Content != nil:
		size, serr := a.Content.Size()
		if errors.Is(serr, fs.ErrClosed) {
			return nil, serr
		}
		if serr != nil || size > c.limits.MaxCarriedBytes-c.carried {
			c.defect(DefectAttachmentSkipped)
			return nil, nil
		}
		// It is read through now, so that one that cannot be read whole is
		// left out here rather than failing, or being cut, when the message is
		// written. It is not held: the message reads it again.
		if ok, verr := c.verify(a.Content, size); !ok {
			return nil, verr
		}
		// A raw name is one quoted string, which may not fit a line; RFC 2231
		// continuations then carry all of it.
		raw := c.utf8 && len(a.FileName)+strings.Count(a.FileName, `"`)+strings.Count(a.FileName, `\`) <= 900
		return leafPart(a, inline, raw)
	case a.Embedded != nil && depth < maxRebuilt:
		it, eerr := a.Embedded()
		if errors.Is(eerr, fs.ErrClosed) {
			return nil, eerr
		}
		if eerr != nil {
			c.defect(DefectAttachmentSkipped)
			return nil, nil
		}
		m, merr := c.standalone(it, depth+1)
		if merr != nil || m == nil {
			return nil, merr
		}
		part, err = eml.NewMessagePart(m)
	default:
		c.defect(DefectAttachmentSkipped)
		return nil, nil
	}
	if err != nil || a.FileName == "" {
		return part, err
	}
	value, err := eml.FormatParameters("attachment", eml.Params{{Name: "filename", Value: a.FileName}})
	if err != nil {
		return nil, err
	}
	return part, part.Header.Set("Content-Disposition", value)
}

// take reads content that still fits in what may be carried.
// The error is for content of a file that was closed: the new message would
// silently depend on when that happened, so it is not made.
func (c *composer) take(content item.Content) ([]byte, bool, error) {
	left := c.limits.MaxCarriedBytes - c.carried
	r, err := content.Open()
	if err == nil {
		defer r.Close()
		var data []byte
		data, err = io.ReadAll(io.LimitReader(r, min(left, 1<<62)+1))
		if err == nil && int64(len(data)) <= left {
			c.carried += int64(len(data))
			return data, true, nil
		}
	}
	if errors.Is(err, fs.ErrClosed) {
		return nil, false, err
	}
	c.defect(DefectAttachmentSkipped)
	return nil, false, nil
}

// verify reads through content that still fits in what may be carried, and
// reports whether all size bytes of it are there. The error is as for take.
func (c *composer) verify(content item.Content, size int64) (bool, error) {
	left := c.limits.MaxCarriedBytes - c.carried
	r, err := content.Open()
	if err == nil {
		defer r.Close()
		var n int64
		n, err = io.Copy(io.Discard, io.LimitReader(r, min(left, 1<<62)+1))
		if err == nil && n >= size && n <= left {
			c.carried += n
			return true, nil
		}
	}
	if errors.Is(err, fs.ErrClosed) {
		return false, err
	}
	c.defect(DefectAttachmentSkipped)
	return false, nil
}

// leafPart takes the part a draft makes for an attachment, so that names and
// identifiers are written one way.
func leafPart(a item.Attachment, inline bool, utf8 bool) (*eml.Entity, error) {
	d := eml.Attachment{FileName: a.FileName, ContentType: a.ContentType, ContentID: a.ContentID,
		Inline: inline, Content: a.Content}
	// What the original says may not be writable: its type falls back to
	// plain bytes.
	if t, _, ok := strings.Cut(d.ContentType, "/"); !ok || t == "multipart" {
		d.ContentType = ""
	} else if _, err := eml.NewPart(d.ContentType, nil); err != nil {
		d.ContentType = ""
	}
	nobody := []eml.Address{{Addr: "nobody@invalid"}}
	m, err := (&eml.Draft{From: nobody, To: nobody, Text: " ", UTF8Headers: utf8,
		Attachments: []eml.Attachment{d}}).Message()
	if err != nil {
		return nil, err
	}
	return m.Root.Parts()[1], nil
}

// attachedMessage is the original as a message/rfc822 attachment.
func (c *composer) attachedMessage(orig item.Item) (*eml.Entity, error) {
	m, err := c.standalone(orig, 0)
	if err != nil || m == nil {
		return nil, err
	}
	// A MIME original goes as its own bytes; what it lacks is still said.
	for e := range m.Root.All() {
		if _, away := e.Header.Lookup("X-Apple-Content-Length"); away && e.Kind() == eml.KindLeaf {
			if size, err := e.Body().Size(); err == nil && size == 0 {
				c.defect(DefectAttachmentSkipped)
			}
		}
	}
	part, err := eml.NewMessagePart(m)
	if err != nil {
		return nil, err
	}
	subject, _ := orig.Subject()
	value, err := eml.FormatParameters("attachment", eml.Params{{Name: "filename", Value: fileName(subject)}})
	if err != nil {
		return nil, err
	}
	if c.utf8 {
		if name := fileName(subject); !strings.Contains(name, "=?") {
			value = `attachment; filename="` + name + `"`
		}
	}
	return part, part.Header.Set("Content-Disposition", value)
}

// fileName makes "<subject>.eml" without path separators or what a common file
// system refuses.
func fileName(subject string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(oneLine(subject), "_"))
	if r := []rune(name); len(r) > 100 {
		name = string(r[:100])
	}
	if name = strings.Trim(name, " ."); name == "" {
		name = "message"
	}
	return name + ".eml"
}

// How deep messages inside messages are rebuilt, and how many in all.
const (
	maxRebuilt      = 8
	maxRebuiltInAll = 500
)

var errFull = errors.New("compose: over the carried limit")

// cappedBuffer refuses to grow past most.
type cappedBuffer struct {
	bytes.Buffer
	most int64
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if int64(b.Len())+int64(len(p)) > b.most {
		return 0, errFull
	}
	return b.Buffer.Write(p)
}

// exported is the MIME form of an item that has one of its own: what the
// caller's exporter gives, or else an Outlook item as [convert.ToMIME] writes
// it. It is nil for any other item, which is then rebuilt.
func (c *composer) exported(it item.Item) (*eml.Message, item.LossReport, error) {
	if c.export != nil {
		if m, losses, err := c.export(it); m != nil || err != nil {
			return m, losses, err
		}
	}
	if m, ok := mapi.Of(it); ok {
		// Messages that hold themselves, or far too many others, are left to
		// rebuilding, which bounds what it copies.
		if all, err := holdsAtMost(m, maxRebuiltInAll); err != nil || !all {
			return nil, nil, err
		}
		out, losses, err := convert.ToMIME(m, convert.WithoutIncompleteAttachments())
		for _, l := range losses {
			if l.Code == convert.CodeAttachmentWithoutData || l.Code == convert.CodeAttachmentIncomplete {
				c.defect(DefectAttachmentSkipped)
			}
			if l.Code == convert.CodeLimitExceeded || l.Code == mapi.DefectRecipientsIncomplete {
				c.defect(DefectOriginalIncomplete)
			}
		}
		return out, losses, err
	}
	return nil, nil, nil
}

// holdsAtMost reports that no more than most messages are embedded in m, at
// every depth together.
func holdsAtMost(m *mapi.Message, most int) (bool, error) {
	for stack := []*mapi.Message{m}; len(stack) > 0; {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		attachments, err := next.AttachmentTable()
		if err != nil {
			return false, err
		}
		for _, a := range attachments {
			inner, err := a.Message()
			if err != nil {
				return false, err
			}
			if inner == nil {
				continue
			}
			if most--; most < 0 {
				return false, nil
			}
			stack = append(stack, inner)
		}
	}
	return true, nil
}

// standalone returns a copy of an item as a MIME message of its own, or nil
// when it does not fit in what may be carried. A MIME message is copied byte
// for byte, and the original's tree is not touched.
func (c *composer) standalone(it item.Item, depth int) (*eml.Message, error) {
	outlook, _ := mapi.Of(it)
	if c.tooBig[outlook] {
		c.defect(DefectAttachmentSkipped)
		return nil, nil
	}
	m, ok := it.(*eml.Message)
	if !ok {
		exported, losses, err := c.exported(it)
		if err != nil {
			return nil, err
		}
		m = exported
		for _, l := range losses {
			c.losses.Add(l)
		}
	}
	// What was carried while rebuilding is counted once, in the whole.
	if m == nil {
		// Items that hold each other would otherwise multiply without end.
		if c.rebuilt++; c.rebuilt > maxRebuiltInAll {
			c.defect(DefectAttachmentSkipped)
			return nil, nil
		}
		before := c.carried
		var err error
		m, err = c.rebuild(it, depth)
		c.carried = before
		if err != nil || m == nil {
			return nil, err
		}
		c.defect(DefectParentSynthesized)
	}
	out := &cappedBuffer{most: c.limits.MaxCarriedBytes - c.carried}
	if _, err := m.WriteTo(out); err != nil {
		if errors.Is(err, errFull) {
			// The room left only shrinks.
			if outlook != nil {
				if c.tooBig == nil {
					c.tooBig = map[*mapi.Message]bool{}
				}
				c.tooBig[outlook] = true
			}
			c.defect(DefectAttachmentSkipped)
			return nil, nil
		}
		return nil, err
	}
	c.carried += int64(out.Len())
	return eml.Parse(out.Bytes())
}

// rebuild makes a MIME message from what the shared view shows of an item.
func (c *composer) rebuild(it item.Item, depth int) (*eml.Message, error) {
	// People who have no address keep their name, as an empty group.
	people := func(list []item.Address) []eml.Address {
		var out []eml.Address
		for _, a := range list[:min(len(list), c.limits.MaxRecipients)] {
			name := oneLine(a.Name)
			if usableAddress(a.Addr) {
				if m := (eml.Address{Name: name, Addr: a.Addr}); c.writableAddress(m) {
					out = append(out, m)
					continue
				}
				c.defect(DefectInvalidAddressDropped)
			}
			if name != "" {
				if g := (eml.Address{Name: name, Group: true}); c.writableAddress(g) {
					out = append(out, g)
				} else {
					c.defect(DefectInvalidAddressDropped)
				}
			}
		}
		return out
	}
	ids := func(list []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(id string) bool { return !c.writableID(id) })
	}
	subject, _ := it.Subject()
	h := headers{from: people(it.From()), replyTo: people(it.ReplyTo()), to: people(it.To()), cc: people(it.Cc()),
		subject: oneLine(subject), inReplyTo: ids(it.InReplyTo()), references: ids(it.References())}
	if id := it.MessageID(); id != "" && c.writableID(id) {
		h.id = id
	}
	if sent, ok := it.Sent(); ok {
		h.date = sent.Time
	}

	var parts [2]*eml.Entity
	for i, get := range []func() (*item.Body, error){it.TextBody, it.HTMLBody} {
		body, err := get()
		if err != nil {
			return nil, err
		}
		if body == nil {
			continue
		}
		data, ok, err := c.take(body.Content)
		if !ok {
			return nil, err
		}
		s := strings.ToValidUTF8(string(data), "\uFFFD")
		if body.Decode != nil {
			s = body.Decode(data)
		}
		if parts[i], err = newTextPart([]string{"plain", "html"}[i], s, ""); err != nil {
			return nil, err
		}
	}
	list, err := it.Attachments()
	if err != nil {
		return nil, err
	}
	var related, mixed []*eml.Entity
	for _, a := range list {
		if a.ContentID != "" && !writableContentID(a.ContentID) {
			c.defect(DefectInvalidMessageIDDropped)
			a.ContentID = ""
		}
		inline := a.Inline && a.ContentID != "" && parts[1] != nil
		part, err := c.carry(a, inline, depth)
		switch {
		case err != nil:
			return nil, err
		case part == nil:
		case inline:
			related = append(related, part)
		default:
			mixed = append(mixed, part)
		}
	}
	if parts[0] == nil && parts[1] == nil {
		if parts[0], err = newTextPart("plain", "", ""); err != nil {
			return nil, err
		}
	}
	root, err := c.assemble(parts[0], parts[1], related, mixed)
	if err != nil {
		return nil, err
	}
	return c.message(h, root)
}
