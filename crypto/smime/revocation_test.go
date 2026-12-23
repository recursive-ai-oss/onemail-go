package smime_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	ocpkix "recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/pkix/validate"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/smime"
)

// chain is a root, an authority under it and a signer under that, with the
// lists of both authorities. The one in the middle travels with a signature.
type chain struct {
	root, middle *x509.Certificate
	leaf         identity
	// rootList covers the authority, list the signer; true revokes.
	rootList, list func(revoke bool, extra ...pkix.Extension) *ocpkix.CRL
}

func newChain(t *testing.T) chain {
	key := func() *ecdsa.PrivateKey { return must2(ecdsa.GenerateKey(elliptic.P256(), rand.Reader)) }
	issue := func(serial int64, tmpl *x509.Certificate, parent identity, k *ecdsa.PrivateKey) identity {
		tmpl.SerialNumber = big.NewInt(serial)
		tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
		p, signer := parent.cert, parent.key
		if p == nil {
			p, signer = tmpl, k
		}
		der := must2(x509.CreateCertificate(rand.Reader, tmpl, p, &k.PublicKey, signer))
		return identity{must2(x509.ParseCertificate(der)), k}
	}
	authority := func(name string) *x509.Certificate {
		return &x509.Certificate{Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
			KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	}
	root := issue(1, authority("Root"), identity{}, key())
	middle := issue(2, authority("Middle"), root, key())
	leaf := issue(3, &x509.Certificate{Subject: pkix.Name{CommonName: "Alice"}, EmailAddresses: []string{"alice@example.org"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}}, middle, key())
	list := func(by identity, serial int64) func(bool, ...pkix.Extension) *ocpkix.CRL {
		return func(revoke bool, extra ...pkix.Extension) *ocpkix.CRL {
			tmpl := &x509.RevocationList{Number: big.NewInt(1), ThisUpdate: time.Now().Add(-time.Minute),
				NextUpdate: time.Now().Add(time.Hour), ExtraExtensions: extra}
			if revoke {
				tmpl.RevokedCertificateEntries = []x509.RevocationListEntry{
					{SerialNumber: big.NewInt(serial), RevocationTime: time.Now().Add(-time.Minute)}}
			}
			return must2(ocpkix.ParseCRL(must2(x509.CreateRevocationList(rand.Reader, tmpl, by.cert, by.key)), nil))
		}
	}
	return chain{root.cert, middle.cert, leaf, list(root, 2), list(middle, 3)}
}

func TestRevocation(t *testing.T) {
	c := newChain(t)
	signed := sign(t, plain, c.leaf, smime.WithExtraCertificates(c.middle))
	bothGood := smime.WithCRLs(c.rootList(false), c.list(false))
	unread := pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 3}, Critical: true, Value: []byte{5, 0}}
	scope := smime.WithRevocation
	type opts = []smime.OpenOption
	for _, tc := range []struct {
		name   string
		opts   opts
		status cms.RevocationStatus
		layer  smime.Status
		says   string
	}{
		{"no data", nil, cms.RevocationUnknown, smime.StatusValid, "was not checked"},
		{"all required", opts{scope(validate.RequireAll)}, cms.RevocationUnknown, smime.StatusRevocationUnknown, "could not be checked"},
		{"end required", opts{scope(validate.RequireEndEntity)}, cms.RevocationUnknown, smime.StatusRevocationUnknown, "could not be checked"},
		{"none required", opts{scope(validate.RequireNone)}, cms.RevocationUnknown, smime.StatusValid, "was not checked"},
		{"end known, end required", opts{scope(validate.RequireEndEntity), smime.WithCRLs(c.list(false))}, cms.RevocationUnknown, smime.StatusValid, "could not be determined"},
		{"end known, all required", opts{scope(validate.RequireAll), smime.WithCRLs(c.list(false))}, cms.RevocationUnknown, smime.StatusRevocationUnknown, "could not be checked"},
		{"good", opts{bothGood, scope(validate.RequireAll)}, cms.RevocationGood, smime.StatusValid, "has not been revoked"},
		{"signer revoked", opts{smime.WithCRLs(c.list(true))}, cms.RevocationRevoked, smime.StatusUntrustedChain, "has been revoked"},
		{"authority revoked", opts{smime.WithCRLs(c.rootList(true))}, cms.RevocationRevoked, smime.StatusUntrustedChain, "has been revoked"},
		{"authority revoked, none required", opts{smime.WithCRLs(c.rootList(true)), scope(validate.RequireNone)}, cms.RevocationRevoked, smime.StatusUntrustedChain, "has been revoked"},
		{"revoked, untrusted allowed", opts{smime.WithCRLs(c.list(true)), smime.AllowUntrustedSigner()}, cms.RevocationRevoked, smime.StatusUntrustedChain, "has been revoked"},
		{"unreadable list", opts{smime.WithCRLs(c.list(false, unread))}, cms.RevocationUnknown, smime.StatusRevocationUnknown, "could not be checked"},
		{"unreadable list, none required", opts{smime.WithCRLs(c.list(false, unread)), scope(validate.RequireNone)}, cms.RevocationUnknown, smime.StatusRevocationUnknown, "could not be checked"},
	} {
		r, err := smime.Open(parse(t, signed), append(tc.opts, smime.WithRoots(c.root))...)
		if err != nil {
			t.Fatal(err)
		}
		h := smime.StatusHTML(r)
		s, l, verdict := r.Signers[0], r.Layers[0], r.Verify()
		ok := tc.layer == smime.StatusValid
		if s.Revocation != tc.status || l.Status != tc.layer || (verdict == nil) != ok || s.Trusted != ok || !strings.Contains(h, tc.says) {
			t.Errorf("%s: %v, %s, %v, %s", tc.name, s.Revocation, l.Status, verdict, h)
		}
		unchecked := tc.layer == smime.StatusRevocationUnknown
		if errors.Is(verdict, validate.ErrRevocationUnknown) != unchecked || errors.Is(verdict, smime.ErrRevocationUnknown) != unchecked {
			t.Errorf("%s: %v", tc.name, verdict)
		}
		if unchecked && (s.Status != tc.layer || r.Content == nil || r.SignersTrusted() || !strings.Contains(h, `data-level="warning"`) ||
			strings.Contains(h, "not trusted") || strings.Contains(h, "is valid") || strings.Contains(h, "has been revoked.")) {
			t.Errorf("%s: %s, %s", tc.name, s.Status, h)
		}
	}

	// The signature stands for a caller that judges the certificate itself.
	r := must2(smime.Open(parse(t, signed), smime.WithRoots(c.root), scope(validate.RequireAll), smime.AllowUntrustedSigner()))
	if !r.Layers[0].OK() || r.Signers[0].Trusted || !errors.Is(r.Verify(), validate.ErrRevocationUnknown) {
		t.Error(r.Layers[0].Status, r.Verify())
	}
}

// Of two signers, the one with the worse fault is what is reported.
func TestRevocationUnknownBesideAWorseFault(t *testing.T) {
	c := newChain(t)
	stranger := pki().alice // of another root
	for _, who := range [][]identity{{c.leaf, stranger}, {stranger, c.leaf}} {
		m := must2(smime.Sign(parse(t, plain), []cms.Signer{who[0].signer(), who[1].signer()},
			smime.WithExtraCertificates(c.middle)))
		r := must2(smime.Open(parse(t, text(t, m)), smime.WithRoots(c.root), smime.WithRevocation(validate.RequireAll)))
		var got []smime.Status
		for _, s := range r.Signers {
			got = append(got, s.Status)
		}
		slices.Sort(got)
		if !slices.Equal(got, []smime.Status{smime.StatusRevocationUnknown, smime.StatusUntrustedChain}) {
			t.Error(got)
		}
		if r.Layers[0].Status != smime.StatusUntrustedChain || !errors.Is(r.Verify(), smime.ErrUntrusted) ||
			errors.Is(r.Verify(), validate.ErrRevocationUnknown) {
			t.Error(r.Layers[0].Status, r.Verify())
		}
	}
}

// CBC opens unless authentication is required, and says it is not
// authenticated.
func TestCBCByDefault(t *testing.T) {
	p := pki()
	for cipher, authenticated := range map[policy.Algorithm]bool{policy.AES256CBC: false, policy.AES256GCM: true} {
		m := encrypt(t, plain, p.alice, smime.WithCipher(cipher))
		keys := smime.WithDecryptionKeys(p.alice.opener())
		if l := open(t, m, keys).Layers[0]; l.Status != smime.StatusDecrypted || l.Authenticated != authenticated {
			t.Error(cipher, l.Status, l.Authenticated, l.Err)
		}
		r := open(t, m, keys, smime.RequireAuthentication())
		if opened := r.Layers[0].Status == smime.StatusDecrypted; opened != authenticated || (r.Content != nil) != authenticated {
			t.Error(cipher, r.Layers[0].Status, r.Layers[0].Err)
		}
	}
}
