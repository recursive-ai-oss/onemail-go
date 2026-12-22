package smime

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
)

type signConfig struct {
	opaque          bool
	certs           []*x509.Certificate
	noCapabilities  bool
	noKeyPreference bool
	pkcs1v15        bool
	signingTime     time.Time
	boundary        string
	policy          *policy.Policy
}

// SignOption configures [Sign].
type SignOption func(*signConfig)

// Opaque writes application/pkcs7-mime with the content inside the signature,
// which mail gateways cannot damage but only S/MIME readers can show. The
// default is multipart/signed.
func Opaque() SignOption { return func(c *signConfig) { c.opaque = true } }

// WithPKCS1v15Signatures makes RSA signers sign with RSA PKCS #1 v1.5 and
// SHA-256 (or the signer's digest) in place of RSASSA-PSS. Use it when a
// recipient cannot verify RSASSA-PSS (RFC 8551 section 2.2 requires readers to
// verify v1.5 and only recommends PSS), or when a signing key held
// in a token or service cannot make PSS signatures. What it gives up is the
// security proof of PSS and its salt: v1.5 signatures are not broken, but have
// no such proof, and verifiers that check their padding carelessly have been
// forged against. A signer with [cms.Signer.PSS] set, or with an
// RSASSA-PSS key, still signs with PSS.
func WithPKCS1v15Signatures() SignOption { return func(c *signConfig) { c.pkcs1v15 = true } }

// WithExtraCertificates carries further certificates, such as the
// intermediates a reader needs to build a chain.
func WithExtraCertificates(certs ...*x509.Certificate) SignOption {
	return func(c *signConfig) { c.certs = append(c.certs, certs...) }
}

// WithoutCapabilities leaves out the SMIMECapabilities attribute.
func WithoutCapabilities() SignOption { return func(c *signConfig) { c.noCapabilities = true } }

// WithoutKeyPreference leaves out the encryption key preference attribute.
func WithoutKeyPreference() SignOption { return func(c *signConfig) { c.noKeyPreference = true } }

// WithSigningTime writes the signing-time attribute. No time is written by
// default.
func WithSigningTime(t time.Time) SignOption { return func(c *signConfig) { c.signingTime = t } }

// WithBoundary sets the boundary of a multipart/signed. The default is random.
// A boundary that occurs in the signed content is an error.
func WithBoundary(b string) SignOption { return func(c *signConfig) { c.boundary = b } }

// WithSigningPolicy sets which algorithms and keys may sign. The default is
// [policy.Standard]. SHA-1 and MD5 signatures are never written.
func WithSigningPolicy(p *policy.Policy) SignOption { return func(c *signConfig) { c.policy = p } }

// Sign signs a message and returns a new one; m is not changed.
//
// What is signed is the MIME entity of m: its Content-* header fields and its
// body, brought into canonical form (RFC 8551 section 3.1.1): CRLF line
// endings, and parts that are not 7-bit re-encoded. The other header fields,
// From and Subject among them, stay on the outside of the new message and are
// NOT signed. To sign them too, sign a message/rfc822 entity made with
// [eml.NewMessagePart].
//
// Bcc and Resent-Bcc fields are left out of the new message, and of the message
// inside a message/rfc822 entity. Take the envelope recipients from m.
//
// Each signer needs a certificate and its key. An RSA signer signs with
// RSASSA-PSS, whatever [cms.Signer.PSS] says, unless
// [WithPKCS1v15Signatures] is given. Unless a signer already has
// them, or signs without signed attributes, the SMIMECapabilities and, when
// its certificate can receive encrypted mail, the encryption key preference
// attributes are added (RFC 8551 section 2.5).
func Sign(m *eml.Message, signers []cms.Signer, opts ...SignOption) (*eml.Message, error) {
	var cfg signConfig
	for _, o := range opts {
		o(&cfg)
	}
	if len(signers) == 0 {
		return nil, errors.New("smime: no signer")
	}
	headers, entity, err := canonical(m)
	if err != nil {
		return nil, err
	}
	signers = slices.Clone(signers)
	for i := range signers {
		if signers[i].Certificate == nil {
			return nil, errors.New("smime: a signer has no certificate")
		}
		// A false PSS field cannot say whether v1.5 was wanted, so it is asked
		// for by name instead.
		if _, isRSA := signers[i].Certificate.PublicKey.(*rsa.PublicKey); isRSA && !cfg.pkcs1v15 {
			signers[i].PSS = true
		}
		if err := addAttributes(&signers[i], cfg); err != nil {
			return nil, err
		}
	}
	signature, err := cms.SignBytes(entity, signers, &cms.SignOptions{
		Detached:      !cfg.opaque,
		Certificates:  cfg.certs,
		SigningTime:   cfg.signingTime,
		NoSigningTime: cfg.signingTime.IsZero(),
		Policy:        cfg.policy,
	})
	if err != nil {
		return nil, err
	}
	if cfg.opaque {
		return pkcs7Message(headers, "signed-data", signature)
	}
	micalg, err := cms.MICAlg(signers...)
	if err != nil {
		return nil, err
	}
	if strings.Contains(micalg, ",") {
		micalg = `"` + micalg + `"`
	}
	boundary := cfg.boundary
	if boundary == "" {
		for boundary == "" || bytes.Contains(entity, []byte("--"+boundary)) {
			var random [18]byte
			rand.Read(random[:])
			boundary = "smime-" + hex.EncodeToString(random[:])
		}
	} else if !validBoundary(boundary) {
		return nil, errors.New("smime: not a boundary of RFC 2046 section 5.1.1")
	} else if bytes.Contains(entity, []byte("--"+boundary)) {
		return nil, eml.ErrBoundaryInContent
	}
	out := bytes.NewBuffer(headers)
	out.WriteString("MIME-Version: 1.0\r\nContent-Type: multipart/signed; protocol=\"application/pkcs7-signature\";\r\n micalg=" +
		micalg + "; boundary=\"" + boundary + "\"\r\n\r\n--" + boundary + "\r\n")
	out.Write(entity)
	out.WriteString("\r\n--" + boundary + "\r\nContent-Type: application/pkcs7-signature; name=\"smime.p7s\"\r\n" +
		"Content-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=\"smime.p7s\"\r\n\r\n")
	writeBase64(out, signature)
	out.WriteString("--" + boundary + "--\r\n")
	return eml.Parse(out.Bytes())
}

func validBoundary(b string) bool {
	if len(b) == 0 || len(b) > 70 || strings.HasSuffix(b, " ") {
		return false
	}
	for _, c := range []byte(b) {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("'()+_,-./:=? ", c) >= 0) {
			return false
		}
	}
	return true
}

func writeBase64(w *bytes.Buffer, data []byte) {
	s := base64.StdEncoding.EncodeToString(data)
	for len(s) > 0 {
		n := min(len(s), 76)
		w.WriteString(s[:n])
		w.WriteString("\r\n")
		s = s[n:]
	}
}

// pkcs7Message wraps a CMS message (RFC 8551 section 3.2).
func pkcs7Message(headers []byte, smimeType string, data []byte) (*eml.Message, error) {
	out := bytes.NewBuffer(headers)
	out.WriteString("MIME-Version: 1.0\r\nContent-Type: application/pkcs7-mime; smime-type=" + smimeType +
		";\r\n name=\"smime.p7m\"\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"smime.p7m\"\r\n\r\n")
	writeBase64(out, data)
	return eml.Parse(out.Bytes())
}

// The AES content ciphers announced, in order of preference (RFC 8551
// section 2.5.2).
var capabilities = []struct{ ID asn1.ObjectIdentifier }{
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 46}},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 6}},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}},
	{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}},
}

func addAttributes(s *cms.Signer, cfg signConfig) error {
	if s.NoSignedAttributes {
		return nil
	}
	s.SignedAttributes = slices.Clone(s.SignedAttributes)
	add := func(t asn1.ObjectIdentifier, value any, params string) error {
		if slices.ContainsFunc(s.SignedAttributes, func(a cms.Attribute) bool { return a.Type.Equal(t) }) {
			return nil
		}
		der, err := asn1.MarshalWithParams(value, params)
		if err != nil {
			return err
		}
		s.SignedAttributes = append(s.SignedAttributes, cms.Attribute{Type: t, Values: [][]byte{der}})
		return nil
	}
	if !cfg.noCapabilities {
		if err := add(oidCapabilities, capabilities, ""); err != nil {
			return err
		}
	}
	if cert := s.Certificate; !cfg.noKeyPreference && canReceive(cert) {
		// SMIMEEncryptionKeyPreference, the issuerAndSerialNumber choice
		// (RFC 8551 section 2.5.3).
		id := struct {
			Issuer asn1.RawValue
			Serial *big.Int
		}{asn1.RawValue{FullBytes: cert.RawIssuer}, cert.SerialNumber}
		return add(oidKeyPreference, id, "tag:0")
	}
	return nil
}

func canReceive(c *x509.Certificate) bool {
	var usage x509.KeyUsage
	switch c.PublicKey.(type) {
	case *rsa.PublicKey:
		usage = x509.KeyUsageKeyEncipherment
	case *ecdsa.PublicKey:
		usage = x509.KeyUsageKeyAgreement
	default:
		return false
	}
	return c.KeyUsage == 0 || c.KeyUsage&usage != 0
}
