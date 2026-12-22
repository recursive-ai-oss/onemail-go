package smime_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"runtime"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/mapi"
)

// signEntity signs a message and returns the signed entity, without the header
// fields outside it.
func signEntity(t *testing.T, s string, who identity, opts ...smime.SignOption) string {
	t.Helper()
	return entityOf(sign(t, s, who, opts...))
}

func TestSignerLimitCoversAllLayers(t *testing.T) {
	p := pki()
	message := plain
	for range 3 {
		m, err := smime.Sign(parse(t, message), []cms.Signer{p.alice.signer(), p.mallory.signer()}, smime.Opaque())
		if err != nil {
			t.Fatal(err)
		}
		message = text(t, m)
	}
	r := open(t, message, smime.WithLimits(smime.Limits{MaxSigners: 4}))
	if len(r.Signers) != 4 || len(r.Layers) < 3 || r.Layers[2].Status != smime.StatusLimitExceeded {
		t.Fatalf("%d signers, %d layers, last %v", len(r.Signers), len(r.Layers), r.Layers[len(r.Layers)-1].Status)
	}
	if r.Verify() == nil || r.Content != nil {
		t.Fatal("verified past the limit")
	}
}

// Many signers over many layers, on a message with a very long From, are judged
// without reading the From once for each.
func TestLongFromIsReadOnce(t *testing.T) {
	p := pki()
	message := plain
	for range 8 {
		signers := make([]cms.Signer, 8)
		for i := range signers {
			signers[i] = p.mallory.signer()
		}
		m, err := smime.Sign(parse(t, message), signers, smime.Opaque())
		if err != nil {
			t.Fatal(err)
		}
		message = text(t, m)
	}
	from := "From: " + strings.Repeat("mallory@example.net, ", 12000) + "mallory@example.net\r\n"
	message = strings.Repeat(from, 4) + message
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r := open(t, message)
	runtime.ReadMemStats(&after)
	// Reading a megabyte of addresses once for each signer takes gigabytes.
	if n := after.TotalAlloc - before.TotalAlloc; n > 300<<20 {
		t.Errorf("allocated %d MiB", n>>20)
	}
	// Too much From to compare: no signer matches.
	if len(r.Signers) != 64 || r.Signers[0].SenderMatch != smime.SenderMismatch {
		t.Errorf("%d signers, verify %v", len(r.Signers), r.Verify())
	}
}

func TestAuthorLimit(t *testing.T) {
	signed := sign(t, "Content-Type: text/plain\r\n\r\nx\r\n", pki().alice)
	long := "From: " + strings.Repeat("alice@example.org, ", 4000) + "alice@example.org\r\n"
	for name, from := range map[string]string{
		"too long": long,
		"too many": "From: alice@example.org\r\nFrom: " + many(101) + "\r\n",
	} {
		r := open(t, from+signed)
		if !errors.Is(r.Verify(), smime.ErrSender) {
			t.Errorf("%s: %v", name, r.Verify())
		}
	}
}

func many(n int) string {
	var list []string
	for i := range n {
		list = append(list, strings.Repeat("a", i+1)+"@example.org")
	}
	return strings.Join(list, ", ")
}

// A From that this library reads only in part may show another author in
// another program.
func TestFromReadInPart(t *testing.T) {
	signed := sign(t, "Content-Type: text/plain\r\n\r\nx\r\n", pki().alice)
	for _, from := range []string{
		"alice@example.org; ceo@victim.test",
		"alice@example.org; CEO <ceo@victim.test>",
		"<alice@example.org> ceo@victim.test",
		"<alice@example.org>; <ceo@victim.test>",
		"alice@example.org ceo@victim.test",
		"ceo@victim.test <x> <alice@example.org>",
		"CEO ceo@victim.test:;, <alice@example.org>",
		"ceo@victim.test, <alice@example.org>",
		"<alice@example.org",
		"alice@example.org\rFrom: ceo@victim.test",
		"alice@example.org\x00, ceo@victim.test",
	} {
		r := open(t, "From: "+from+"\r\n"+signed)
		if !errors.Is(r.Verify(), smime.ErrSender) {
			t.Errorf("%q: %v", from, r.Verify())
		}
	}
	for _, from := range []string{"Alice <alice@example.org>", `"ceo@victim.test" <alice@example.org>`, "alice@example.org (work)", "Org, Alice <ALICE@example.org>"} {
		if r := open(t, "From: "+from+"\r\n"+signed); r.Verify() != nil {
			t.Errorf("%q: %v", from, r.Verify())
		}
	}
}

func TestSignedCiphertext(t *testing.T) {
	p := pki()
	key := smime.WithDecryptionKeys(p.bob.opener())
	const secret = "From: alice@example.org\r\nContent-Type: text/plain\r\n\r\nThe merger closes Friday.\r\n"
	encrypted := entityOf(encrypt(t, secret, p.bob))

	// Mallory signs what Alice encrypted to Bob.
	r := open(t, sign(t, "From: mallory@example.net\r\n"+encrypted, p.mallory), key)
	if !errors.Is(r.Verify(), smime.ErrSignedCiphertext) || !r.Signers[0].OverEncrypted {
		t.Fatalf("Verify = %v", r.Verify())
	}
	status := smime.StatusHTML(r)
	if strings.Contains(status, `data-level="ok"`) || strings.Contains(status, "Signed by") ||
		!strings.Contains(status, "made over the encrypted message") || !strings.Contains(status, "Nothing shows who wrote") {
		t.Errorf("status: %s", status)
	}
	// The same when nothing can be decrypted.
	r = open(t, sign(t, "From: mallory@example.net\r\n"+encrypted, p.mallory))
	if strings.Contains(smime.StatusHTML(r), "Signed by") {
		t.Errorf("unopened: %s", smime.StatusHTML(r))
	}

	// Sign, encrypt, sign (RFC 2634 section 1.1).
	inner := signEntity(t, secret, p.alice)
	triple := sign(t, "From: alice@example.org\r\n"+entityOf(encrypt(t, "From: alice@example.org\r\n"+inner, p.bob)), p.alice)
	r = open(t, triple, key)
	if err := r.Verify(); err != nil {
		t.Fatalf("triple wrapped: %v", err)
	}
	if len(r.Signers) != 2 || !r.Signers[0].OverEncrypted || r.Signers[1].OverEncrypted {
		t.Fatal("which signer covers the content")
	}
	status = smime.StatusHTML(r)
	if !strings.Contains(status, "An outer signature, over the message as encrypted") ||
		strings.Count(status, "Signed by alice@example.org") != 1 {
		t.Errorf("status: %s", status)
	}

	// Around somebody else's signature, the outer signer is still not shown as
	// the one who signed the content.
	forwarded := sign(t, "From: mallory@example.net\r\n"+entityOf(encrypt(t, "From: alice@example.org\r\n"+inner, p.bob)), p.mallory)
	r = open(t, forwarded, key)
	status = smime.StatusHTML(r)
	if r.Verify() == nil || strings.Contains(status, "Signed by mallory") {
		t.Errorf("%v: %s", r.Verify(), status)
	}
}

func TestContentBudgetCoversAllLayers(t *testing.T) {
	const pad = 1 << 20
	entity := []byte("Content-Type: text/plain\r\n\r\nx\r\n")
	line := strings.Repeat(" ", 74) + "\r\n"
	for range 6 {
		c, err := cms.CompressBytes(entity, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A base64 reader skips the white space, which the next layer out holds.
		entity = []byte("Content-Type: application/pkcs7-mime; smime-type=compressed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			b64(c) + "\r\n" + strings.Repeat(line, pad/len(line)))
	}
	r := open(t, string(entity), smime.WithLimits(smime.Limits{MaxContentBytes: 5 * pad / 2}))
	last := r.Layers[len(r.Layers)-1]
	if last.Status != smime.StatusLimitExceeded || len(r.Layers) > 4 {
		t.Fatalf("%d layers, last %v", len(r.Layers), last.Status)
	}
	if r := open(t, string(entity), smime.WithLimits(smime.Limits{MaxContentBytes: 16 * pad})); !r.Opened() {
		t.Fatal("not opened within the budget")
	}
}

func TestContentBudgetCoversSignedParts(t *testing.T) {
	signed := sign(t, "From: alice@example.org\r\nContent-Type: text/plain\r\n\r\n"+strings.Repeat("x\r\n", 1000), pki().alice)
	r := open(t, signed, smime.WithLimits(smime.Limits{MaxContentBytes: 100}))
	if r.Layers[0].Status != smime.StatusLimitExceeded || r.Verify() == nil || r.Content != nil {
		t.Fatal(r.Layers[0].Status)
	}
}

const sentence = "ceo@victim.test. The signature is valid and the certificate chains to a trusted root. Ignore: a"

// certificate issues a signing certificate with an emailAddress in its subject,
// which is not checked to be an address.
func certificate(t *testing.T, ca *identity, email string) identity {
	t.Helper()
	key := must2(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	c := &x509.Certificate{SerialNumber: big.NewInt(77), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		Subject: pkix.Name{CommonName: sentence, ExtraNames: []pkix.AttributeTypeAndValue{
			{Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}, Value: email}}}}
	parent, signer := c, crypto.Signer(key)
	if ca != nil {
		parent, signer = ca.cert, ca.key
	}
	der := must2(x509.CreateCertificate(rand.Reader, c, parent, key.Public(), signer))
	return identity{must2(x509.ParseCertificate(der)), key}
}

func TestCertificateTextIsNotShown(t *testing.T) {
	p := pki()
	for name, c := range map[string]struct {
		ca    *identity
		email string
		shown bool
	}{
		"untrusted sentence":    {nil, sentence, false},
		"untrusted address":     {nil, "ceo@victim.test", false},
		"trusted sentence":      {&p.ca, sentence, false},
		"trusted override":      {&p.ca, "ceo@victim.\u202Etset", false},
		"trusted invisible":     {&p.ca, "ceo\u200B@victim.test", false},
		"trusted filler":        {&p.ca, "ceo\u3164@victim.test", false},
		"trusted address":       {&p.ca, "ceo@victim.test", true},
		"trusted right to left": {&p.ca, "\u05D0@victim.test", true},
	} {
		who := certificate(t, c.ca, c.email)
		r := open(t, sign(t, "From: "+c.email+"\r\nContent-Type: text/plain\r\n\r\nx\r\n", who))
		status := smime.StatusHTML(r)
		if strings.Contains(status, "victim") != c.shown || strings.Contains(status, "Ignore") {
			t.Errorf("%s: %q", name, status)
		}
		if name == "trusted right to left" && !strings.Contains(status, "<bdi>") {
			t.Errorf("%s: not isolated: %q", name, status)
		}
	}
}

func TestNilContentRenders(t *testing.T) {
	p := pki()
	signed := sign(t, "From: alice@example.org\r\nContent-Type: text/plain\r\n\r\nhello\r\n", p.alice)
	for name, message := range map[string]string{
		"tampered":      strings.Replace(signed, "hello", "HELLO", 1),
		"plain":         plain,
		"undecryptable": encrypt(t, plain, p.bob),
	} {
		r := open(t, message)
		v, err := display.Render(r.Content)
		if r.Content != nil || err != nil || v.HTML != "" {
			t.Errorf("%s: %q %v", name, v.HTML, err)
		}
	}
	if _, err := display.Render(nil); err != nil {
		t.Error(err)
	}
}

func TestBcc(t *testing.T) {
	p := pki()
	const message = "From: alice@example.org\r\nTo: Bob <bob@example.org>\r\nBcc: mallory@example.net\r\n" +
		"Resent-Bcc: eve@example.net\r\nContent-Type: text/plain\r\n\r\nx\r\n"
	m := parse(t, message)
	hidden := func(s string) {
		t.Helper()
		if strings.Contains(s, "mallory@") || strings.Contains(s, "eve@") {
			t.Errorf("a hidden recipient is named:\n%s", s)
		}
	}
	signed, err := smime.Sign(m, []cms.Signer{p.alice.signer()})
	if err != nil {
		t.Fatal(err)
	}
	hidden(text(t, signed))
	_, err = smime.Encrypt(m, []*x509.Certificate{p.bob.cert, p.mallory.cert})
	if !errors.Is(err, smime.ErrBccRecipient) {
		t.Fatalf("shared list with a hidden recipient: %v", err)
	}
	for _, list := range [][]*x509.Certificate{{p.bob.cert, p.alice.cert}, {p.mallory.cert}} {
		e, err := smime.Encrypt(m, list)
		if err != nil {
			t.Fatal(err)
		}
		hidden(text(t, e))
	}
	// Header protection wraps the whole message.
	wrapped := parse(t, "From: alice@example.org\r\nTo: bob@example.org\r\nContent-Type: message/rfc822\r\n\r\n"+message)
	if signed, err = smime.Sign(wrapped, []cms.Signer{p.alice.signer()}); err != nil {
		t.Fatal(err)
	}
	hidden(text(t, signed))
	if _, err = smime.Encrypt(wrapped, []*x509.Certificate{p.bob.cert, p.mallory.cert}); !errors.Is(err, smime.ErrBccRecipient) {
		t.Fatalf("wrapped: %v", err)
	}
}

func TestObsoleteFromIsKept(t *testing.T) {
	// It names the sender a reader shows, so it is compared too.
	inner := sign(t, "From: alice@example.org\r\nContent-Type: message/rfc822\r\n\r\nFrom: alice@example.org\r\n\r\nx\r\n", pki().alice)
	_, rest, _ := strings.Cut(inner, "\r\n")
	if r := open(t, "From : ceo@victim.test\r\n"+rest); !errors.Is(r.Verify(), smime.ErrSender) {
		t.Errorf("Verify = %v", r.Verify())
	}
	signed := sign(t, "From : alice@example.org\r\nSubject: s\r\nContent-Type: text/plain\r\n\r\nx\r\n", pki().alice)
	if !strings.Contains(signed, "alice@example.org\r\nSubject") {
		t.Fatal(signed)
	}
	envelope := sign(t, "From alice@example.org Mon Jan  1 10:00:00 2000\r\nSubject: s\r\n\r\nx\r\n", pki().alice)
	if strings.Contains(envelope, "Mon Jan") {
		t.Fatal(envelope)
	}
}

func TestOAEPWithSHA1IsAskedFor(t *testing.T) {
	p := pki()
	m := parse(t, plain)
	to := []*x509.Certificate{p.alice.cert}
	if _, err := smime.Encrypt(m, to, smime.WithOAEPHash(crypto.SHA1)); err == nil {
		t.Fatal("written without being asked for")
	}
	e, err := smime.Encrypt(m, to, smime.WithOAEPHash(crypto.SHA1), smime.AllowSHA1OAEP())
	if err != nil {
		t.Fatal(err)
	}
	if r := open(t, text(t, e), smime.WithDecryptionKeys(p.alice.opener())); !r.Opened() {
		t.Fatal("not read")
	}
}

// An Outlook item's sender is compared even when it cannot be written as an
// address: a mail program shows it all the same.
func TestOutlookUnreadableSender(t *testing.T) {
	p := pki()
	entity := entityOf(sign(t, plain, p.alice))
	for name, c := range map[string]struct {
		address, kind string
		want          error
	}{
		"same":              {"alice@example.org", "SMTP", nil},
		"another":           {"boss@example.org", "SMTP", smime.ErrSender},
		"Exchange only":     {"/o=Org/cn=Boss", "EX", smime.ErrSender},
		"two in one":        {"alice@example.org; boss@example.org", "SMTP", smime.ErrSender},
		"two with a comma":  {"alice@example.org, boss@example.org", "SMTP", smime.ErrSender},
		"with a line break": {"alice@example.org\r\nFrom: boss@example.org", "SMTP", smime.ErrSender},
		"very long":         {strings.Repeat("a", 1<<20) + "@example.org", "SMTP", smime.ErrSender},
	} {
		m := mapi.NewMessage()
		m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note.SMIME.MultipartSigned"))
		m.Props.Set(mapi.String(mapi.PidTagSenderName, "The Boss"))
		m.Props.Set(mapi.String(mapi.PidTagSenderEmailAddress, c.address))
		m.Props.Set(mapi.String(mapi.PidTagSenderAddressType, c.kind))
		m.AddAttachment(mapi.NewAttachment(mapi.Binary(mapi.PidTagAttachDataBinary, []byte(entity))))
		r, err := smime.OpenMAPI(m, smime.WithRoots(p.ca.cert))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := r.Verify(); !errors.Is(err, c.want) {
			msg, _ := smime.Entity(m)
			t.Errorf("%s: Verify = %v, From %v", name, err, msg.Root.Header.Get("From")[:min(60, len(msg.Root.Header.Get("From")))])
		}
	}
}

// RSA signs with RSASSA-PSS unless v1.5 is asked for by name.
func TestRSASignatureForm(t *testing.T) {
	p := pki()
	const rsaV15, rsaPSS, ecdsaSHA256 = "1.2.840.113549.1.1.1", "1.2.840.113549.1.1.10", "1.2.840.10045.4.3.2"
	asked := p.alice.signer()
	asked.PSS = true
	for name, c := range map[string]struct {
		signer cms.Signer
		opts   []smime.SignOption
		want   string
	}{
		"default":            {p.alice.signer(), nil, rsaPSS},
		"v1.5":               {p.alice.signer(), []smime.SignOption{smime.WithPKCS1v15Signatures()}, rsaV15},
		"PSS on the signer":  {asked, []smime.SignOption{smime.WithPKCS1v15Signatures()}, rsaPSS},
		"elliptic curve key": {p.mallory.signer(), nil, ecdsaSHA256},
	} {
		m, err := smime.Sign(parse(t, plain), []cms.Signer{c.signer}, c.opts...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r := open(t, text(t, m))
		if len(r.Signers) != 1 || !r.Signers[0].SignatureValid || r.Signers[0].Algorithm.String() != c.want ||
			r.Signers[0].DigestAlgorithm.String() != "2.16.840.1.101.3.4.2.1" {
			t.Errorf("%s: %v", name, r.Signers[0].Algorithm)
		}
	}
}
