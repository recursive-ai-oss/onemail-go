package smime_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

type identity struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func (i identity) signer() cms.Signer { return cms.Signer{Certificate: i.cert, Key: i.key} }
func (i identity) opener() cms.RecipientKey {
	return cms.RecipientKey{Certificate: i.cert, Key: i.key}
}

var pki = sync.OnceValue(func() (p struct {
	ca, alice, mallory, bob identity
}) {
	serial := int64(0)
	issue := func(key crypto.Signer, ca *identity, addresses ...string) identity {
		serial++
		t := &x509.Certificate{
			SerialNumber:   big.NewInt(serial),
			Subject:        pkix.Name{CommonName: "Test"},
			NotBefore:      time.Now().Add(-time.Hour),
			NotAfter:       time.Now().Add(24 * time.Hour),
			EmailAddresses: addresses,
		}
		parent, signer := t, key
		if ca == nil {
			t.IsCA, t.BasicConstraintsValid, t.KeyUsage = true, true, x509.KeyUsageCertSign
		} else {
			t.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
			if _, ok := key.(*ecdsa.PrivateKey); ok {
				t.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyAgreement
			}
			t.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}
			parent, signer = ca.cert, ca.key
		}
		der, err := x509.CreateCertificate(rand.Reader, t, parent, key.Public(), signer)
		if err != nil {
			panic(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			panic(err)
		}
		return identity{c, key}
	}
	rsaKey := func() crypto.Signer {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		return k
	}
	ecKey := func() crypto.Signer {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		return k
	}
	p.ca = issue(ecKey(), nil)
	p.alice = issue(rsaKey(), &p.ca, "alice@example.org")
	p.mallory = issue(ecKey(), &p.ca, "mallory@example.net")
	p.bob = issue(ecKey(), &p.ca, "bob@example.org")
	return p
})

const plain = "From: Alice <alice@example.org>\r\nTo: bob@example.org\r\nSubject: Invoice\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n\r\nPay invoice 1001 to account 12345.\r\n"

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

func sign(t testing.TB, s string, who identity, opts ...smime.SignOption) string {
	t.Helper()
	m, err := smime.Sign(parse(t, s), []cms.Signer{who.signer()}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return text(t, m)
}

func encrypt(t testing.TB, s string, to identity, opts ...smime.EncryptOption) string {
	t.Helper()
	m, err := smime.Encrypt(parse(t, s), []*x509.Certificate{to.cert}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return text(t, m)
}

func open(t testing.TB, s string, opts ...smime.OpenOption) *smime.Result {
	t.Helper()
	r, err := smime.Open(parse(t, s), append([]smime.OpenOption{smime.WithRoots(pki().ca.cert)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSignAndVerify(t *testing.T) {
	p := pki()
	for name, opts := range map[string][]smime.SignOption{"detached": nil, "opaque": {smime.Opaque()}} {
		for _, who := range []identity{p.alice, p.mallory} {
			signed := sign(t, plain, who, opts...)
			if !strings.HasPrefix(signed, "From: Alice <alice@example.org>\r\nTo: bob@example.org\r\nSubject: Invoice\r\n") {
				t.Fatalf("%s: outer headers:\n%s", name, signed)
			}
			r := open(t, signed)
			want := error(nil)
			if who == p.mallory {
				want = smime.ErrSender
			}
			if err := r.Verify(); err != want || !r.SignersTrusted() {
				t.Fatalf("%s: Verify = %v, want %v", name, err, want)
			}
			if got := text(t, r.Content); got != "Content-Type: text/plain; charset=utf-8\r\n\r\nPay invoice 1001 to account 12345.\r\n" {
				t.Fatalf("%s: content %q", name, got)
			}
			if string(r.Layers[0].Covered) != text(t, r.Content) {
				t.Fatalf("%s: covered differs from content", name)
			}
		}
	}
}

// Each of these has a sound signature somewhere, or looks as if it had, and
// must not pass as a whole.
func TestNotVerified(t *testing.T) {
	p := pki()
	signed := sign(t, plain, p.alice)
	_, entity, _ := strings.Cut(signed, "MIME-Version: 1.0\r\n")
	head := "From: alice@example.org\r\n"
	beside := head + "Content-Type: multipart/mixed; boundary=out\r\n\r\n--out\r\n" + entity +
		"\r\n--out\r\n\r\nPay account 99999.\r\n--out--\r\n"
	cases := []struct {
		name, message string
		opts          []smime.OpenOption
		want          error
		content       bool
	}{
		{"plain", plain, nil, smime.ErrNotSigned, false},
		{"changed", strings.Replace(signed, "12345", "99999", 1), nil, smime.ErrSignature, false},
		{"part beside", beside, nil, smime.ErrUnprotected, true},
		{"second From first", "From: mallory@example.net\r\n" + signed, nil, smime.ErrSender, true},
		{"second From last", head[:0] + strings.Replace(signed, "Subject:", "From: mallory@example.net\r\nSubject:", 1), nil, smime.ErrSender, true},
		{"Unicode look-alike", strings.Replace(signed, "alice@example.org>", "alice@example.org\u017f>", 1), nil, smime.ErrSender, true},
		{"expired", signed, []smime.OpenOption{smime.WithTime(time.Now().AddDate(1, 0, 0))}, smime.ErrUntrusted, true},
		{"encrypted only", encrypt(t, plain, p.bob), []smime.OpenOption{smime.WithDecryptionKeys(p.bob.opener())}, smime.ErrNotSigned, true},
		{"no key", encrypt(t, signed, p.bob), nil, smime.ErrNotOpened, false},
	}
	for _, c := range cases {
		r := open(t, c.message, c.opts...)
		if err := r.Verify(); !errors.Is(err, c.want) {
			t.Errorf("%s: Verify = %v, want %v", c.name, err, c.want)
		}
		if (r.Content != nil) != c.content {
			t.Errorf("%s: content present = %v", c.name, r.Content != nil)
		}
		if strings.Contains(text(t, r.Content), "99999") {
			t.Errorf("%s: unsigned text given as content", c.name)
		}
		if strings.Contains(smime.StatusHTML(r), `data-level="ok"`) {
			t.Errorf("%s: shown as ok", c.name)
		}
	}
}

// A sound signature by a certificate nothing vouches for passes only where the
// caller asked for that, and never as trusted.
func TestUntrusted(t *testing.T) {
	signed := sign(t, plain, pki().alice)
	for _, allow := range []bool{false, true} {
		var opts []smime.OpenOption
		if allow {
			opts = append(opts, smime.AllowUntrustedSigner())
		}
		r, err := smime.Open(parse(t, signed), opts...)
		if err != nil {
			t.Fatal(err)
		}
		if r.Opened() != allow || r.SignersTrusted() || !r.Signers[0].SignatureValid || r.Signers[0].Trusted ||
			!errors.Is(r.Verify(), smime.ErrUntrusted) {
			t.Fatalf("allow=%v: opened=%v verify=%v", allow, r.Opened(), r.Verify())
		}
	}
}

func TestEncrypt(t *testing.T) {
	p := pki()
	for _, to := range []identity{p.alice, p.bob} {
		for _, gcm := range []bool{false, true} {
			var opts []smime.EncryptOption
			if gcm {
				opts = append(opts, smime.WithCipher("AES-256-GCM"))
			}
			sealed := encrypt(t, sign(t, plain, p.alice), to, opts...)
			if strings.Contains(sealed, "12345") {
				t.Fatal("plaintext in the message")
			}
			r := open(t, sealed, smime.WithDecryptionKeys(to.opener()))
			if err := r.Verify(); err != nil {
				t.Fatal(err)
			}
			if len(r.Layers) != 2 || r.Layers[0].Authenticated != gcm {
				t.Fatalf("layers %+v", r.Layers)
			}
		}
	}
}

// Every way a matched recipient can fail gives one status and one error.
func TestDecryptionFailsOneWay(t *testing.T) {
	p := pki()
	m := parse(t, encrypt(t, plain, p.alice))
	der, err := io.ReadAll(must(m.Root.Content().Open()))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	// The last bytes hold the ciphertext and its padding.
	for i := 1; i <= 48; i++ {
		bad := slices.Clone(der)
		bad[len(bad)-i] ^= 0x55
		if err := m.Root.SetContent(bytesContent(bad), eml.EncodingBase64); err != nil {
			t.Fatal(err)
		}
		r := open(t, text(t, m), smime.WithDecryptionKeys(p.alice.opener()))
		l := r.Layers[0]
		switch {
		case l.Status == smime.StatusDecrypted: // CBC has no integrity check
		case l.Status == smime.StatusDecryptionFailed && r.Content == nil:
			seen[l.Err.Error()] = true
		default:
			t.Fatalf("byte %d from the end: %s %v", i, l.Status, l.Err)
		}
	}
	if len(seen) != 1 {
		t.Fatalf("errors: %v", seen)
	}
}

func TestLimits(t *testing.T) {
	p := pki()
	m := plain
	for range 4 {
		m = sign(t, m, p.alice, smime.Opaque())
	}
	r := open(t, m, smime.WithLimits(smime.Limits{MaxDepth: 2}))
	if len(r.Layers) != 2 || r.Opened() || r.Verify() == nil {
		t.Fatalf("depth: %d layers, verify %v", len(r.Layers), r.Verify())
	}
	if h := smime.StatusHTML(r); !strings.Contains(h, "Not verified: the message has more layers") {
		t.Errorf("depth is not named: %s", h)
	}
	r = open(t, m, smime.WithLimits(smime.Limits{MaxContentBytes: 16}))
	if r.Layers[0].Status != smime.StatusLimitExceeded || r.Content != nil {
		t.Fatalf("content: %s", r.Layers[0].Status)
	}
	// A compressed layer that expands past the limit.
	packed, err := cms.CompressBytes(append([]byte("\r\n"), make([]byte, 1<<20)...), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := "Content-Type: application/pkcs7-mime; smime-type=compressed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64(packed)
	if got := open(t, c, smime.WithLimits(smime.Limits{MaxContentBytes: 1000})).Layers[0].Status; got != smime.StatusLimitExceeded {
		t.Fatalf("compressed: %s", got)
	}
	if got := open(t, c, smime.WithLimits(smime.Limits{MaxDecompressionRatio: -1})).Layers[0].Status; got != smime.StatusDecompressed {
		t.Fatalf("compressed within limits: %s", got)
	}
}

// What a signature covers stays whole: parts inside it are not opened in its
// place, whoever signed them.
func TestSignedContentIsNotSearched(t *testing.T) {
	p := pki()
	inner := sign(t, plain, p.mallory, smime.Opaque())
	_, inner, _ = strings.Cut(inner, "MIME-Version: 1.0\r\n")
	r := open(t, sign(t, "From: alice@example.org\r\nContent-Type: multipart/mixed; boundary=m\r\n\r\n--m\r\n"+
		inner+"\r\n--m--\r\n", p.alice))
	if err := r.Verify(); err != nil || len(r.Layers) != 1 || len(r.Content.Root.Parts()) != 1 {
		t.Fatalf("layers %d, verify %v", len(r.Layers), err)
	}
}

// Go checks an authority's mail domains against the alternative names only.
func TestConstrainedAuthority(t *testing.T) {
	key := must2(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, PermittedEmailAddresses: []string{"example.net"}}
	root := must2(x509.ParseCertificate(must2(x509.CreateCertificate(rand.Reader, ca, ca, key.Public(), key))))
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		Subject: pkix.Name{ExtraNames: []pkix.AttributeTypeAndValue{{
			Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}, Value: "alice@example.org"}}}}
	cert := must2(x509.ParseCertificate(must2(x509.CreateCertificate(rand.Reader, leaf, root, key.Public(), key))))
	r := open(t, sign(t, plain, identity{cert, key}), smime.WithRoots(root))
	if r.Verify() == nil || r.Signers[0].SenderMatch == smime.SenderMatches {
		t.Fatalf("accepted an address outside the authority's domains: %v", r.Signers[0].Addresses)
	}
}

func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestSignRefuses(t *testing.T) {
	p := pki()
	for name, message := range map[string]string{
		"bare CR in a header": "Subject: a\r\rContent-Type: text/html\r\n\r\nx\r\n",
	} {
		if _, err := smime.Sign(parse(t, message), []cms.Signer{p.alice.signer()}); err == nil {
			t.Errorf("%s: signed", name)
		}
	}
	for name, boundary := range map[string]string{"injection": "a\r\nBcc: x", "in the content": "clash"} {
		_, err := smime.Sign(parse(t, "\r\n--clash\r\n"), []cms.Signer{p.alice.signer()}, smime.WithBoundary(boundary))
		if err == nil {
			t.Errorf("%s: signed", name)
		}
	}
}

func TestCanonicalForm(t *testing.T) {
	p := pki()
	in := "Subject: s\nContent-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/plain; charset=utf-8\n" +
		"Content-Transfer-Encoding: 8bit\n\nCafé\n--b\nContent-Type: application/octet-stream\nContent-Transfer-Encoding: binary\n\n\x00\x01\n\x02\n--b--\n"
	r := open(t, sign(t, in, p.alice))
	covered := r.Layers[0].Covered
	for i, c := range covered {
		if c >= 0x80 || c == 0 || c == '\n' && (i == 0 || covered[i-1] != '\r') {
			t.Fatalf("not canonical at %d: %q", i, covered)
		}
	}
	parts := r.Content.Root.Parts()
	for i, want := range []string{"Café", "\x00\x01\n\x02"} {
		got, err := io.ReadAll(must(parts[i].Content().Open()))
		if err != nil || string(got) != want {
			t.Errorf("part %d: %q, want %q (%v)", i, got, want, err)
		}
	}
}

func TestOutlookItem(t *testing.T) {
	signed := sign(t, plain, pki().alice)
	_, entity, _ := strings.Cut(signed, "MIME-Version: 1.0\r\n")
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note.SMIME.MultipartSigned"))
	m.Props.Set(mapi.String(mapi.PidTagSenderEmailAddress, "alice@example.org"))
	m.Props.Set(mapi.String(mapi.PidTagSenderAddressType, "SMTP"))
	m.AddAttachment(mapi.NewAttachment(mapi.Binary(mapi.PidTagAttachDataBinary, []byte(entity))))
	r, err := smime.OpenMAPI(m, smime.WithRoots(pki().ca.cert))
	if err != nil || r.Verify() != nil {
		t.Fatal(err, r.Verify())
	}
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	if _, err := smime.OpenMAPI(m); !errors.Is(err, smime.ErrNotSMIME) {
		t.Fatalf("ordinary item: %v", err)
	}
}

func FuzzOpen(f *testing.F) {
	p := pki()
	signed := sign(f, plain, p.alice)
	for _, s := range []string{plain, signed, sign(f, plain, p.alice, smime.Opaque()),
		encrypt(f, signed, p.alice), encrypt(f, signed, p.bob, smime.WithCipher("AES-256-GCM"))} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := eml.Parse(data)
		if err != nil {
			return
		}
		r, err := smime.Open(m, smime.WithRoots(p.ca.cert), smime.WithDecryptionKeys(p.alice.opener(), p.bob.opener()),
			smime.WithLimits(smime.Limits{MaxContentBytes: 1 << 20}))
		if err != nil {
			t.Fatal(err)
		}
		r.Verify()
		smime.StatusHTML(r)
		if r.Content != nil && r.Unverified != nil {
			t.Fatal("content both verified and not")
		}
	})
}

func must(r io.ReadCloser, err error) io.ReadCloser {
	if err != nil {
		panic(err)
	}
	return r
}

func bytesContent(b []byte) item.Content { return item.Bytes(b) }

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
