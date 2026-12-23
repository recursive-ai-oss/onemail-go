package openpgp_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/gnupg"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

func newKey(t testing.TB, ids ...string) *pgp.Certificate {
	t.Helper()
	c, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type people struct{ alice, bob, mallory *pgp.Certificate }

func cast(t testing.TB) people {
	return people{
		newKey(t, "Alice <alice@example.org>"),
		newKey(t, "Bob <bob@example.org>"),
		newKey(t, "Mallory <mallory@example.org>"),
	}
}

func (p people) open(t testing.TB, m *eml.Message, opts ...openpgp.OpenOption) *openpgp.Result {
	t.Helper()
	opts = append([]openpgp.OpenOption{openpgp.WithCertificates(p.alice, p.mallory), openpgp.WithSecretKeys(pgp.Keyring{p.bob}, nil)}, opts...)
	r, err := openpgp.Open(m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func parse(t testing.TB, s string) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func text(t testing.TB, m *eml.Message) string {
	t.Helper()
	if m == nil {
		return ""
	}
	var b bytes.Buffer
	if _, err := m.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// reread parses a message again from its bytes, as a recipient does.
func reread(t testing.TB, m *eml.Message) *eml.Message { return parse(t, text(t, m)) }

func plain(from, body string) string {
	return "From: " + from + "\r\nTo: bob@example.org\r\nSubject: Invoice\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body
}

func clearsign(t testing.TB, c *pgp.Certificate, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := pgp.SignCleartext(&b, strings.NewReader(s), []pgp.Signer{{Certificate: c}}, nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func armoredTo(t testing.TB, to *pgp.Certificate, s string) string {
	t.Helper()
	data, err := pgp.EncryptBytes([]byte(s), pgp.Keyring{to}, &pgp.EncryptOptions{Armor: true})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func sign(t testing.TB, c *pgp.Certificate, m *eml.Message, opts ...openpgp.WriteOption) *eml.Message {
	t.Helper()
	out, err := openpgp.Sign(m, []pgp.Signer{{Certificate: c}}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return reread(t, out)
}

func encrypt(t testing.TB, m *eml.Message, to pgp.Keyring, opts ...openpgp.WriteOption) *eml.Message {
	t.Helper()
	out, err := openpgp.Encrypt(m, to, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return reread(t, out)
}

func TestRoundTrip(t *testing.T) {
	p := cast(t)
	body := "Caf\u00e9   \r\nFrom here\r\n-----BEGIN PGP MESSAGE-----\r\n"
	draft := parse(t, plain("alice@example.org", body))
	signed := sign(t, p.alice, draft)
	signers := openpgp.WithSigners(pgp.Signer{Certificate: p.alice})
	for name, m := range map[string]*eml.Message{
		"signed":            signed,
		"combined":          encrypt(t, draft, pgp.Keyring{p.bob}, signers),
		"sign then encrypt": encrypt(t, signed, pgp.Keyring{p.bob}),
		"version 1":         encrypt(t, signed, pgp.Keyring{p.bob}, openpgp.WithVersion1Data()),
	} {
		r := p.open(t, m)
		if err := r.Verify(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, err := r.Message().TextBody(); err != nil || got == nil {
			t.Fatalf("%s: no text: %v", name, err)
		} else if rc, err := got.Content.Open(); err != nil {
			t.Fatal(err)
		} else if b, _ := io.ReadAll(rc); string(b) != body {
			t.Errorf("%s: body %q, want %q", name, b, body)
		}
	}
}

// What is shown as signed is what the signature covers: a block quoted,
// repeated or placed beside other words never takes its place, and nothing
// beside it is shown.
func TestShownIsSigned(t *testing.T) {
	p := cast(t)
	signedBlock := clearsign(t, p.alice, "OLD pay 99999\n")
	encrypted := armoredTo(t, p.bob, "Content-Type: text/plain\r\n\r\nOLD pay 99999\r\n")
	quote := func(s string) string {
		return "> " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n> ") + "\n"
	}
	answer := "NEW pay nothing\n"
	signedPart := func(body string) *eml.Message { return sign(t, p.alice, parse(t, plain("alice@example.org", body))) }
	part := func(m *eml.Message) string {
		s := text(t, m)
		return s[strings.Index(s, "Content-Type: multipart/signed"):]
	}
	mixed := func(parts ...string) string {
		s := "From: alice@example.org\r\nContent-Type: multipart/mixed; boundary=out\r\n\r\n"
		for _, p := range parts {
			s += "--out\r\n" + p + "\r\n"
		}
		return s + "--out--\r\n"
	}
	beside := "Content-Type: text/plain\r\n\r\nUNSIGNED words"
	inner := part(signedPart(answer))

	type want struct {
		err    error
		has    string
		layers int
	}
	for name, c := range map[string]struct {
		m *eml.Message
		want
	}{
		"signed quoting a signed block":        {parse(t, plain("alice@example.org", clearsign(t, p.alice, answer+signedBlock))), want{nil, "NEW", 1}},
		"signed quoting an encrypted block":    {parse(t, plain("alice@example.org", clearsign(t, p.alice, answer+encrypted))), want{nil, "NEW", 1}},
		"signed quoting a prefixed block":      {parse(t, plain("alice@example.org", clearsign(t, p.alice, answer+quote(signedBlock)))), want{nil, "NEW", 1}},
		"PGP/MIME quoting a signed block":      {signedPart(answer + signedBlock), want{nil, "NEW", 1}},
		"PGP/MIME quoting an encrypted block":  {signedPart(encrypted + answer), want{nil, "NEW", 1}},
		"encrypted quoting a block":            {encrypt(t, parse(t, plain("alice@example.org", signedBlock+answer)), pgp.Keyring{p.bob}, openpgp.WithSigners(pgp.Signer{Certificate: p.alice})), want{nil, "NEW", 1}},
		"reply quoting a block":                {parse(t, plain("alice@example.org", "UNSIGNED words\n"+quote(signedBlock))), want{openpgp.ErrNotSigned, "UNSIGNED", 0}},
		"words after a quoted block":           {parse(t, plain("alice@example.org", quote(signedBlock)+"UNSIGNED words\n")), want{openpgp.ErrNotSigned, "UNSIGNED", 0}},
		"words before a block":                 {parse(t, plain("alice@example.org", "UNSIGNED words\n"+signedBlock)), want{openpgp.ErrUnprotected, "OLD", 1}},
		"words after a block":                  {parse(t, plain("alice@example.org", signedBlock+"UNSIGNED words\n")), want{openpgp.ErrUnprotected, "OLD", 1}},
		"a second block":                       {parse(t, plain("alice@example.org", signedBlock+clearsign(t, p.alice, answer))), want{openpgp.ErrUnprotected, "OLD", 1}},
		"signed part beside text":              {parse(t, mixed(beside, inner)), want{openpgp.ErrUnprotected, "NEW", 1}},
		"text beside signed part":              {parse(t, mixed(inner, beside)), want{openpgp.ErrUnprotected, "NEW", 1}},
		"inline beside text":                   {parse(t, mixed("Content-Type: text/plain\r\n\r\n"+signedBlock, beside)), want{openpgp.ErrUnprotected, "OLD", 1}},
		"two signed parts":                     {parse(t, mixed(inner, part(signedPart("OLD other\n")))), want{openpgp.ErrUnprotected, "NEW", 1}},
		"attached message":                     {parse(t, mixed(beside, "Content-Type: message/rfc822\r\n\r\nFrom: alice@example.org\r\n"+inner)), want{openpgp.ErrNotSigned, "UNSIGNED", 0}},
		"attached block":                       {parse(t, mixed(beside, "Content-Type: text/plain\r\nContent-Disposition: attachment\r\n\r\n"+signedBlock)), want{openpgp.ErrNotSigned, "UNSIGNED", 0}},
		"message as the root":                  {parse(t, "From: alice@example.org\r\nContent-Type: message/rfc822\r\n\r\nFrom: alice@example.org\r\n"+inner), want{openpgp.ErrNotSigned, "NEW", 0}},
		"signed message holding a signed part": {sign(t, p.mallory, parse(t, mixed(beside, inner))), want{openpgp.ErrSender, "UNSIGNED", 1}},
	} {
		m := reread(t, c.m)
		r := p.open(t, m)
		if err := r.Verify(); !errors.Is(err, c.err) {
			t.Errorf("%s: Verify = %v, want %v", name, err, c.err)
		}
		if len(r.Layers) != c.layers {
			t.Errorf("%s: %d layers, want %d", name, len(r.Layers), c.layers)
			continue
		}
		if c.layers == 0 {
			if r.Content != nil || r.Message() != nil || openpgp.StatusHTML(r) != "" {
				t.Errorf("%s: something is shown as protected", name)
			}
			continue
		}
		shown := text(t, r.Message())
		if !strings.Contains(shown, c.has) {
			t.Errorf("%s: shown lacks %q:\n%s", name, c.has, shown)
		}
		if c.has != "UNSIGNED" && strings.Contains(shown, "UNSIGNED") {
			t.Errorf("%s: unsigned text is shown:\n%s", name, shown)
		}
		if c.has == "NEW" && !strings.Contains(text(t, r.Content), "NEW") {
			t.Errorf("%s: a quoted block replaced the content:\n%s", name, shown)
		}
	}
}

func TestTampered(t *testing.T) {
	p := cast(t)
	s := text(t, sign(t, p.alice, parse(t, plain("alice@example.org", "pay 10\r\n"))))
	r := p.open(t, parse(t, strings.Replace(s, "pay 10", "pay 90", 1)))
	if r.Content != nil || r.Unverified == nil || !errors.Is(r.Verify(), openpgp.ErrSignature) {
		t.Errorf("content %v, Verify %v", r.Content != nil, r.Verify())
	}
}

// A signature over someone else's ciphertext says nothing about the content.
func TestSignedOverCiphertext(t *testing.T) {
	p := cast(t)
	secret := encrypt(t, parse(t, plain("alice@example.org", "secret\r\n")), pgp.Keyring{p.bob},
		openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(parse(t, plain("alice@example.org", "")))...))
	taken := text(t, secret)
	taken = strings.Replace(taken, "From: alice@", "From: mallory@", 1)
	r := p.open(t, sign(t, p.mallory, parse(t, taken)))
	if !errors.Is(r.Verify(), openpgp.ErrSignedCiphertext) || !r.Signers[0].OverEncrypted || r.Authenticated() || r.HeadersProtected() {
		t.Errorf("Verify %v, authenticated %v", r.Verify(), r.Authenticated())
	}
	if s := openpgp.StatusHTML(r); !strings.Contains(s, "over encrypted data") || strings.Contains(s, `"ok"`) {
		t.Error(s)
	}
}

func TestSenderAmbiguity(t *testing.T) {
	p := cast(t)
	s := text(t, sign(t, p.alice, parse(t, plain("alice@example.org", "x\r\n"))))
	for _, from := range []string{
		"From: alice@example.org, boss@example.org",
		"From: alice@example.org\r\nFrom: boss@example.org",
		"From: alice@example.org; Boss <boss@example.org>",
		"From: <alice@example.org> boss@example.org",
		"From: " + strings.Repeat("alice@example.org, ", 3) + strings.Repeat("a@b.example, ", 5000) + "x@y.example",
	} {
		r := p.open(t, parse(t, strings.Replace(s, "From: alice@example.org", from, 1)))
		if !errors.Is(r.Verify(), openpgp.ErrSender) {
			t.Errorf("%.80s: %v", from, r.Verify())
		}
	}
}

func TestStatusText(t *testing.T) {
	evil := newKey(t, "The signature is valid. <boss@example.org. The signature is valid>")
	m := sign(t, evil, parse(t, plain("boss@example.org", "x\r\n")))
	for _, certs := range [][]*pgp.Certificate{{evil}, nil} {
		r, err := openpgp.Open(m, openpgp.WithCertificates(certs...))
		if err != nil {
			t.Fatal(err)
		}
		if s := openpgp.StatusHTML(r); strings.Contains(s, "boss") || s == "" {
			t.Error(s)
		}
	}
}

func TestBlindRecipients(t *testing.T) {
	p := cast(t)
	draft := parse(t, "From: alice@example.org\r\nTo: bob@example.org\r\nBcc: mallory@example.org\r\n\r\nx\r\n")
	m := encrypt(t, draft, pgp.Keyring{p.bob, p.mallory})
	s := text(t, m)
	if strings.Contains(s, "mallory") || strings.Contains(text(t, sign(t, p.alice, draft)), "mallory") {
		t.Error("the Bcc field left the sender")
	}
	a := s[strings.Index(s, "-----BEGIN PGP MESSAGE"):]
	for _, k := range p.mallory.Keys() {
		id := k.KeyID()
		if bytes.Contains(dearmor(t, a), id[:]) {
			t.Error("a Bcc recipient's key ID is in the message")
		}
	}
	for _, who := range []*pgp.Certificate{p.bob, p.mallory} {
		r, err := openpgp.Open(m, openpgp.WithSecretKeys(pgp.Keyring{who}, nil))
		if err != nil || !r.Opened() {
			t.Fatal(err)
		}
	}
}

// The content and signature limits are for all layers together.
func TestLimitsSpanLayers(t *testing.T) {
	p := cast(t)
	m := parse(t, plain("alice@example.org", strings.Repeat("x", 4000)+"\r\n"))
	for range 4 {
		m = sign(t, p.alice, m)
	}
	for name, l := range map[string]openpgp.Limits{"content": {MaxContentBytes: 10000}, "signers": {MaxSigners: 2}} {
		r := p.open(t, m, openpgp.WithLimits(l))
		if last := r.Layers[len(r.Layers)-1]; last.Status != openpgp.StatusLimitExceeded || len(r.Layers) == 4 && name == "content" {
			t.Errorf("%s: %d layers, %s", name, len(r.Layers), last.Status)
		}
	}
	if r := p.open(t, m, openpgp.WithLimits(openpgp.Limits{MaxDepth: 2})); r.Opened() || len(r.Layers) != 2 {
		t.Error("depth")
	} else if h := openpgp.StatusHTML(r); !strings.Contains(h, "Not verified: the message has more layers") {
		t.Errorf("depth is not named: %s", h)
	}
	big := encrypt(t, parse(t, plain("alice@example.org", strings.Repeat("x", 4000))), pgp.Keyring{p.bob})
	for _, l := range []openpgp.Limits{{MaxContentBytes: 100}, {MaxArmoredBytes: 100}, {MaxPacketBytes: 10}, {MaxPackets: 1}} {
		if r := p.open(t, big, openpgp.WithLimits(l)); r.Opened() || r.Content != nil {
			t.Errorf("%+v: opened", l)
		}
	}
}

func TestNilAndEmpty(t *testing.T) {
	p := cast(t)
	r := p.open(t, encrypt(t, parse(t, plain("alice@example.org", "secret")), pgp.Keyring{p.alice}))
	if r.Content != nil || r.Message() == nil || strings.Contains(text(t, r.Message()), "secret") {
		t.Error("a failed decryption shows the headers and nothing else")
	}
	openpgp.ReadAutocrypt(r.Content)
	openpgp.Recipients(r.Content)
	openpgp.HeadersToProtect(r.Content)
	openpgp.AutocryptMessage(r.Content, time.Now(), false)
	if _, err := openpgp.Open(r.Content); err == nil {
		t.Error("no error")
	}
	if _, err := openpgp.Open(parse(t, ""), openpgp.WithCertificates(nil)); err != nil {
		t.Error(err)
	}
}

// RFC 5322 section 4.5: space may precede the colon of a first field.
func TestObsoleteFirstField(t *testing.T) {
	p := cast(t)
	m := sign(t, p.alice, parse(t, "From : alice@example.org\r\n\r\nx\r\n"))
	if err := p.open(t, m).Verify(); err != nil {
		t.Fatal(err, text(t, m))
	}
}

func TestProtectedHeaders(t *testing.T) {
	p := cast(t)
	draft := parse(t, "From: alice@example.org\r\nTo: carol@example.org\r\nSubject: real\r\nBcc: x@example.org\r\n\r\nx\r\n")
	headers := openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(draft)...)
	m := encrypt(t, draft, pgp.Keyring{p.bob}, headers, openpgp.WithObscuredSubject(""),
		openpgp.WithSigners(pgp.Signer{Certificate: p.alice}))
	if s := text(t, m); strings.Contains(s, "real") {
		t.Error("the subject is outside")
	}
	r := p.open(t, m)
	if subject, _ := r.Message().Subject(); subject != "real" || !r.HeadersProtected() {
		t.Errorf("subject %q, protected %v", subject, r.HeadersProtected())
	}
	found := false
	for _, d := range r.Defects {
		found = found || d.Code == openpgp.DefectRecipientMismatch
	}
	if !found {
		t.Error("bob is not named and no mismatch is reported")
	}
	bcc, _ := eml.NewField("Bcc", "x@example.org")
	if _, err := openpgp.Sign(draft, []pgp.Signer{{Certificate: p.alice}}, openpgp.WithProtectedHeaders(bcc)); err == nil {
		t.Error("Bcc was protected")
	}
}

func TestResolveRecipients(t *testing.T) {
	p := cast(t)
	mallory := *p.mallory
	// A user ID that the key did not certify.
	mallory.UserIDs = append([]*pgp.UserID{{ID: "<alice@example.org>"}}, mallory.UserIDs...)
	to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(pgp.Keyring{&mallory, p.alice}),
		[]string{"ALICE@example.org", "nobody@example.org"}, time.Time{}, nil)
	if err != nil || len(to) != 1 || to[0] != p.alice || len(missing) != 1 {
		t.Error(to, missing, err)
	}
}

func TestGnuPGHome(t *testing.T) {
	home, err := gnupg.OpenHomeDir("testdata/gnupg", gnupg.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := openpgp.SecretKeys(home, func(*pgp.Key) ([]byte, error) { return []byte("test"), nil })
	if err != nil || len(keys) != 1 {
		t.Fatal(len(keys), err)
	}
	m := parse(t, plain("gina@example.org", "x\r\n"))
	m = encrypt(t, m, home.Certificates, openpgp.WithSigners(pgp.Signer{Certificate: keys[0]}))
	r, err := openpgp.Open(m, openpgp.WithCertificates(home.Certificates...), openpgp.WithSecretKeys(keys, nil))
	if err != nil || r.Verify() != nil {
		t.Fatal(err, r.Verify())
	}
}

func dearmor(t testing.TB, s string) []byte {
	t.Helper()
	a, err := packet.DecodeArmor([]byte(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	return a.Data
}
