package smime

import (
	"crypto"
	"crypto/x509"
	"errors"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
)

type encryptConfig struct {
	cipher policy.Algorithm
	oaep   crypto.Hash
	policy *policy.Policy
}

// EncryptOption configures [Encrypt].
type EncryptOption func(*encryptConfig)

// WithCipher sets the content cipher. The default is AES-256-CBC, which every
// S/MIME client reads and which does not detect alteration; AES-256-GCM
// ([policy.AES256GCM]) does, and makes an authEnveloped-data message that older
// clients cannot read. Triple DES and RC2 are never written.
func WithCipher(a policy.Algorithm) EncryptOption { return func(c *encryptConfig) { c.cipher = a } }

// WithOAEPHash sets the hash of RSAES-OAEP. The default is SHA-256.
func WithOAEPHash(h crypto.Hash) EncryptOption { return func(c *encryptConfig) { c.oaep = h } }

// WithEncryptionPolicy sets which algorithms and keys may encrypt. The default
// is [policy.Standard]; [policy.Strict] refuses CBC.
func WithEncryptionPolicy(p *policy.Policy) EncryptOption {
	return func(c *encryptConfig) { c.policy = p }
}

// Encrypt encrypts a message to the holders of the recipients' certificates and
// returns a new one; m is not changed. RSA recipients get RSAES-OAEP key
// transport and elliptic-curve ones key agreement; PKCS #1 v1.5 is never
// written. The certificates are not validated: whether to trust them is the
// caller's decision.
//
// What is encrypted is the MIME entity of m, in the canonical form [Sign]
// describes. The other header fields, the subject among them, stay readable on
// the outside. Recipients are not read from them; add the sender's certificate
// to keep a copy readable. To sign and encrypt, encrypt the result of Sign.
func Encrypt(m *eml.Message, recipients []*x509.Certificate, opts ...EncryptOption) (*eml.Message, error) {
	cfg := encryptConfig{cipher: policy.AES256CBC}
	for _, o := range opts {
		o(&cfg)
	}
	if len(recipients) == 0 {
		return nil, errors.New("smime: no recipient")
	}
	to := make([]cms.Recipient, len(recipients))
	for i, c := range recipients {
		if c == nil {
			return nil, errors.New("smime: a recipient has no certificate")
		}
		to[i] = cms.Recipient{Certificate: c, OAEPHash: cfg.oaep}
	}
	headers, entity, err := canonical(m)
	if err != nil {
		return nil, err
	}
	data, err := cms.EncryptBytes(entity, to, &cms.EncryptOptions{Cipher: cfg.cipher, Policy: cfg.policy})
	if err != nil {
		return nil, err
	}
	info, err := cms.ParseContentInfo(data, policy.Limits{MaxContentSize: int64(len(data))})
	if err != nil {
		return nil, err
	}
	smimeType := "enveloped-data"
	if info.ContentType.Equal(oidAuthEnvelopedData) {
		smimeType = "authEnveloped-data"
	}
	return pkcs7Message(headers, smimeType, data)
}
