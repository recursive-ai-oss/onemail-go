package smime

import (
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"slices"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
)

type encryptConfig struct {
	cipher policy.Algorithm
	oaep   crypto.Hash
	sha1   bool
	policy *policy.Policy
	pkcs1  bool
}

// EncryptOption configures [Encrypt].
type EncryptOption func(*encryptConfig)

// WithCipher sets the content cipher. The default is AES-256-CBC, which every
// S/MIME client reads and which does not detect alteration; AES-256-GCM
// ([policy.AES256GCM]) does, and makes an authEnveloped-data message that older
// clients cannot read. Triple DES and RC2 are never written.
func WithCipher(a policy.Algorithm) EncryptOption { return func(c *encryptConfig) { c.cipher = a } }

// WithOAEPHash sets the hash of RSAES-OAEP. The default is SHA-256. SHA-1 also
// needs [AllowSHA1OAEP], and MD5 is never written.
func WithOAEPHash(h crypto.Hash) EncryptOption { return func(c *encryptConfig) { c.oaep = h } }

// WithPKCS1v15KeyTransport writes RSA PKCS #1 v1.5 key transport in place of
// RSAES-OAEP (RFC 8551 section 2.3), for recipients that can read nothing else.
// Use it only for them: a recipient that shows, by an error or by its timing,
// whether the padding was right can be made to decrypt the content key for an
// attacker (Bleichenbacher's attack). It changes nothing for elliptic-curve
// recipients, cannot be combined with [WithOAEPHash], and [policy.Strict]
// refuses it.
func WithPKCS1v15KeyTransport() EncryptOption { return func(c *encryptConfig) { c.pkcs1 = true } }

// AllowSHA1OAEP lets [WithOAEPHash] write RSAES-OAEP with SHA-1, for readers
// that know no other. It is always read: it is what RSAES-OAEP parameters mean
// when they name no hash (RFC 4055 section 4.1).
func AllowSHA1OAEP() EncryptOption { return func(c *encryptConfig) { c.sha1 = true } }

// WithEncryptionPolicy sets which algorithms and keys may encrypt. The default
// is [policy.Standard]; [policy.Strict] refuses CBC.
func WithEncryptionPolicy(p *policy.Policy) EncryptOption {
	return func(c *encryptConfig) { c.policy = p }
}

// ErrBccRecipient is the error of [Encrypt] for a message with Bcc recipients
// when a certificate that would be listed for everybody names none of the
// addresses everybody may see.
var ErrBccRecipient = errors.New("smime: a certificate may be a Bcc recipient's: encrypt a separate message for each")

func checkBcc(m *eml.Message, recipients []*x509.Certificate) error {
	headers := []*eml.Header{&m.Root.Header}
	if in := signedHeaders(m); in != m.Root {
		headers = append(headers, &in.Header)
	}
	visible, hidden := sender.Recipients(headers...)
	if !hidden {
		return nil
	}
	for _, c := range recipients {
		names := certificateAddresses(&cms.SignerResult{Certificate: c})
		if !slices.ContainsFunc(names, func(a string) bool { return visible[lower(a)] }) {
			return ErrBccRecipient
		}
	}
	return nil
}

// Encrypt encrypts a message to the holders of the recipients' certificates and
// returns a new one; m is not changed. RSA recipients get RSAES-OAEP key
// transport, unless [WithPKCS1v15KeyTransport] says otherwise, and
// elliptic-curve ones key agreement. The certificates are not validated: whether to trust them is the
// caller's decision.
//
// What is encrypted is the MIME entity of m, in the canonical form [Sign]
// describes. The other header fields, the subject among them, stay readable on
// the outside. Recipients are not read from them; add the sender's certificate
// to keep a copy readable. To sign and encrypt, encrypt the result of Sign.
//
// Every recipient can read the list of certificates the message was encrypted
// to (their issuers and serial numbers), so a hidden recipient needs a message
// of their own. Bcc and Resent-Bcc fields are left out of the new message. When
// m has them and there is more than one certificate, each certificate must name
// an address of From, Sender, To or Cc, or the error is [ErrBccRecipient]: call
// Encrypt once for those, and once per Bcc recipient with that certificate
// alone. After [Sign], which removes Bcc, that check cannot be made: split the
// recipients yourself.
func Encrypt(m *eml.Message, recipients []*x509.Certificate, opts ...EncryptOption) (*eml.Message, error) {
	cfg := encryptConfig{cipher: policy.AES256CBC}
	for _, o := range opts {
		o(&cfg)
	}
	if len(recipients) == 0 {
		return nil, errors.New("smime: no recipient")
	}
	if cfg.oaep == crypto.SHA1 && !cfg.sha1 {
		return nil, errors.New("smime: RSAES-OAEP with SHA-1 is written only with AllowSHA1OAEP")
	}
	if cfg.pkcs1 && cfg.oaep != 0 {
		return nil, errors.New("smime: PKCS #1 v1.5 key transport has no OAEP hash")
	}
	to := make([]cms.Recipient, len(recipients))
	for i, c := range recipients {
		if c == nil {
			return nil, errors.New("smime: a recipient has no certificate")
		}
		to[i] = cms.Recipient{Certificate: c, OAEPHash: cfg.oaep}
		_, isRSA := c.PublicKey.(*rsa.PublicKey)
		to[i].PKCS1v15 = cfg.pkcs1 && isRSA
	}
	headers, entity, err := canonical(m)
	if err != nil {
		return nil, err
	}
	if len(recipients) > 1 {
		if err := checkBcc(m, recipients); err != nil {
			return nil, err
		}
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
