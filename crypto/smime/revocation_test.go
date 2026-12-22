package smime_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	ocpkix "recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/pkix/validate"
	"recursiveai.org/go/onemail/crypto/smime"
)

func TestRevocation(t *testing.T) {
	key := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	caKey, leafKey := key(), key()
	issue := func(tmpl, parent *x509.Certificate, k *ecdsa.PrivateKey) *x509.Certificate {
		tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
		der := must2(x509.CreateCertificate(rand.Reader, tmpl, parent, &k.PublicKey, caKey))
		return must2(x509.ParseCertificate(der))
	}
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "CA"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	ca := issue(caTmpl, caTmpl, caKey)
	leaf := issue(&x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Alice"},
		EmailAddresses: []string{"alice@example.org"}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}}, ca, leafKey)
	list := func(revoked ...x509.RevocationListEntry) *ocpkix.CRL {
		der := must2(x509.CreateRevocationList(rand.Reader, &x509.RevocationList{Number: big.NewInt(1),
			ThisUpdate: time.Now().Add(-time.Minute), NextUpdate: time.Now().Add(time.Hour),
			RevokedCertificateEntries: revoked}, ca, caKey))
		return must2(ocpkix.ParseCRL(der))
	}
	good := list()
	bad := list(x509.RevocationListEntry{SerialNumber: big.NewInt(2), RevocationTime: time.Now().Add(-time.Minute)})
	signed := sign(t, plain, identity{leaf, leafKey})
	for _, c := range []struct {
		name   string
		opts   []smime.OpenOption
		status cms.RevocationStatus
		ok     bool
		says   string
	}{
		{"no data", nil, cms.RevocationUnknown, true, "was not checked"},
		{"no data, required", []smime.OpenOption{smime.WithRevocation(validate.RequireAll)}, cms.RevocationUnknown, false, "not trusted"},
		{"good", []smime.OpenOption{smime.WithCRLs(good), smime.WithRevocation(validate.RequireAll)}, cms.RevocationGood, true, "has not been revoked"},
		{"revoked", []smime.OpenOption{smime.WithCRLs(bad)}, cms.RevocationRevoked, false, "has been revoked"},
		{"revoked, untrusted allowed", []smime.OpenOption{smime.WithCRLs(bad), smime.AllowUntrustedSigner()}, cms.RevocationRevoked, false, "has been revoked"},
	} {
		r, err := smime.Open(parse(t, signed), append(c.opts, smime.WithRoots(ca))...)
		if err != nil {
			t.Fatal(err)
		}
		h := smime.StatusHTML(r)
		if r.Signers[0].Revocation != c.status || r.Layers[0].OK() != c.ok || (r.Verify() == nil) != c.ok || !strings.Contains(h, c.says) {
			t.Errorf("%s: %v, %s, %v, %s", c.name, r.Signers[0].Revocation, r.Layers[0].Status, r.Verify(), h)
		}
	}
}
