package smime_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/eml"
)

// stranger is a certificate anyone can put into a message, of about size bytes.
func stranger(serial, size int) *x509.Certificate {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(int64(1000 + serial)), Subject: pkix.Name{CommonName: "Stranger"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1}, Value: make([]byte, size)}}}
	return must2(x509.ParseCertificate(must2(x509.CreateCertificate(rand.Reader, t, t, public, private))))
}

// What a layer carries besides its content is bounded before it is verified:
// over a limit, no signer is looked at and the layer says why.
func TestCarriedDataLimits(t *testing.T) {
	p := pki()
	small := stranger(0, 10)
	var many, heavy []*x509.Certificate
	for i := range 257 {
		many = append(many, stranger(i, 10))
	}
	for i := range 12 {
		heavy = append(heavy, stranger(i, 95<<10))
	}
	attributes := p.alice.signer()
	attributes.UnsignedAttributes = []cms.Attribute{{Type: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 2},
		Values: [][]byte{must2(asn1.Marshal(make([]byte, 300<<10)))}}}
	signed := func(who cms.Signer, opts ...smime.SignOption) string {
		return text(t, must2(smime.Sign(parse(t, plain), []cms.Signer{who}, opts...)))
	}
	big := strings.Replace(plain, "Pay", strings.Repeat("attachment ", 1<<20)+"Pay", 1)
	for name, c := range map[string]struct {
		message string
		raised  smime.Limits
	}{
		"one certificate":    {signed(p.alice.signer(), smime.WithExtraCertificates(stranger(1, 101<<10))), smime.Limits{MaxCertificateBytes: 200 << 10}},
		"certificates":       {signed(p.alice.signer(), smime.WithExtraCertificates(many...)), smime.Limits{MaxCertificates: 300}},
		"certificates, size": {signed(p.alice.signer(), smime.WithExtraCertificates(heavy...)), smime.Limits{MaxCertificateTotalBytes: 2 << 20}},
		"attributes":         {signed(attributes), smime.Limits{MaxAttributeBytes: -1}},
		"opaque":             {signed(p.alice.signer(), smime.Opaque(), smime.WithExtraCertificates(stranger(2, 101<<10))), smime.Limits{MaxCertificateBytes: -1}},
	} {
		r := open(t, c.message)
		if l := r.Layers[0]; l.Status != smime.StatusLimitExceeded || len(l.Signers) != 0 || r.Verify() == nil {
			t.Error(name, l.Status, len(l.Signers))
		}
		if r := open(t, c.message, smime.WithLimits(c.raised)); r.Verify() != nil {
			t.Error(name, "raised:", r.Layers[0].Status, r.Verify())
		}
	}
	// The content is not what is bounded.
	if r := open(t, signed(p.alice.signer(), smime.WithExtraCertificates(small))); r.Verify() != nil {
		t.Error(r.Verify())
	}
	if r := open(t, sign(t, big, p.alice)); r.Verify() != nil {
		t.Error("large content:", r.Verify())
	}
}

func TestCarriedRevocationLimit(t *testing.T) {
	p := pki()
	der := must2(x509.CreateRevocationList(rand.Reader, &x509.RevocationList{Number: big.NewInt(1),
		ThisUpdate: time.Now(), NextUpdate: time.Now().Add(time.Hour)},
		&x509.Certificate{Subject: pkix.Name{CommonName: "Stranger"}, SubjectKeyId: []byte{1}, KeyUsage: x509.KeyUsageCRLSign},
		p.mallory.key))
	data := must2(cms.SignBytes([]byte(plain), []cms.Signer{p.alice.signer()},
		&cms.SignOptions{CRLs: slices.Repeat([][]byte{der}, 33)}))
	r := open(t, "Content-Type: application/pkcs7-mime; smime-type=signed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n"+b64(data))
	if l := r.Layers[0]; l.Status != smime.StatusLimitExceeded || len(l.Signers) != 0 {
		t.Error(l.Status, len(l.Signers))
	}
}

func TestPKCS1v15KeyTransport(t *testing.T) {
	p := pki()
	m := encrypt(t, plain, p.alice, smime.WithPKCS1v15KeyTransport(), smime.WithCipher(policy.AES256GCM))
	keys := smime.WithDecryptionKeys(p.alice.opener())
	if r := open(t, m, keys); r.Layers[0].Status != smime.StatusDecrypted {
		t.Fatal(r.Layers[0].Status, r.Layers[0].Err)
	}
	if r := open(t, m, keys, smime.RefusePKCS1v15()); r.Layers[0].Status == smime.StatusDecrypted {
		t.Error("v1.5 was read although refused")
	}
	// The default is OAEP.
	oaep := encrypt(t, plain, p.alice)
	if r := open(t, oaep, keys, smime.RefusePKCS1v15()); r.Layers[0].Status != smime.StatusDecrypted {
		t.Error(r.Layers[0].Status, r.Layers[0].Err)
	}
	if _, err := smime.Encrypt(parse(t, plain), []*x509.Certificate{p.alice.cert}, smime.WithPKCS1v15KeyTransport(), smime.WithOAEPHash(5)); err == nil {
		t.Error("an OAEP hash with v1.5")
	}

	// A wrong key block and altered content look the same.
	parsed := parse(t, m)
	der := must2(io.ReadAll(must(parsed.Root.Content().Open())))
	ed := must2(cms.ParseAuthEnvelopedData(der, policy.Limits{}))
	at := bytes.Index(der, ed.Recipients[0].EncryptedKeys[0])
	if at < 0 {
		t.Fatal("no encrypted key")
	}
	seen := map[string]bool{}
	for _, i := range []int{at, at + 100, len(der) - 1, len(der) - 30} {
		bad := slices.Clone(der)
		bad[i] ^= 1
		if err := parsed.Root.SetContent(bytesContent(bad), eml.EncodingBase64); err != nil {
			t.Fatal(err)
		}
		r := open(t, text(t, parsed), keys)
		l := r.Layers[0]
		if l.Status != smime.StatusDecryptionFailed || r.Content != nil {
			t.Fatal(i, l.Status, l.Err)
		}
		seen[l.Err.Error()+smime.StatusHTML(r)] = true
	}
	if len(seen) != 1 {
		t.Error(seen)
	}
}
