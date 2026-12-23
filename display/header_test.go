package display

import (
	"strings"
	"testing"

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
