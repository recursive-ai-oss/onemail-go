package openpgp_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

func TestRender(t *testing.T) {
	p := cast(t)
	render := func(m *eml.Message) (*openpgp.Result, string) {
		r := p.open(t, m)
		v, err := openpgp.Render(r)
		if err != nil {
			t.Fatal(err)
		}
		return r, v.HTML
	}
	message := parse(t, plain("alice@example.org", "The secret word."))
	signed := text(t, sign(t, p.alice, message))
	r, out := render(parse(t, signed))
	if r.Verify() != nil || !strings.Contains(out, `data-level="ok"`) || !strings.Contains(out, "secret word") {
		t.Error(r.Verify(), out)
	}
	_, out = render(parse(t, strings.Replace(signed, "secret word", "other word", 1)))
	if strings.Contains(out, `data-level="ok"`) || !strings.Contains(out, "other word") {
		t.Error(out)
	}
	r, out = render(message)
	if r.IsOpenPGP() || strings.Contains(out, "openpgp-status") || !strings.Contains(out, "secret word") {
		t.Error(out)
	}
}

func ExampleRender() {
	m, _ := eml.Parse([]byte("Subject: Hello\r\n\r\nNot signed.\r\n"))
	r, err := openpgp.Open(m)
	if err != nil {
		fmt.Println(err)
		return
	}
	v, err := openpgp.Render(r)
	fmt.Println(strings.Contains(v.HTML, "Not signed."), strings.Contains(v.HTML, "openpgp-status"), err)
	// Output: true false <nil>
}

// The body's range moves with the status block put above the view.
func TestRenderBodyRange(t *testing.T) {
	p := cast(t)
	signed := text(t, sign(t, p.alice, parse(t, plain("alice@example.org", "MARKER"))))
	v, err := openpgp.Render(p.open(t, parse(t, signed)))
	if err != nil {
		t.Fatal(err)
	}
	body := v.HTML[v.BodyStart:v.BodyEnd]
	if !strings.HasPrefix(body, "<style>.omx-box") || !strings.HasSuffix(body, "</div></div>") || !strings.Contains(body, "MARKER") ||
		strings.Contains(v.HTML[:v.BodyStart]+v.HTML[v.BodyEnd:], "MARKER") {
		t.Errorf("HTML[%d:%d] is not the body: %q", v.BodyStart, v.BodyEnd, body)
	}
}
