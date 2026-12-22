package display

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/rtf"
)

func message(t *testing.T, raw string) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Past the total limit the images that fit are shown and the text stays.
func TestRenderInlineLimit(t *testing.T) {
	part := func(id string) string {
		return "--b\r\nContent-Type: image/gif; name=" + id + ".gif\r\nContent-ID: <" + id + ">\r\n\r\nGIF89a0123\r\n"
	}
	m := message(t, "Subject: <b>&\u202e\r\nContent-Type: multipart/related; boundary=b\r\n\r\n--b\r\n"+
		"Content-Type: text/html\r\n\r\n<p>words</p><img src=cid:a><img src=cid:b>\r\n"+part("a")+part("b")+"--b--\r\n")
	v, err := Render(m, WithLimits(Limits{MaxInlineTotal: 15}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<p>words</p>", "data:image/gif;base64,", "b.gif", "&lt;b&gt;&amp; "} {
		if !strings.Contains(v.HTML, want) {
			t.Errorf("no %q in %s", want, v.HTML)
		}
	}
	if strings.Contains(v.HTML, "a.gif") || len(v.Resolved) != 1 || len(v.Unresolved) != 1 {
		t.Errorf("resolved %q, unresolved %q", v.Resolved, v.Unresolved)
	}
}

type richText struct {
	*eml.Message
	data []byte
}

func (r richText) TextBody() (*item.Body, error) { return nil, nil }
func (r richText) HTMLBody() (*item.Body, error) { return nil, nil }
func (r richText) RTFBody() (*item.Body, error) {
	return &item.Body{ContentType: "application/rtf", Content: item.Bytes(r.data)}, nil
}

func TestRenderRTF(t *testing.T) {
	m := message(t, "Subject: s\r\n\r\n")
	for name, data := range map[string][]byte{
		"wrapped HTML": rtf.EncapsulateHTML(`<html><body><p onclick="x()">words</p></body></html>`),
		"wrapped text": rtf.EncapsulateText("words"),
		"rich text":    []byte(`{\rtf1\ansi words\par}`),
	} {
		v, err := Render(richText{m, data}, WithoutHeader())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(v.HTML, "words") || strings.Contains(v.HTML, "onclick") {
			t.Errorf("%s: %s", name, v.HTML)
		}
	}
}

func TestEmptyHTMLGivesWayToText(t *testing.T) {
	m := message(t, "Content-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nwords\r\n"+
		"--b\r\nContent-Type: text/html\r\n\r\n<html><body> <div>&nbsp;</div> </body></html>\r\n--b--\r\n")
	if b, err := BestBody(m); err != nil || b.Kind != TextBody {
		t.Errorf("%v %v", b.Kind, err)
	}
}
