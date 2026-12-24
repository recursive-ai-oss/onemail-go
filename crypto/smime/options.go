package smime

import (
	"crypto/x509"
	"math"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/pkix"
	"recursiveai.org/go/onecrypto/pkix/validate"
	"recursiveai.org/go/onecrypto/policy"
)

// Limits bounds what opening a message may cost. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// MaxDepth is the most layers opened. Default 8; never more than 64.
	MaxDepth int
	// MaxContentBytes is the most content the layers may hold together,
	// decrypted and decompressed content and signed parts included. Default
	// 256 MiB; see MaxDecompressionRatio for the bound on short messages. Content
	// that is decrypted or decompressed is held once; a layer signed inside
	// another is copied to be read.
	MaxContentBytes int64
	// MaxDecompressionRatio bounds the content of all layers together by the
	// size of the message's outermost protected part: at most this many bytes
	// for each of its bytes, so that a short message cannot make a huge one.
	// The first 32 MiB are allowed whatever the size. Default 200; a negative
	// value leaves MaxContentBytes alone to bound the content.
	MaxDecompressionRatio int
	// MaxSigners is the most signers of all layers together. Default 64.
	MaxSigners int
	// MaxCertificates is the most certificates one layer carries. Default 256.
	MaxCertificates int
	// MaxCertificateBytes is the largest certificate a layer carries. Default
	// 100 KiB.
	MaxCertificateBytes int
	// MaxCertificateTotalBytes is the most the certificates of one layer may
	// take together. Default 1 MiB.
	MaxCertificateTotalBytes int
	// MaxRevocationItems is the most revocation lists and OCSP responses one
	// layer carries. Default 32.
	MaxRevocationItems int
	// MaxRevocationBytes is the most they may take together. Default 4 MiB.
	MaxRevocationBytes int
	// MaxAttributeBytes is the most the signed and unsigned attributes of the
	// signers of one layer may take together. Default 256 KiB.
	MaxAttributeBytes int
	// MaxRecipients is the most recipients of one layer. Default 1024.
	MaxRecipients int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxDepth: defaultDepth, MaxContentBytes: defaultContent, MaxDecompressionRatio: 1000,
		MaxSigners: 64, MaxCertificates: defaultCertificates, MaxRecipients: 1024,
		MaxCertificateBytes: defaultCertificateBytes, MaxCertificateTotalBytes: defaultCertificateTotal,
		MaxRevocationItems: defaultRevocationItems, MaxRevocationBytes: defaultRevocationBytes,
		MaxAttributeBytes: defaultAttributeBytes}
}

const (
	defaultDepth   = 8
	hardDepth      = 64
	defaultContent = 256 << 20
	unlimited      = math.MaxInt32

	// Verifying costs what certificates, revocation data and attributes make
	// it cost, not what the content weighs, so these are bounded apart.
	defaultCertificates     = 256
	defaultCertificateBytes = 100 << 10
	defaultCertificateTotal = 1 << 20
	defaultRevocationItems  = 32
	defaultRevocationBytes  = 4 << 20
	defaultAttributeBytes   = 256 << 10
)

func pick[T int | int64](v, def, none T) T {
	switch {
	case v > 0:
		return v
	case v < 0:
		return none
	}
	return def
}

func (l Limits) depth() int { return min(pick(l.MaxDepth, defaultDepth, hardDepth), hardDepth) }

func (l Limits) signers() int { return pick(l.MaxSigners, 64, unlimited) }

func (l Limits) content() int64 { return pick(l.MaxContentBytes, defaultContent, 1<<62) }

// policy returns a copy of p, or of the standard policy, with these limits.
func (l Limits) policy(p *policy.Policy) *policy.Policy {
	if p == nil {
		p = policy.Standard()
	}
	p = p.Clone()
	content := l.content()
	p.Limits.MaxContentSize = content
	p.Limits.MaxDecompressedSize = content
	p.Limits.MaxDecompressionRatio = 0
	p.Limits.MaxSigners = l.signers()
	p.Limits.MaxCertificates = pick(l.MaxCertificates, defaultCertificates, unlimited)
	p.Limits.MaxCertificateSize = pick(l.MaxCertificateBytes, defaultCertificateBytes, unlimited)
	p.Limits.MaxRecipients = pick(l.MaxRecipients, 1024, unlimited)
	return p
}

type openConfig struct {
	roots, intermediates, signerCerts []*x509.Certificate
	at                                time.Time
	policy                            *policy.Policy
	untrusted                         bool
	keys                              []cms.RecipientKey
	legacy, refusePKCS1, requireAuth  bool
	limits                            Limits
	crls                              []*pkix.CRL
	ocsp                              []*pkix.OCSPBasicResponse
	revocation                        validate.Scope
	// revocationRequired records that WithRevocation was used: the zero
	// scope asks for the most.
	revocationRequired bool
}

// OpenOption configures [Open] and [OpenMAPI].
type OpenOption func(*openConfig)

// WithRoots gives the trust anchors. Without one no signer is trusted: the
// system's certificate store is never used. A certificate known to be revoked,
// anywhere in the chain, is never trusted. A chain whose status no revocation
// data settles still is, unless [WithRevocation] is given: see also
// [WithCRLs].
func WithRoots(certs ...*x509.Certificate) OpenOption {
	return func(c *openConfig) { c.roots = append(c.roots, certs...) }
}

// WithIntermediates gives certificates that may complete a chain, besides those
// the message carries. They are not trusted by being here.
func WithIntermediates(certs ...*x509.Certificate) OpenOption {
	return func(c *openConfig) { c.intermediates = append(c.intermediates, certs...) }
}

// WithCRLs gives revocation lists to check certificate chains with, beside what
// the message carries. Nothing is ever fetched. [SignerResult.Revocation] says
// what was found.
func WithCRLs(lists ...*pkix.CRL) OpenOption {
	return func(c *openConfig) { c.crls = append(c.crls, lists...) }
}

// WithOCSPResponses gives OCSP responses, used as the lists of [WithCRLs] are.
func WithOCSPResponses(responses ...*pkix.OCSPBasicResponse) OpenOption {
	return func(c *openConfig) { c.ocsp = append(c.ocsp, responses...) }
}

// WithRevocation says which certificates of a chain must have a known
// revocation status for the signer to be trusted. A signer for which only that
// is missing has [StatusRevocationUnknown]. Without this option a chain of
// unknown status is trusted, and [SignerResult.Revocation] says that it is
// unknown. [validate.RequireNone] requires no data. Whatever the scope, and
// without the option too, a certificate known to be revoked is never trusted,
// and revocation data that is given but cannot be processed leaves the status
// unknown and the signer not trusted.
func WithRevocation(s validate.Scope) OpenOption {
	return func(c *openConfig) { c.revocation, c.revocationRequired = s, true }
}

// WithSignerCertificates gives candidates for signer certificates a message
// does not carry.
func WithSignerCertificates(certs ...*x509.Certificate) OpenOption {
	return func(c *openConfig) { c.signerCerts = append(c.signerCerts, certs...) }
}

// WithTime sets the instant at which certificates and algorithms are judged.
// The default is now. The signing time a message claims is never used.
func WithTime(t time.Time) OpenOption { return func(c *openConfig) { c.at = t } }

// WithPolicy sets which algorithms and keys are accepted. The default is
// [policy.Standard], which refuses MD5 and flags SHA-1. The policy's limits are
// replaced by those of [WithLimits].
func WithPolicy(p *policy.Policy) OpenOption { return func(c *openConfig) { c.policy = p } }

// AllowUntrustedSigner lets a signed layer with a sound signature succeed
// without a trusted certificate, for callers that judge the certificate
// themselves. A certificate known to be revoked still fails. [SignerResult.Trusted] stays false and [Result.Verify] still
// fails.
func AllowUntrustedSigner() OpenOption { return func(c *openConfig) { c.untrusted = true } }

// WithDecryptionKeys gives the keys to decrypt with. Set the certificate of a
// private key so that its recipient entry is found.
//
// Do not let a sender learn whether a message failed to decrypt, by a reply, a
// bounce, a delivery or read receipt, a fetch of remote content or how long any
// of these took. CBC content, which most mail uses, is not authenticated: a
// sender who learns this can probe, one altered message at a time, what
// encrypted content holds or, with RSA PKCS #1 v1.5 key transport, the content
// key itself. [RequireAuthentication] and [RefusePKCS1v15] refuse those.
//
// An RSA key held in a token or key service (a crypto.Decrypter that is not an
// *rsa.PrivateKey) also needs [cms.RecipientKey.StandInSecret] to read PKCS #1
// v1.5: at least 16 random bytes, kept secret, and the same in every process
// and after every restart that uses the key. It makes the content key used when
// the padding is wrong. Were it not fixed, a sender who has one message
// decrypted by two servers, or before and after a restart, and sees whether
// each failed, would learn whether the padding was right (Bleichenbacher's
// attack). Without the secret such a key is not used on a message with v1.5,
// and the layer fails with [ErrNoStandInSecret]. An *rsa.PrivateKey needs
// none. A Decrypter must report bad padding as an error: one that returns
// random bytes of its own, as a wrapper passing calls to an *rsa.PrivateKey
// does, or whose timing shows the padding, stays open to the attack whatever
// the secret, and needs [RefusePKCS1v15].
func WithDecryptionKeys(keys ...cms.RecipientKey) OpenOption {
	return func(c *openConfig) { c.keys = append(c.keys, keys...) }
}

// AllowLegacyCiphers reads content encrypted with Triple DES or RC2.
func AllowLegacyCiphers() OpenOption { return func(c *openConfig) { c.legacy = true } }

// RefusePKCS1v15 refuses RSA PKCS #1 v1.5 key transport, which is read by
// default because much mail uses it (RFC 8551 section 2.3). A recipient that
// lets senders observe whether decryption failed should refuse it.
func RefusePKCS1v15() OpenOption { return func(c *openConfig) { c.refusePKCS1 = true } }

// RequireAuthentication refuses CBC content, which cannot show that it was not
// altered.
func RequireAuthentication() OpenOption { return func(c *openConfig) { c.requireAuth = true } }

// WithLimits replaces the default limits.
func WithLimits(l Limits) OpenOption { return func(c *openConfig) { c.limits = l } }
