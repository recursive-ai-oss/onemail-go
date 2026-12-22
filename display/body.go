package display

import (
	"io"
	"strings"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/rtf"
)

// BodyKind says which form of a body was chosen.
type BodyKind uint8

// The kinds.
const (
	NoBody BodyKind = iota
	HTMLBody
	TextBody
)

// Body is the body of an item chosen for showing.
type Body struct {
	Kind BodyKind
	// Text is the HTML or plain text, decoded. HTML is not sanitised.
	Text string
	// Flowed and DelSp report a format=flowed text body (RFC 3676), which
	// [ParseFlowed] reads.
	Flowed, DelSp bool
	// FromRTF reports that the body was taken from, or converted from, the
	// item's rich text body.
	FromRTF bool
	// Truncated reports that the stored body was longer than MaxInput.
	Truncated bool
}

// BestBody chooses the body of an item that a reader should see: the HTML body,
// or what the rich text body holds, and otherwise the plain text. With
// [PreferText] the plain text comes first. An HTML body that would show nothing
// gives way to plain text. The errors are those of reading the item.
func BestBody(it item.Item, opts ...Option) (Body, error) {
	o := newOptions(opts)
	text, err := textBody(it, &o)
	if err != nil {
		return Body{}, err
	}
	if o.preferText && text.Kind != NoBody {
		return text, nil
	}
	html, err := htmlBody(it, &o)
	if err != nil {
		return Body{}, err
	}
	if html.Kind != NoBody && (text.Kind == NoBody || showsSomething(html.Text, &o)) {
		return html, nil
	}
	return text, nil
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

func textBody(it item.Item, o *options) (Body, error) {
	b, err := it.TextBody()
	if err != nil || b == nil {
		return Body{}, err
	}
	text, cut, err := readBody(b, o.limits.MaxInput)
	if err != nil {
		return Body{}, err
	}
	out := Body{Kind: TextBody, Text: text, Truncated: cut}
	if m, ok := it.(*eml.Message); ok {
		if e := m.BodyEntity("text/plain"); e != nil {
			_, params := e.ContentType()
			out.Flowed = asciiLower(params.Get("format")) == "flowed"
			out.DelSp = out.Flowed && asciiLower(params.Get("delsp")) == "yes"
		}
	}
	return out, nil
}

// htmlBody returns the stored HTML, or what the rich text body wraps or can be
// converted to.
func htmlBody(it item.Item, o *options) (Body, error) {
	b, err := it.HTMLBody()
	if err != nil {
		return Body{}, err
	}
	if b != nil {
		text, cut, err := readBody(b, o.limits.MaxInput)
		return Body{Kind: HTMLBody, Text: text, Truncated: cut}, err
	}
	b, err = it.RTFBody()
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
	// Damaged rich text gives what can be read of it, or nothing.
	if e, err := rtf.Deencapsulate(data); err == nil {
		switch e.Kind {
		case rtf.KindHTML:
			return Body{Kind: HTMLBody, Text: e.Text, FromRTF: true}, nil
		case rtf.KindText:
			// The wrapped text is the plain body's job when there is one.
			if t, err := it.TextBody(); err == nil && t == nil {
				return Body{Kind: TextBody, Text: e.Text, FromRTF: true}, nil
			}
			return Body{}, nil
		}
	}
	c, err := rtf.ToHTML(data)
	if err != nil || c.HTML == "" {
		return Body{}, nil
	}
	return Body{Kind: HTMLBody, Text: c.HTML, FromRTF: true}, nil
}
