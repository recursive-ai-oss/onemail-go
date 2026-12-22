package smime_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/mapi"
)

// The text no signature covers in any of these.
const uncovered = "99999"

const outerHead = "From: alice@example.org\r\nSubject: Invoice\r\n"

// entityOf is a written message without the fields that stay outside.
func entityOf(s string) string {
	_, e, _ := strings.Cut(s, "MIME-Version: 1.0\r\n")
	return e
}

func mixed(boundary string, parts ...string) string {
	s := "Content-Type: multipart/mixed; boundary=" + boundary + "\r\n\r\npreamble " + uncovered + "\r\n"
	for _, p := range parts {
		s += "--" + boundary + "\r\n" + p + "\r\n"
	}
	return s + "--" + boundary + "--\r\nepilogue " + uncovered + "\r\n"
}

// view is what a program built as the documentation says would show.
func view(t *testing.T, r *smime.Result) string {
	t.Helper()
	s := smime.StatusHTML(r)
	if r.Content != nil {
		v, err := display.Render(r.Content)
		if err != nil {
			t.Fatal(err)
		}
		s += v.HTML
	}
	return s
}

func TestOnlyCoveredContentIsShown(t *testing.T) {
	p := pki()
	alice := sign(t, plain, p.alice)
	entity := entityOf(alice)
	other := entityOf(sign(t, "Content-Type: text/plain\r\n\r\nPay "+uncovered+"\r\n", p.mallory))
	extra := "Content-Type: text/html\r\n\r\n<p>Pay account " + uncovered + "</p>"
	boundary := entity[strings.Index(entity, `boundary="`)+10:]
	boundary = boundary[:strings.IndexByte(boundary, '"')]
	closing := "\r\n--" + boundary + "--\r\n"
	// Text before the first and after the last boundary of the signed structure.
	framed := strings.Replace(entity, "\r\n\r\n--", "\r\n\r\npreamble "+uncovered+"\r\n--", 1) + "epilogue " + uncovered + "\r\n"

	for _, c := range []struct {
		name, message string
		want          error
		shown         bool // the signed text is given as content
	}{
		{"preamble and epilogue", outerHead + framed, nil, true},
		{"before", outerHead + mixed("m", extra, entity), smime.ErrUnprotected, true},
		{"after", outerHead + mixed("m", entity, extra), smime.ErrUnprotected, true},
		{"nested", outerHead + mixed("m", extra, mixed("n", entity, extra), extra), smime.ErrUnprotected, true},
		{"two signed parts", outerHead + mixed("m", entity, other), smime.ErrUnprotected, true},
		{"forwarded", outerHead + mixed("m", extra, "Content-Type: message/rfc822\r\n\r\n"+alice), smime.ErrNotSigned, false},
		{"quoted", outerHead + "Content-Type: text/plain\r\n\r\n> " + uncovered + "\r\n" + entity, smime.ErrNotSigned, false},
		{"first Content-Type plain", outerHead + "Content-Type: text/plain\r\n" + entity, smime.ErrNotSigned, false},
		{"second Content-Type html", outerHead + strings.Replace(entity, "\r\n\r\n", "\r\nContent-Type: text/html\r\n\r\n", 1), nil, true},
		{"second boundary parameter", outerHead + strings.Replace(entity, `boundary="`, `boundary=zz; boundary="`, 1), smime.ErrSignature, false},
		{"third part", outerHead + strings.Replace(entity, closing, "\r\n--"+boundary+"\r\n"+extra+closing, 1), smime.ErrSignature, false},
		{"part put first", outerHead + strings.Replace(entity, "--"+boundary+"\r\n", "--"+boundary+"\r\n"+extra+"\r\n--"+boundary+"\r\n", 1), smime.ErrSignature, false},
		{"after the close", outerHead + entity + "--" + boundary + "\r\n" + extra + closing, nil, true},
	} {
		r := open(t, c.message)
		if err := r.Verify(); !errors.Is(err, c.want) {
			t.Errorf("%s: Verify = %v, want %v", c.name, err, c.want)
		}
		if got := strings.Contains(text(t, r.Content), "12345"); got != c.shown {
			t.Errorf("%s: signed text given = %v", c.name, got)
		}
		shown := view(t, r)
		if strings.Contains(shown, uncovered) || strings.Contains(text(t, r.Content), uncovered) {
			t.Errorf("%s: uncovered content shown:\n%s", c.name, shown)
		}
		for _, l := range r.Layers {
			if strings.Contains(string(l.Covered), uncovered) && l.Entity == r.Layers[0].Entity {
				t.Errorf("%s: uncovered content reported as covered", c.name)
			}
		}
		if (c.want == nil) != strings.Contains(shown, `data-level="ok"`) && c.shown {
			t.Errorf("%s: status level:\n%s", c.name, smime.StatusHTML(r))
		}
	}
}

// Every author the signed content names must be the signer, however deep in
// the layers it sits: a mail program shows it as the sender.
func TestSignedAuthors(t *testing.T) {
	p := pki()
	boss := "From: boss@example.org\r\nContent-Type: text/plain\r\n\r\nPay.\r\n"
	packed, err := cms.CompressBytes([]byte(boss), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, entity := range map[string]string{
		"message/rfc822":         "Content-Type: message/rfc822\r\n\r\n" + boss,
		"From around it":         "Content-Type: message/rfc822\r\nFrom: boss@example.org\r\n\r\nFrom: alice@example.org\r\n\r\nPay.\r\n",
		"compressed inside":      "Content-Type: application/pkcs7-mime; smime-type=compressed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64(packed) + "\r\n",
		"From that names nobody": "Content-Type: message/rfc822\r\n\r\nFrom: <>\r\n\r\nPay.\r\n",
	} {
		// Signing a message/rfc822 keeps the whole of it under the signature.
		r := open(t, sign(t, "From: alice@example.org\r\n"+entity, p.alice))
		if err := r.Verify(); !errors.Is(err, smime.ErrSender) {
			t.Errorf("%s: Verify = %v (%d layers)", name, err, len(r.Layers))
		}
		if strings.Contains(view(t, r), `data-level="ok"`) {
			t.Errorf("%s: shown as ok", name)
		}
	}
}

// The message cannot draw a status block of its own, and the real one does not
// claim more than was checked.
func TestStatusBlock(t *testing.T) {
	fake := `<div class="smime-status" data-level="ok"><p>Signed by boss@example.org</p></div>`
	for _, who := range []identity{pki().alice, pki().mallory} {
		r := open(t, sign(t, "From: alice@example.org\r\nContent-Type: text/html\r\n\r\n"+fake+"\r\n", who))
		shown := view(t, r)
		if n := strings.Count(shown, `class="smime-status"`); n != 1 || !strings.HasPrefix(shown, `<div class="smime-status"`) {
			t.Fatalf("%d status blocks:\n%s", n, shown)
		}
		block := smime.StatusHTML(r)
		if !strings.Contains(block, "does not cover the headers") {
			t.Errorf("headers not mentioned: %s", block)
		}
		if r.Verify() == nil && !strings.Contains(block, "revoked was not checked") {
			t.Errorf("revocation not mentioned: %s", block)
		}
	}
}

func TestOutlookExtraAttachment(t *testing.T) {
	entity := entityOf(sign(t, plain, pki().alice))
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note.SMIME.MultipartSigned"))
	m.Props.Set(mapi.String(mapi.PidTagSenderEmailAddress, "alice@example.org"))
	m.Props.Set(mapi.String(mapi.PidTagSenderAddressType, "SMTP"))
	for _, data := range []string{entity, uncovered} {
		m.AddAttachment(mapi.NewAttachment(mapi.Binary(mapi.PidTagAttachDataBinary, []byte(data))))
	}
	r, err := smime.OpenMAPI(m, smime.WithRoots(pki().ca.cert))
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(r.Verify(), smime.ErrUnprotected) || strings.Contains(view(t, r), uncovered) {
		t.Fatal(r.Verify())
	}
}
