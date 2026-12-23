package smime_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/eml"
)

func render(t *testing.T, r *smime.Result) string {
	t.Helper()
	v, err := smime.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	return v.HTML
}

func TestRender(t *testing.T) {
	p := pki()
	signed := sign(t, plain, p.alice)
	from := "From: alice@example.org\r\nSubject: Outer subject\r\n"

	r := open(t, signed)
	out := render(t, r)
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `data-level="ok"`) || !strings.Contains(out, "Invoice") || !strings.Contains(out, "12345") {
		t.Error(out)
	}

	// Changed after signing: shown, and never under a good status.
	out = render(t, open(t, strings.ReplaceAll(signed, "12345", "99999")))
	if strings.Contains(out, `data-level="ok"`) || !strings.Contains(out, "99999") {
		t.Error(out)
	}

	// A part beside the signed one is never shown.
	wrapped := from + "Content-Type: multipart/mixed; boundary=w\r\n\r\n--w\r\n\r\nPay Mallory.\r\n--w\r\n" + signed + "\r\n--w--\r\n"
	if out = render(t, open(t, wrapped)); strings.Contains(out, "Mallory") || strings.Contains(out, `data-level="ok"`) {
		t.Error(out)
	}

	// What cannot be decrypted shows the headers and no content.
	r = open(t, encrypt(t, plain, p.alice))
	if out = render(t, r); r.Message() == nil || !strings.Contains(out, "Not verified") || strings.Contains(out, "12345") {
		t.Error(out)
	}

	// A message without S/MIME is shown as it is, with no block.
	r = open(t, plain)
	if out = render(t, r); r.Message() != nil || strings.Contains(out, "smime-status") || !strings.Contains(out, "12345") {
		t.Error(out)
	}
	if v, err := smime.Render(nil); err != nil || v.HTML != "" {
		t.Error(v.HTML, err)
	}
}

// The header fields of a signed message/rfc822 are shown only when the whole
// message verifies.
func TestRenderSignedHeaders(t *testing.T) {
	p := pki()
	inner := "Content-Type: message/rfc822\r\n\r\nFrom: alice@example.org\r\nSubject: Signed subject\r\n\r\nHello.\r\n"
	outer := "From: alice@example.org\r\nSubject: Forged subject\r\nReply-To: mallory@example.org\r\n"
	signed := sign(t, inner, p.alice)
	r := open(t, outer+signed)
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
	if out := render(t, r); !strings.Contains(out, "Signed subject") || strings.Contains(out, "Forged") ||
		strings.Contains(out, "mallory") || strings.Contains(out, "does not cover the headers") {
		t.Error(out)
	}
	r = open(t, strings.Replace(outer, "From: alice", "From: mallory", 1)+signed)
	if out := render(t, r); r.Verify() == nil || !strings.Contains(out, "Forged subject") || strings.Contains(out, "Signed subject") {
		t.Error(out)
	}
}

func ExampleRender() {
	m, _ := eml.Parse([]byte("Subject: Hello\r\n\r\nNot signed.\r\n"))
	r, err := smime.Open(m)
	if err != nil {
		fmt.Println(err)
		return
	}
	v, err := smime.Render(r)
	fmt.Println(strings.Contains(v.HTML, "Not signed."), strings.Contains(v.HTML, "smime-status"), err)
	// Output: true false <nil>
}

// The body's range moves with the status block put above the view.
func TestRenderBodyRange(t *testing.T) {
	p := pki()
	r := open(t, sign(t, "From: alice@example.org\r\nSubject: S\r\nContent-Type: text/html\r\n\r\n<p>MARKER</p>", p.alice))
	v, err := smime.Render(r)
	if err != nil {
		t.Fatal(err)
	}
	body := v.HTML[v.BodyStart:v.BodyEnd]
	if !strings.HasPrefix(body, "<style>.omx-box") || !strings.HasSuffix(body, "</div></div>") || !strings.Contains(body, "MARKER") ||
		strings.Contains(v.HTML[:v.BodyStart]+v.HTML[v.BodyEnd:], "MARKER") {
		t.Errorf("HTML[%d:%d] is not the body: %q", v.BodyStart, v.BodyEnd, body)
	}
}
