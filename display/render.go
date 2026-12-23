package display

import (
	"encoding/base64"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onemail/internal/visible"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// View is a whole item as display HTML.
type View struct {
	// Result holds the view's HTML and the report on the body.
	Result
	// UsedTextBody reports that the plain text body was shown.
	UsedTextBody bool
	// Resolved lists the references in the body that were answered by a part of
	// the item; those parts are left out of the attachment list.
	Resolved []string
	// BodyStart and BodyEnd are the byte offsets in HTML of the body and
	// its style sheet: everything the message's HTML or text body made is in
	// HTML[BodyStart:BodyEnd]. The banner, header block, card and attachment
	// list are outside it. The two are equal when the item has no body.
	BodyStart, BodyEnd int
}

const viewStyle = `.omx-view{font-family:sans-serif}.omx-header{margin:0 0 12px;padding:0 0 8px;border-bottom:1px solid #ccc}` +
	`.omx-subject{font-size:1.3em;font-weight:bold;margin:0 0 4px}.omx-label{color:#666}` +
	`.omx-files{margin:12px 0 0;padding:8px 0 0;border-top:1px solid #ccc;list-style:none}.omx-meta{color:#666}` +
	// A long word without spaces, an address or a file name, wraps and does not
	// run off the page with its end.
	`.omx-header,.omx-files{overflow-wrap:anywhere}`

// Render shows an item as HTML: the status banner of [WithStatusBanner], a
// header block, what [WithCard] gives, the body chosen by [BestBody], and the
// list of attachments. Everything that comes from the item is escaped or, for
// the body, sanitised. In the header block and the list, direction controls
// and characters that show nothing are taken out, a character keeps at most
// four combining marks, the subject, each name, address, file name and content
// type is isolated from the text around it (the bdi element), and a long file
// name is cut in the middle so that its end still shows, as are the local part
// and the domain of a long address, each by itself.
//
// A "cid:" or Content-Location reference in the body (RFC 2392, RFC 2557) is
// answered by the attachment it names, as a data URL for PNG, GIF, JPEG, WebP
// and BMP images within the inline limits, or by [WithAttachmentURL]. Images
// that do not fit are left out and the rest of the message is shown.
//
// The errors are those of reading the item. A nil item gives an empty view.
func Render(it item.Item, opts ...Option) (View, error) {
	var v View
	// A nil item, a nil pointer in the interface included, has nothing to show.
	if r := reflect.ValueOf(it); it == nil || r.Kind() == reflect.Pointer && r.IsNil() {
		return v, nil
	}
	if err := stale(it); err != nil {
		return v, err
	}
	o := newOptions(opts)
	body, err := BestBody(it, opts...)
	if err != nil {
		return v, err
	}
	attachments, err := it.Attachments()
	if err != nil {
		return v, err
	}
	parts := newParts(attachments)
	s := &sanitizer{o: &o}
	var readErr error
	used := make([]bool, len(attachments))
	resolved := map[string]bool{}
	caller := o.resolve
	o.resolve = func(r Reference) (string, bool) {
		if caller != nil {
			if u, ok := caller(r); ok {
				return u, true
			}
		}
		i, ok := parts.find(r)
		if !ok {
			return "", false
		}
		var u string
		if o.attachmentURL != nil {
			if u, ok = s.asked(parts, i, attachments[i]); !ok {
				return "", false
			}
		} else {
			var err error
			u, ok, err = s.dataURL(parts, i)
			if err != nil {
				readErr = err
			}
			if !ok {
				return "", false
			}
		}
		used[i] = true
		name := r.Value
		if r.ContentID {
			name = "cid:" + name
		}
		if !resolved[name] && len(v.Resolved) < o.limits.MaxReported {
			resolved[name] = true
			v.Resolved = append(v.Resolved, name)
		}
		return u, true
	}

	switch body.Kind {
	case HTMLBody:
		s.run(body.Text)
	case TextBody:
		v.UsedTextBody = true
		s.plain(body)
	default:
		s.res.HTML = s.assemble()
	}
	if body.Truncated {
		s.limit("input")
	}
	if readErr != nil {
		return v, readErr
	}
	v.Result = s.res

	b := []byte("<style>" + viewStyle + `</style><div class="omx-view">`)
	if o.banner != nil {
		b = append(b, o.banner(it)...)
	}
	if !o.noHeader {
		b = appendHeader(b, it)
	}
	if o.card != nil {
		b = append(b, o.card(it)...)
	}
	v.BodyStart = len(b)
	b = append(b, s.res.HTML...)
	v.BodyEnd = len(b)
	if body.Kind == NoBody {
		v.BodyEnd = v.BodyStart
	}
	if !o.noAttachments {
		b, err = appendAttachments(b, attachments, used, o.limits.MaxReported)
		if err != nil {
			return v, err
		}
	}
	v.HTML = string(append(b, "</div>"...))
	return v, nil
}

// visibleLine makes text that the sender controls safe to show on one line.
func visibleLine(s string) string { return visible.Line(s) }

func appendLine(b []byte, s string) []byte { return appendText(b, visibleLine(s)) }

// stale returns the reason why part of an Outlook item can no longer be read
// from the store being edited that it came from (see [mapi.Message.Stale]):
// shown without that part, it would pass for the whole item.
func stale(it item.Item) error {
	if m, ok := mapi.Of(it); ok {
		return m.Stale()
	}
	return nil
}

func appendHeader(b []byte, it item.Item) []byte {
	b = append(b, `<div class="omx-header">`...)
	if subject, ok := it.Subject(); ok {
		b = append(b, `<div class="omx-subject">`...)
		b = appendIsolated(b, clip(visibleLine(subject), 1000))
		b = append(b, "</div>"...)
	}
	open := func(label string) {
		b = append(b, `<div><span class="omx-label">`+label+`:</span> `...)
	}
	for _, f := range []struct {
		label string
		list  []item.Address
	}{{"From", it.From()}, {"To", it.To()}, {"Cc", it.Cc()}, {"Bcc", it.Bcc()}} {
		if len(f.list) == 0 {
			continue
		}
		open(f.label)
		for i, a := range f.list {
			if i == 100 {
				b = append(b, " and "+strconv.Itoa(len(f.list)-i)+" more"...)
				break
			}
			if i > 0 {
				b = append(b, ", "...)
			}
			name, addr := clip(visibleLine(a.Name), 200), clipAddress(shownAddress(a.Addr), 320)
			if name != "" {
				b = appendIsolated(b, name)
			}
			switch {
			case addr == "":
			case name == "":
				b = appendIsolated(b, addr)
			default:
				b = append(appendIsolated(append(b, " &lt;"...), addr), "&gt;"...)
			}
		}
		b = append(b, "</div>"...)
	}
	if d, ok := it.Sent(); ok {
		value := d.Time.Format("Mon, 2 Jan 2006 15:04")
		if d.ZoneKnown {
			value += d.Time.Format(" -07:00")
		}
		open("Date")
		b = append(appendLine(b, value), "</div>"...)
	}
	return append(b, "</div>"...)
}

// appendIsolated writes text of the sender's choosing so that its writing
// direction cannot reorder what stands beside it. Text is made safe before it
// is cut, so that what is taken out cannot push the rest past the cut.
func appendIsolated(b []byte, s string) []byte {
	return append(appendLine(append(b, "<bdi>"...), s), "</bdi>"...)
}

// shownAddress is an address made safe for one line, without runs of space.
func shownAddress(addr string) string {
	return strings.Join(strings.Fields(visibleLine(showURL(addr))), " ")
}

// clipMiddle cuts s to about n characters by leaving out its middle, so that
// the end, where an address has its domain and a file its extension, shows.
func clipMiddle(s string, n int) string {
	if len(s) <= n || utf8.RuneCountInString(s) <= n {
		return s
	}
	tail := min(40, n/2)
	end := len(s)
	for range tail {
		_, size := utf8.DecodeLastRuneInString(s[:end])
		end -= size
	}
	return clip(s, n-tail) + s[end:]
}

// clipAddress is clipMiddle for an address, which cuts the local part and the
// domain each on its own: both ends of the domain show, however long it is and
// whatever is written after it.
func clipAddress(s string, n int) string {
	at := strings.LastIndexByte(s, '@')
	if at < 0 || utf8.RuneCountInString(s) <= n {
		return clipMiddle(s, n)
	}
	domain := min(utf8.RuneCountInString(s[at:]), n*2/3)
	return clipMiddle(s[:at], n-domain) + clipMiddle(s[at:], domain)
}

// clip cuts s to at most n characters, marking the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

func appendAttachments(b []byte, list []item.Attachment, used []bool, most int) ([]byte, error) {
	open := false
	n := 0
	for i, a := range list {
		if used[i] {
			continue
		}
		if !open {
			b = append(b, `<ul class="omx-files">`...)
			open = true
		}
		if n++; n > most {
			b = append(b, "<li>…</li>"...)
			break
		}
		// Runs of spaces are one, or they could push the extension out of the
		// name that is kept.
		name := strings.Join(strings.Fields(visibleLine(a.FileName)), " ")
		if name == "" {
			name = "(unnamed)"
		}
		b = append(b, "<li>"...)
		b = appendIsolated(b, clipMiddle(name, 300))
		b = append(b, ` <span class="omx-meta">`...)
		b = appendIsolated(b, clip(visibleLine(a.ContentType), 100))
		if a.Content != nil {
			// An attachment whose size cannot be read is still listed.
			if size, err := a.Content.Size(); err == nil {
				b = append(b, ", "...)
				b = append(b, formatSize(size)...)
			}
		}
		b = append(b, "</span></li>"...)
	}
	if open {
		b = append(b, "</ul>"...)
	}
	return b, nil
}

func formatSize(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10) + " bytes"
	case n < 1_000_000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + " kB"
	}
	return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + " MB"
}

// partIndex finds the attachment a reference names. All lookups are by map, so
// many references to many parts cost no more than reading them.
type partIndex struct {
	list []item.Attachment
	// Keys are tried as written and then with ASCII case folded.
	ids, locations, tails [2]map[string]int
	urls                  map[int]string
}

// maxSegments bounds the "/" tails of a location that are indexed.
const maxSegments = 32

func newParts(list []item.Attachment) *partIndex {
	p := &partIndex{list: list, urls: map[int]string{}}
	for k := range 2 {
		p.ids[k], p.locations[k], p.tails[k] = map[string]int{}, map[string]int{}, map[string]int{}
	}
	add := func(m *[2]map[string]int, key string, i int) {
		for k, key := range []string{key, asciiLower(key)} {
			if _, ok := m[k][key]; !ok {
				m[k][key] = i
			}
		}
	}
	for i, a := range list {
		if a.Content == nil {
			continue
		}
		if a.ContentID != "" {
			add(&p.ids, a.ContentID, i)
		}
		if l := a.ContentLocation; l != "" && len(l) <= maxURL {
			add(&p.locations, l, i)
			for n, at := 0, len(l); n < maxSegments; n++ {
				if at = strings.LastIndexByte(l[:at], '/'); at < 0 {
					break
				}
				if at+1 < len(l) {
					add(&p.tails, l[at+1:], i)
				}
			}
		}
	}
	return p
}

// find matches a content ID, or a location: equal, or one a "/" tail of the
// other (RFC 2557 section 5).
func (p *partIndex) find(r Reference) (int, bool) {
	if len(r.Value) > maxURL {
		return 0, false
	}
	for k, key := range []string{r.Value, asciiLower(r.Value)} {
		if r.ContentID {
			if i, ok := p.ids[k][key]; ok {
				return i, true
			}
			continue
		}
		if i, ok := p.locations[k][key]; ok {
			return i, true
		}
		if i, ok := p.tails[k][key]; ok {
			return i, true
		}
		for n, at := 0, 0; n < maxSegments; n++ {
			j := strings.IndexByte(key[at:], '/')
			if j < 0 {
				break
			}
			at += j + 1
			if i, ok := p.locations[k][key[at:]]; ok && at < len(key) {
				return i, true
			}
		}
	}
	return 0, false
}

// dataURL gives an image attachment as a data URL, when its bytes are a raster
// image and it fits the limits. The type comes from the bytes, never from what
// the message says.
// asked is the URL the caller's function gives for part i, which it is asked
// for once however often the part is referenced.
func (s *sanitizer) asked(p *partIndex, i int, a item.Attachment) (string, bool) {
	u, seen := p.urls[i]
	if !seen {
		if v, ok := s.returned(s.o.attachmentURL(a)); ok {
			u = v
		}
		p.urls[i] = u
	}
	return u, u != ""
}

func (s *sanitizer) dataURL(p *partIndex, i int) (string, bool, error) {
	u, seen := p.urls[i]
	if !seen {
		data, ok, err := readImage(p.list[i].Content, s.o.limits.MaxInlineImage)
		if err != nil {
			return "", false, err
		}
		if !ok {
			s.change(LimitReached, "inline image")
		} else if kind := imageType(data); kind != "" {
			u = "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)
		}
		p.urls[i] = u
	}
	if u == "" {
		return "", false, nil
	}
	size := base64.StdEncoding.DecodedLen(len(u)-strings.IndexByte(u, ',')-1) - strings.Count(u[len(u)-2:], "=")
	if size > s.o.limits.MaxInlineTotal-s.inline {
		s.change(LimitReached, "inline images")
		return "", false, nil
	}
	s.inline += size
	return u, true, nil
}

// readImage reads content of at most most bytes; ok is false when it is larger.
func readImage(c item.Content, most int) ([]byte, bool, error) {
	r, err := c.Open()
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, int64(min(most, 1<<40))+1))
	if err != nil {
		return nil, false, err
	}
	return data, len(data) <= most, nil
}

func imageType(b []byte) string {
	has := func(at int, s string) bool { return len(b) >= at+len(s) && string(b[at:at+len(s)]) == s }
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "image/gif"
	case has(0, "\xFF\xD8\xFF"):
		return "image/jpeg"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "image/webp"
	case has(0, "BM"):
		return "image/bmp"
	}
	return ""
}

// plain writes a text body as a sanitised one is written: in the message's box,
// one block for each line, quotations nested and web addresses linked.
func (s *sanitizer) plain(body Body) {
	text := body.Text
	if len(text) > s.o.limits.MaxInput {
		n := s.o.limits.MaxInput
		for n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
		s.limit("input")
	}
	text = strings.ToValidUTF8(text, "\uFFFD")
	s.body = []attr{{"style", "white-space:pre-wrap"}}
	depth := 0
	to := func(d int) {
		for ; depth < d; depth++ {
			s.out = append(s.out, `<blockquote style="margin:0 0 0 4px;padding:0 0 0 8px;border-left:2px solid #ccc">`...)
		}
		for ; depth > d; depth-- {
			s.out = append(s.out, "</blockquote>"...)
		}
	}
	line := func(text string) bool {
		if !s.count() {
			return false
		}
		if text == "" {
			s.out = append(s.out, "<div><br></div>"...)
			return true
		}
		start := len(s.out)
		s.out = append(s.out, "<div>"...)
		for _, seg := range findLinks(text, []string{"http://", "https://"}, false) {
			if len(s.out) > s.o.limits.MaxOutput {
				break
			}
			mark := len(s.out)
			if seg.link {
				if u, form := classify(seg.text); form == urlRemote {
					if target, ok := s.remote(u, KindLink, "text"); ok {
						s.out = appendAttr(append(s.out, "<a"...), "href", target)
						s.out = append(s.out, ` rel="noopener noreferrer"`...)
						if !s.o.sameWindow {
							s.out = append(s.out, ` target="_blank"`...)
						}
						s.out = append(appendText(append(s.out, '>'), showURL(seg.text)), "</a>"...)
						s.fits(mark)
						continue
					}
				}
			}
			s.out = appendText(s.out, seg.text)
			s.fits(mark)
		}
		if s.stop && len(s.out) == start+len("<div>") {
			s.out = s.out[:start]
		} else {
			s.out = append(s.out, "</div>"...)
		}
		return !s.stop
	}
	if body.Flowed {
		for _, p := range body.Paragraphs {
			to(min(p.QuoteDepth, maxQuoteDepth))
			if !line(p.Text) {
				break
			}
		}
	} else {
		for l := range lines(text) {
			if !line(l) {
				break
			}
		}
	}
	to(0)
	s.res.HTML = s.assemble()
}
