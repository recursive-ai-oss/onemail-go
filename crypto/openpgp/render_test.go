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
