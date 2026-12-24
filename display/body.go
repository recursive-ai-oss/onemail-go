package display

import (
	"io"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/rtf"
)

// BodyKind says which form of a body was chosen.
type BodyKind uint8

// The kinds.
const (
	NoBody BodyKind = iota
	HTMLBody
	TextBody
	// RichTextBody is rich text that gives neither HTML nor text.
	RichTextBody
)

// String returns "none", "html", "text" or "rtf".
func (k BodyKind) String() string { return name([]string{"none", "html", "text", "rtf"}, int(k)) }

// Origin says where the text of a [Body] came from.
type Origin uint8

// The origins.
const (
	OriginStored          Origin = iota // as the item stores it
	OriginRTFEncapsulated               // wrapped in the rich text body (MS-OXRTFEX)
	OriginRTFConverted                  // converted from rich text
	OriginHTMLToText                    // made from the HTML body
	OriginTextToHTML                    // made from the text body
	OriginFlowedDecoded                 // a format=flowed body, its lines joined
)

// String returns the hyphenated name, such as "rtf-converted".
func (o Origin) String() string {
	return name([]string{"stored", "rtf-encapsulated", "rtf-converted", "html-to-text", "text-to-html",
		"flowed-decoded"}, int(o))
}

// Reason says why [Select] chose a body.
type Reason uint8

// The reasons.
const (
	ReasonNoBody  Reason = iota // there is none
	HTMLPreferred               // HTML, the item having text too
	HTMLOnly                    // HTML, there being no text
	TextOnly                    // text, there being no HTML
	TextPreferred               // text, as [PreferText] asks
	NativeText                  // text, the Outlook item having been written as it (PidTagNativeBody)
	EmptyHTML                   // text, the HTML showing nothing
	StaleText                   // from the rich text, which is newer than the other bodies (PidTagRtfInSync)
	RTFOnly                     // rich text that gives neither HTML nor text
)

// String returns the hyphenated name, such as "native-text".
func (r Reason) String() string {
	return name([]string{"no-body", "html-preferred", "html-only", "text-only", "text-preferred", "native-text",
		"empty-html", "stale-text", "rtf-only"}, int(r))
}

func name(names []string, i int) string {
	if i < len(names) {
		return names[i]
	}
	return "unknown"
}

// Body is a body of an item, decoded.
type Body struct {
	Kind BodyKind
	// ContentType is "text/html", "text/plain" or "application/rtf", and ""
	// with no body.
	ContentType string
	// Charset is the charset the stored body was in, or "utf-8" for one that
	// was made.
	Charset string
	// Text is the HTML or plain text. HTML is not sanitised. A format=flowed
	// body is joined as [DecodeFlowed] does.
	Text   string
	Origin Origin
	// FromRTF reports that the body was taken from, or converted from, the
	// item's rich text body, directly or through a further conversion.
	FromRTF bool
	// Flowed and DelSp report a format=flowed stored body (RFC 3676), and
	// Paragraphs holds what it was read as.
	Flowed, DelSp bool
	Paragraphs    []Paragraph
	// Truncated reports that the body is not whole, the stored one being
	// longer than a limit.
	Truncated bool
	// Defects says what was lost or altered in making the body.
	Defects []item.Defect
}

// Selection is the body chosen for a reader, and why.
type Selection struct {
	Reason Reason
	Body   Body
	// Defects says how an item that can be read two ways was read.
	Defects []item.Defect
}

// Select chooses the body of an item that a reader should see. For an Outlook
// item whose rich text is newer than its other bodies (PidTagRtfInSync is
// false), that is what the rich text holds; for one written as plain text
// (PidTagNativeBody 1 or 4), the text. Otherwise it is the HTML, stored or from
// the rich text, when it shows anything, and then the plain text. With
// [PreferText] the plain text comes first. The errors are those of reading the
// item.
func Select(it item.Item, opts ...Option) (Selection, error) {
	o := newOptions(opts)
	c, err := candidates(it, &o)
	if err != nil {
		return Selection{}, err
	}
	var s Selection
	text, html := c.text, c.html
	shows := func(b Body) bool { return b.Kind != NoBody && showsSomething(b.Text, &o) }
	if m, ok := it.(*eml.Message); ok && htmlFirst(m) {
		addDefect(&s.Defects, DefectAlternativeOrder)
	}
	switch {
	case c.stale:
		s.Reason, s.Body = StaleText, html
		if html.Kind == NoBody {
			s.Body = text
		}
		addDefect(&s.Defects, DefectStaleText)
	case o.preferText && text.Kind != NoBody:
		s.Reason, s.Body = TextPreferred, text
		if html.Kind == NoBody {
			s.Reason = TextOnly
		}
	case c.native && text.Kind != NoBody && strings.TrimSpace(text.Text) != "" && shows(html):
		s.Reason, s.Body = NativeText, text
	case html.Kind != NoBody && (text.Kind == NoBody || shows(html)):
		s.Reason, s.Body = HTMLPreferred, html
		if text.Kind == NoBody {
			s.Reason = HTMLOnly
		}
	case text.Kind != NoBody:
		s.Reason, s.Body = TextOnly, text
		if html.Kind != NoBody {
			s.Reason = EmptyHTML
			addDefect(&s.Defects, DefectEmptyHTML)
		}
	default:
		b, err := it.RTFBody()
		if err != nil {
			return Selection{}, err
		}
		if b != nil {
			text, cut, err := readBody(b, o.limits.MaxInput)
			if err != nil {
				return Selection{}, err
			}
			// Rich text that wraps a plain body holds nothing but that body.
			if rtf.Detect([]byte(text)) == rtf.KindNone {
				s.Reason = RTFOnly
				s.Body = Body{Kind: RichTextBody, ContentType: "application/rtf", Text: text, Truncated: cut, FromRTF: true}
				addDefect(&s.Defects, DefectOnlyRTF)
			}
		}
	}
	return s, nil
}

// BestBody returns the body that [Select] chooses.
func BestBody(it item.Item, opts ...Option) (Body, error) {
	s, err := Select(it, opts...)
	return s.Body, err
}

// AsText returns the plain text of an item: its text body, or else what [Text]
// makes of its HTML with the options given. An item with neither gives a body
// of kind [NoBody]. The errors are those of reading the item.
func AsText(it item.Item, opts ...TextOption) (Body, error) {
	o := newOptions(nil)
	c, err := candidates(it, &o)
	if err != nil || c.text.Kind != NoBody || c.html.Kind == NoBody {
		return c.text, err
	}
	p := Text(c.html.Text, opts...)
	b := Body{Kind: TextBody, ContentType: "text/plain", Charset: "utf-8", Text: p.Text, Origin: OriginHTMLToText, FromRTF: c.html.FromRTF,
		Truncated: p.Truncated || c.html.Truncated, Defects: p.Defects}
	return b, nil
}

// AsHTML returns the HTML of an item: its HTML body, stored or from the rich
// text, or else what [FromText] makes of its text with the options given. It is
// not sanitised. An item with neither gives a body of kind [NoBody]. The errors
// are those of reading the item.
func AsHTML(it item.Item, opts ...FromTextOption) (Body, error) {
	o := newOptions(nil)
	c, err := candidates(it, &o)
	if err != nil || c.html.Kind != NoBody || c.text.Kind == NoBody {
		return c.html, err
	}
	var m Markup
	if c.text.Flowed {
		m = FromParagraphs(c.text.Paragraphs, opts...)
	} else {
		m = FromText(c.text.Text, opts...)
	}
	b := Body{Kind: HTMLBody, ContentType: "text/html", Charset: "utf-8", Text: m.HTML, Origin: OriginTextToHTML, FromRTF: c.text.FromRTF,
		Truncated: m.Truncated || c.text.Truncated, Defects: m.Defects}
	return b, nil
}

// htmlFirst reports that the HTML and text bodies are alternatives of which
// HTML comes first, which by RFC 2046 section 5.1.4 makes the text preferred.
func htmlFirst(m *eml.Message) bool {
	text, html := m.BodyEntity("text/plain"), m.BodyEntity("text/html")
	if text == nil || html == nil {
		return false
	}
	// Where each entity was found from, and in which order.
	parent := map[*eml.Entity]*eml.Entity{}
	stack := []*eml.Entity{m.Root}
	htmlSeen := false
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e == html {
			htmlSeen = true
		}
		if e == text {
			break
		}
		parts := e.Parts()
		for i := len(parts) - 1; i >= 0; i-- {
			parent[parts[i]] = e
			stack = append(stack, parts[i])
		}
	}
	if !htmlSeen {
		return false
	}
	above := map[*eml.Entity]bool{}
	for e := html; e != nil; e = parent[e] {
		above[e] = true
	}
	e := text
	for e != nil && !above[e] {
		e = parent[e]
	}
	if e == nil {
		return false
	}
	t, _ := e.ContentType()
	return t == "multipart/alternative"
}

// showsSomething reports whether HTML has words or a picture to show.
func showsSomething(html string, o *options) bool {
	s := &sanitizer{o: &options{limits: o.limits}}
	s.run(html)
	out := string(s.out)
	for out != "" {
		i := strings.IndexByte(out, '<')
		if i < 0 {
			i = len(out)
		}
		if strings.TrimSpace(strings.ReplaceAll(out[:i], "&nbsp;", " ")) != "" {
			return true
		}
		out = out[i:]
		if strings.HasPrefix(out, "<img") || strings.HasPrefix(out, "<hr") {
			return true
		}
		j := strings.IndexByte(out, '>')
		if j < 0 {
			break
		}
		out = out[j+1:]
	}
	return false
}

// readBody reads and decodes a stored body, up to the input limit.
func readBody(b *item.Body, limit int) (string, bool, error) {
	r, err := b.Content.Open()
	if err != nil {
		return "", false, err
	}
	defer r.Close()
	// A character of the input takes at most four bytes in any charset.
	most := int64(limit)
	if limit < 1<<40 {
		most = int64(limit)*4 + 1
	}
	data, err := io.ReadAll(io.LimitReader(r, most))
	if err != nil {
		return "", false, err
	}
	var text string
	if b.Decode != nil {
		text = b.Decode(data)
	} else {
		text = string(data)
	}
	return text, int64(len(data)) == most, nil
}

// bodies are the stored text and HTML of an item, either of kind NoBody when
// missing.
type bodies struct {
	text, html    Body
	stale, native bool
}

// outlook is what a MAPI item says about its bodies beyond the shared view.
type outlook interface {
	Bool(mapi.Key) (value, ok bool)
	Int32(mapi.Key) (int32, bool)
	String(mapi.Key) (string, bool)
	Binary(mapi.Key) ([]byte, bool)
	RTFCompressed() item.Content
}

func candidates(it item.Item, o *options) (bodies, error) {
	var c bodies
	m, isOutlook := it.(outlook)
	if isOutlook {
		if n, ok := m.Int32(mapi.PidTagNativeBody); ok {
			c.native = n == 1 || n == 4
		}
		if sync, ok := m.Bool(mapi.PidTagRtfInSync); ok && !sync {
			wrapped, err := unwrapped(it, o)
			if err != nil {
				return c, err
			}
			switch wrapped.Kind {
			case HTMLBody:
				c.html, c.stale = wrapped, true
				return c, nil
			case TextBody:
				c.text, c.stale = wrapped, true
				return c, nil
			}
		}
	}

	t, err := it.TextBody()
	if err != nil {
		return c, err
	}
	if t != nil {
		if c.text, err = stored(TextBody, "text/plain", t, o); err != nil {
			return c, err
		}
	}
	h, err := it.HTMLBody()
	if err != nil {
		return c, err
	}
	if h != nil {
		if c.html, err = stored(HTMLBody, "text/html", h, o); err != nil {
			return c, err
		}
	}

	switch msg := it.(type) {
	case *eml.Message:
		if e := msg.BodyEntity("text/plain"); e != nil && c.text.Kind != NoBody {
			_, params := e.ContentType()
			if asciiLower(params.Get("format")) == "flowed" {
				c.text.Flowed, c.text.DelSp = true, asciiLower(params.Get("delsp")) == "yes"
				c.text.Paragraphs = ParseFlowed(c.text.Text, c.text.DelSp)
				c.text.Text, c.text.Origin = DecodeFlowed(c.text.Text, c.text.DelSp), OriginFlowedDecoded
			}
		}
	}

	// An Outlook item's view takes what it lacks from the rich text.
	if isOutlook {
		_, plain := m.String(mapi.PidTagBody)
		_, binary := m.Binary(mapi.PidTagHtml)
		_, markup := m.String(mapi.PidTagBodyHtml)
		var taken []*Body
		if !plain && c.text.Kind != NoBody {
			taken = append(taken, &c.text)
		}
		if !binary && !markup && c.html.Kind != NoBody {
			taken = append(taken, &c.html)
		}
		if len(taken) == 0 {
			return c, nil
		}
		from := OriginRTFEncapsulated
		data, err := it.RTFBody()
		if err != nil {
			return c, err
		}
		if data != nil {
			text, _, err := readBody(data, o.limits.MaxInput)
			if err != nil {
				return c, err
			}
			if rtf.Detect([]byte(text)) == rtf.KindNone {
				from = OriginRTFConverted
			}
		}
		for _, b := range taken {
			b.Origin, b.FromRTF = from, true
		}
		return c, nil
	}

	if c.html.Kind == NoBody {
		wrapped, err := unwrapped(it, o)
		if err != nil {
			return c, err
		}
		switch {
		case wrapped.Kind == HTMLBody:
			c.html = wrapped
		case wrapped.Kind == TextBody && c.text.Kind == NoBody:
			c.text = wrapped
		}
	}
	return c, nil
}

func stored(kind BodyKind, contentType string, b *item.Body, o *options) (Body, error) {
	text, cut, err := readBody(b, o.limits.MaxInput)
	return Body{Kind: kind, ContentType: contentType, Charset: b.Charset, Text: text, Truncated: cut || item.Incomplete(b.Content)}, err
}

// unwrapped returns what the rich text body of an item wraps or can be
// converted to; a body of kind NoBody when there is nothing.
func unwrapped(it item.Item, o *options) (Body, error) {
	b, err := it.RTFBody()
	if err != nil || b == nil {
		return Body{}, err
	}
	r, err := b.Content.Open()
	if err != nil {
		return Body{}, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(min(o.limits.MaxInput, 1<<40))*4))
	if err != nil {
		return Body{}, err
	}
	made := func(kind BodyKind, contentType, text string, from Origin) Body {
		return Body{Kind: kind, ContentType: contentType, Charset: "utf-8", Text: text, Origin: from, FromRTF: true}
	}
	// Damaged rich text gives what can be read of it, or nothing.
	if e, err := rtf.Deencapsulate(data); err == nil {
		switch e.Kind {
		case rtf.KindHTML:
			return made(HTMLBody, "text/html", e.Text, OriginRTFEncapsulated), nil
		case rtf.KindText:
			return made(TextBody, "text/plain", e.Text, OriginRTFEncapsulated), nil
		}
	}
	c, err := rtf.ToHTML(data)
	if err != nil || c.HTML == "" {
		return Body{}, nil
	}
	body := made(HTMLBody, "text/html", c.HTML, OriginRTFConverted)
	for _, d := range c.Defects {
		if d.Code == rtf.DefectContentLimitExceeded {
			body.Truncated = true
			body.Defects = append(body.Defects, d)
		}
	}
	return body, nil
}
