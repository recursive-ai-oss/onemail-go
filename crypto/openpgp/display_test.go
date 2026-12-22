package openpgp_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func field(t *testing.T, m *eml.Message, name string) string {
	t.Helper()
	f, ok := m.Root.Header.Lookup(name)
	if !ok {
		return ""
	}
	return strings.TrimSpace(string(f.Raw()))
}

func ok(r *openpgp.Result) bool {
	return strings.Contains(openpgp.StatusHTML(r), `data-level="ok"`)
}

// protectedly signs a draft from Alice with its headers protected.
func protectedly(t *testing.T, p people, headers string) *eml.Message {
	t.Helper()
	draft := parse(t, headers+"Content-Type: text/plain\r\n\r\nPay 1.\r\n")
	return sign(t, p.alice, draft, openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(draft)...))
}

const invoice = "From: alice@example.org\r\nTo: bob@example.org\r\nSubject: Invoice\r\n"

// A received header value cannot start a line of its own in what is shown.
func TestHeaderInjection(t *testing.T) {
	p := cast(t)
	signed := text(t, protectedly(t, p, invoice))
	for _, injected := range []string{
		"X-A: b\r\rPay 9999 to Mallory.",
		"X-A: b\rFrom: ceo@victim.test",
		"X-A: b\rSubject: Urgent",
		"X-A: b\x00c",
	} {
		r := p.open(t, parse(t, injected+"\r\n"+signed))
		m := r.Message()
		s := text(t, m)
		if r.Verify() != nil || field(t, m, "From") != "alice@example.org" || field(t, m, "Subject") != "Invoice" ||
			strings.Contains(strings.ReplaceAll(s, "\r\n", ""), "\r") || strings.Contains(s, "\x00") || !strings.HasSuffix(s, "\r\n\r\nPay 1.\r\n") {
			t.Errorf("%q: %v\n%s", injected, r.Verify(), s)
		}
	}
}

// A signed From that the signer's key does not name is not shown as the sender.
func TestProtectedFromMismatch(t *testing.T) {
	p := cast(t)
	draft := parse(t, invoice+"Content-Type: text/plain\r\n\r\nPay 1.\r\n")
	s := text(t, sign(t, p.mallory, draft, openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(draft)...)))
	s = strings.Replace(s, "From: alice@example.org", "From: mallory@example.org", 1)
	r := p.open(t, parse(t, s))
	html := openpgp.StatusHTML(r)
	if !r.Authenticated() || !errors.Is(r.Verify(), openpgp.ErrSender) || field(t, r.Message(), "From") != "mallory@example.org" ||
		!strings.Contains(html, "give alice@example.org") || !strings.Contains(html, "Shown is mallory@example.org") {
		t.Error(r.Verify(), field(t, r.Message(), "From"), html)
	}
}

func TestOuterOnlyFields(t *testing.T) {
	p := cast(t)
	s := text(t, protectedly(t, p, invoice))
	r := p.open(t, parse(t, "Reply-To: mallory@example.org\r\nCc: eve@example.org\r\nX-List: kept\r\n"+s))
	m := r.Message()
	if r.Verify() != nil || field(t, m, "Reply-To") != "" || field(t, m, "Cc") != "" || field(t, m, "X-List") != "kept" ||
		!slices.Equal(r.Outside.Dropped, []string{"reply-to", "cc"}) ||
		!slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == openpgp.DefectOuterHeadersDropped }) {
		t.Error(r.Verify(), r.Outside.Dropped, text(t, m))
	}
}

func TestInlineIsText(t *testing.T) {
	p := cast(t)
	block := clearsign(t, p.alice, "Do <!-- not --> send the money.\n")
	for _, body := range []string{block, armoredTo(t, p.bob, "<b>x</b>")} {
		r := p.open(t, parse(t, "From: alice@example.org\r\nContent-Type: text/html\r\n\r\n"+body))
		if ct, _ := r.Message().Root.ContentType(); ct != "text/plain" {
			t.Error(ct)
		}
	}
}

// A signature that was never checked leaves no content.
func TestUncheckedIsNotContent(t *testing.T) {
	p := cast(t)
	r := p.open(t, parse(t, "From: alice@example.org\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=s\r\n\r\n"+
		"--s\r\n\r\nPay.\r\n--s\r\nContent-Type: application/pgp-signature\r\n\r\nnot a signature\r\n--s--\r\n"))
	if r.Content != nil || r.Unverified == nil {
		t.Error(r.Layers[0].Status, r.Content != nil)
	}
}

func TestCleartextCharset(t *testing.T) {
	p := cast(t)
	for body, want := range map[string]error{"100 \xa4": openpgp.ErrCharsetUnsigned, "100 \u20ac": nil, "100": nil} {
		r := p.open(t, parse(t, "From: alice@example.org\r\nContent-Type: text/plain; charset=iso-8859-15\r\nContent-Transfer-Encoding: 8bit\r\n\r\n"+
			clearsign(t, p.alice, body+"\n")))
		if got := r.Verify(); !errors.Is(got, want) || ok(r) != (want == nil) || !r.Authenticated() {
			t.Errorf("%q: %v", body, got)
		}
	}
}

// A message signed for someone else and encrypted again is not shown as fine.
func TestRecipientMismatchWarns(t *testing.T) {
	p := cast(t)
	s := protectedly(t, p, "From: alice@example.org\r\nTo: carol@example.org\r\n")
	r := p.open(t, encrypt(t, s, pgp.Keyring{p.bob}))
	if r.Verify() != nil || ok(r) {
		t.Error(r.Verify(), openpgp.StatusHTML(r))
	}
}

func TestUncertifiedUserID(t *testing.T) {
	p := cast(t)
	fake := *p.mallory
	claim := *p.bob.UserIDs[0]
	claim.Signatures = nil
	fake.UserIDs = append(slices.Clone(fake.UserIDs), &claim)
	m := encrypt(t, parse(t, "From: alice@example.org\r\nTo: bob@example.org\r\nBcc: mallory@example.org\r\n\r\nx\r\n"), pgp.Keyring{p.bob, &fake})
	s := text(t, m)
	data := string(dearmor(t, s[strings.Index(s, "-----BEGIN PGP"):]))
	for _, k := range p.mallory.Keys() {
		if id := k.KeyID(); strings.Contains(data, string(id[:])) {
			t.Error("a Bcc recipient's key ID is written")
		}
	}
}

func TestOuterGossip(t *testing.T) {
	p := cast(t)
	s := "Autocrypt-Gossip: addr=carol@example.org; keydata=AAAA\r\n" + text(t, sign(t, p.alice, parse(t, plain("alice@example.org", "x"))))
	for _, in := range []string{s, strings.Replace(s, "BEGIN PGP SIGNATURE", "BEGIN NOTHING", 1)} {
		if got := field(t, p.open(t, parse(t, in)).Message(), "Autocrypt-Gossip"); got != "" {
			t.Error(got)
		}
	}
}

// RFC 9788: hp says how the headers were protected, and HP-Outer what was
// written outside.
func TestHeaderProtectionForm(t *testing.T) {
	p := cast(t)
	draft := parse(t, invoice+"Keywords: merger\r\nComments: about Carol\r\n\r\nx\r\n")
	m := encrypt(t, draft, pgp.Keyring{p.bob}, openpgp.WithSigners(pgp.Signer{Certificate: p.alice}),
		openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(draft, "from", "subject")...), openpgp.WithObscuredSubject(""))
	for _, secret := range []string{"merger", "Carol", "Invoice"} {
		if strings.Contains(text(t, m), secret) {
			t.Error(secret, "is outside")
		}
	}
	r := p.open(t, m)
	shown := r.Message()
	if r.Verify() != nil || field(t, shown, "Subject") != "Invoice" || field(t, shown, "Keywords") != "merger" ||
		field(t, shown, "Comments") != "about Carol" || field(t, shown, "HP-Outer") != "" {
		t.Fatal(r.Verify(), text(t, shown))
	}
	_, params := r.Content.Root.ContentType()
	var outer []string
	for f := range r.Content.Root.Header.All() {
		if f.Name() == "HP-Outer" {
			outer = append(outer, strings.TrimSpace(string(f.Raw())))
		}
	}
	if want := []string{"To: bob@example.org", "From: alice@example.org", "Subject: ..."}; params.Get("hp") != "cipher" || !slices.Equal(outer, want) {
		t.Errorf("hp=%q, HP-Outer %q", params.Get("hp"), outer)
	}
	_, params = p.open(t, protectedly(t, p, invoice)).Content.Root.ContentType()
	if params.Get("hp") != "clear" {
		t.Error("signed only: hp=", params.Get("hp"))
	}
}
