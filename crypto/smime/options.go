package smime

import (
	"crypto/x509"
	"math"
	"time"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
)

// Limits bounds what opening a message may cost. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// MaxDepth is the most layers opened. Default 8; never more than 64.
	MaxDepth int
	// MaxContentBytes is the most content the layers may hold together,
	// decrypted and decompressed content and signed parts included. Default
	// 256 MiB. The memory held for that content can be about twice as much.
	MaxContentBytes int64
	// MaxDecompressionRatio is the most output decompression produces per byte
	// of input. Default 1000.
	MaxDecompressionRatio int
	// MaxSigners is the most signers of all layers together. Default 64.
	MaxSigners int
	// MaxCertificates is the most certificates one layer carries. Default 1024.
	MaxCertificates int
	// MaxRecipients is the most recipients of one layer. Default 1024.
	MaxRecipients int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxDepth: defaultDepth, MaxContentBytes: defaultContent, MaxDecompressionRatio: 1000,
		MaxSigners: 64, MaxCertificates: 1024, MaxRecipients: 1024}
}

const (
	defaultDepth   = 8
	hardDepth      = 64
	defaultContent = 256 << 20
	unlimited      = math.MaxInt32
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
	p.Limits.MaxDecompressionRatio = pick(l.MaxDecompressionRatio, 1000, 0)
	p.Limits.MaxSigners = l.signers()
	p.Limits.MaxCertificates = pick(l.MaxCertificates, 1024, unlimited)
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
}

// OpenOption configures [Open] and [OpenMAPI].
type OpenOption func(*openConfig)

// WithRoots gives the trust anchors. Without one no signer is trusted: the
// system's certificate store is never used. Revocation is not checked, so a
// revoked certificate that still chains to a root is trusted.
func WithRoots(certs ...*x509.Certificate) OpenOption {
	return func(c *openConfig) { c.roots = append(c.roots, certs...) }
}

// WithIntermediates gives certificates that may complete a chain, besides those
// the message carries. They are not trusted by being here.
func WithIntermediates(certs ...*x509.Certificate) OpenOption {
	return func(c *openConfig) { c.intermediates = append(c.intermediates, certs...) }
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
// themselves. [SignerResult.Trusted] stays false and [Result.Verify] still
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
