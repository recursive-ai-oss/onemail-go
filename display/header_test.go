package display

import (
	"strings"
	"testing"
	"unicode/utf8"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/item"
)

// What the header block and the attachment list say comes from the sender:
// it cannot reorder, hide or pile up, and the end of a long address or file
// name is shown.
func TestHeaderText(t *testing.T) {
	long := strings.Repeat("a", 400)
	m := message(t, "Subject: z"+strings.Repeat("\u0301", 60)+"\r\n"+
		"From: \"\u05d0\u05d1\u05d2 12\" <"+long+"@end.example.org>\r\n"+
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\nx\r\n--b\r\n"+
		"Content-Disposition: attachment; filename*=utf-8''invoice.pdf"+strings.Repeat("%20", 400)+"%E2%80%AE.exe\r\n\r\nx\r\n--b--\r\n")
	v, err := Render(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"z" + strings.Repeat("\u0301", 4) + "<",
		"<bdi>\u05d0\u05d1\u05d2 12</bdi> &lt;<bdi>aaaa", "@end.example.org</bdi>&gt;",
		"<bdi>invoice.pdf .exe</bdi>",
		"overflow-wrap:anywhere",
	} {
		if !strings.Contains(v.HTML, want) {
			t.Errorf("no %q in %s", want, v.HTML)
		}
	}
	if got := clipMiddle(long+".exe", 100); len([]rune(got)) != 101 || !strings.HasSuffix(got, "a.exe") {
		t.Errorf("clipMiddle: %q", got)
	}
}

// The body's range holds what the message's body made and nothing else.
func TestBodyRange(t *testing.T) {
	opts := []Option{WithStatusBanner(banner("<p>BANNER</p>")), WithCard(banner("<p>CARD</p>"))}
	const head = "Subject: SUBJECT\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n"
	const tail = "\r\n--b\r\nContent-Disposition: attachment; filename=list.pdf\r\n\r\nx\r\n--b--\r\n"
	for _, body := range []string{"Content-Type: text/html\r\n\r\n<style>p{color:red}</style><p>BODY</p>", "\r\nBODY", ""} {
		raw := head + body + tail
		if body == "" {
			raw = "Subject: SUBJECT\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=list.pdf\r\n\r\nx"
		}
		v, err := Render(message(t, raw), opts...)
		if err != nil {
			t.Fatal(err)
		}
		part := v.HTML[v.BodyStart:v.BodyEnd]
		rest := v.HTML[:v.BodyStart] + v.HTML[v.BodyEnd:]
		if strings.Contains(part, "BODY") != (body != "") || (part == "") != (body == "") || strings.Contains(rest, ">BODY") {
			t.Errorf("%q: body %q", body, part)
		}
		for _, ours := range []string{"SUBJECT", "BANNER", "CARD", "list.pdf"} {
			if strings.Contains(part, ours) || !strings.Contains(rest, ours) {
				t.Errorf("%q: %s is on the wrong side of %d:%d", body, ours, v.BodyStart, v.BodyEnd)
			}
		}
	}
}

func banner(s string) func(item.Item) string { return func(item.Item) string { return s } }

// Text is made safe before it is cut, so what is taken out, or what shows
// nothing, cannot push the domain of an address past the cut.
func TestLongAddressKeepsDomain(t *testing.T) {
	for name, pad := range map[string][2]string{
		"marks":   {"\u0301", "\u0301"},
		"spaces":  {" ", "\u0301"},
		"joiners": {"\u00e9", "\u200d"},
		"tags":    {"\U0001f3f4", "\U000e0061"},
		"long":    {"a", ".example"},
	} {
		address := `"ceo@bank.example` + strings.Repeat(pad[0], 300) + `"@evil.test` + strings.Repeat(pad[1], 40)
		it := addressed{Item: message(t, "Subject: s\r\n\r\n"), from: address}
		v, err := Render(it)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(v.HTML, "@evil.test") {
			t.Errorf("%s: the domain is gone: %s", name, v.HTML)
		}
		c := &Card{}
		o := newCardOptions(nil)
		if got := c.address(address, &o); !strings.Contains(got, "@evil.test") || utf8.RuneCountInString(got) > o.maxField+2 {
			t.Errorf("%s: card address %q", name, got)
		}
	}
}

// addressed is a message with a sender or an attachment type that no mail
// parser would give.
type addressed struct {
	item.Item
	from, contentType string
}

func (a addressed) From() []item.Address { return []item.Address{{Addr: a.from}} }

func (a addressed) Attachments() ([]item.Attachment, error) {
	if a.contentType == "" {
		return nil, nil
	}
	return []item.Attachment{{FileName: "a", ContentType: a.contentType}}, nil
}

// The subject and a content type cannot reorder what stands beside them.
func TestSubjectAndTypeIsolated(t *testing.T) {
	v, err := Render(addressed{Item: message(t, "Subject: =?utf-8?B?16nXnNeV150gMQ==?=\r\n\r\n"), contentType: "x/\u05d0\u05d1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<div class="omx-subject"><bdi>` + "\u05e9\u05dc\u05d5\u05dd 1</bdi></div>",
		"<bdi>x/\u05d0\u05d1</bdi></span>",
	} {
		if !strings.Contains(v.HTML, want) {
			t.Errorf("no %q in %s", want, v.HTML)
		}
	}
}

// The names and addresses of a calendar card are isolated as those of the
// header block are.
func TestCardNamesIsolated(t *testing.T) {
	long := strings.Repeat("a", 400)
	event := func(method, organizer, attendee string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:" + method + "\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:\u05d3\u05d9\u05d5\u05df 2\r\n" +
			"ORGANIZER;CN=\u05d0\u05d1 1:mailto:" + organizer + "\r\nATTENDEE;PARTSTAT=ACCEPTED;CN=\u05d2\u05d3 3:mailto:" + attendee +
			"\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	c, err := calendar.Parse([]byte(event("REPLY", long+"@end.example.org", long+"@other.example.org")))
	if err != nil {
		t.Fatal(err)
	}
	html := CalendarCards(c)[0].HTML(false)
	for _, want := range []string{
		"<strong><bdi>\u05d3\u05d9\u05d5\u05df 2</bdi></strong>",
		"<strong><bdi>\u05d2\u05d3 3</bdi> accepted</strong>",
		"<bdi>\u05d0\u05d1 1</bdi> (<bdi>aaaa",
		"@end.example.org</bdi>)</div>",
		"<li><bdi>\u05d2\u05d3 3</bdi> (<bdi>aaaa",
		"@other.example.org</bdi>): required, accepted</li>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in %s", want, html)
		}
	}
}
