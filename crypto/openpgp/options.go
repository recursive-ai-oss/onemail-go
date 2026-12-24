package openpgp

import (
	"crypto"
	"math"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"slices"
	"time"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
)

// Limits bounds what opening a message may cost. A zero field keeps the
// default; a negative one removes the limit.
type Limits struct {
	// MaxDepth is the most layers opened. Default 8; never more than 64.
	MaxDepth int
	// MaxContentBytes is the most content all layers of a message together, or
	// one attachment, may hold, decrypted and decompressed content included.
	// Default 256 MiB.
	MaxContentBytes int64
	// MaxInlineBytes is the largest text body searched for an inline block.
	// Default 64 MiB.
	MaxInlineBytes int64
	// MaxArmoredBytes is the most octets one armored block may decode to.
	// Default 256 MiB.
	MaxArmoredBytes int64
	// MaxSigners is the most signatures of all layers together. Default 64.
	MaxSigners int
	// MaxCertificateBytes is the largest certificate data of a stranger read:
	// an attached key part, a Web Key Directory answer, or the input of
	// [ParseUntrustedCertificates]. Default 100 KiB.
	MaxCertificateBytes int
	// MaxDecompressionRatio bounds the content of all layers together by the
	// size of the message's outermost protected part: at most this many bytes
	// for each of its bytes, so that a short message cannot make a huge one.
	// The first 32 MiB are allowed whatever the size. Default 200; a negative
	// value leaves MaxContentBytes alone to bound the content.
	MaxDecompressionRatio int
	// MaxRecipients is the most session key packets of one message. Default
	// 1024.
	MaxRecipients int
	// MaxPackets is the most OpenPGP packets of one message. Default 1048576.
	MaxPackets int
	// MaxPacketBytes is the most bytes of the packets other than message
	// content, such as session keys and signatures, together. Default 16 MiB.
	MaxPacketBytes int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{MaxDepth: defaultDepth, MaxContentBytes: defaultContent, MaxInlineBytes: defaultInline,
		MaxArmoredBytes: defaultContent, MaxSigners: 64, MaxCertificateBytes: defaultCertificateBytes, MaxDecompressionRatio: bound.DefaultRatio, MaxRecipients: 1024, MaxPackets: 1 << 20,
		MaxPacketBytes: 16 << 20}
}

const (
	defaultDepth   = 8
	hardDepth      = 64
	defaultContent = 256 << 20
	defaultInline  = 64 << 20
	maxSignature   = 1 << 20 // a signature part
	maxKeyParts    = 32      // attached keys listed

	defaultCertificateBytes = 100 << 10
)

func present(certs []*pgp.Certificate) []*pgp.Certificate {
	return slices.DeleteFunc(slices.Clone(certs), func(c *pgp.Certificate) bool { return c == nil })
}

func pick[T int | int64](v, def, none T) T {
	switch {
	case v > 0:
		return v
	case v < 0:
		return none
	}
	return def
}

func (l Limits) certificate() int {
	return pick(l.MaxCertificateBytes, defaultCertificateBytes, math.MaxInt32)
}
func (l Limits) depth() int     { return min(pick(l.MaxDepth, defaultDepth, hardDepth), hardDepth) }
func (l Limits) content() int64 { return pick(l.MaxContentBytes, defaultContent, 1<<62) }
func (l Limits) inline() int64  { return pick(l.MaxInlineBytes, defaultInline, 1<<62) }
func (l Limits) armored() int64 { return pick(l.MaxArmoredBytes, defaultContent, 1<<62) }

// policy returns a copy of p with these limits.
func (l Limits) policy(p *policy.Policy) *policy.Policy {
	p = p.Clone()
	content := l.content()
	p.Limits.MaxContentSize = content
	p.Limits.MaxDecompressedSize = content
	p.Limits.MaxSigners = pick(l.MaxSigners, 64, math.MaxInt32)
	p.Limits.MaxRecipients = pick(l.MaxRecipients, 1024, math.MaxInt32)
	p.Limits.MaxPackets = pick(l.MaxPackets, 1<<20, math.MaxInt32)
	p.Limits.MaxPacketSize = pick(l.MaxPacketBytes, 16<<20, math.MaxInt32)
	p.Limits.MaxMessageOverhead = p.Limits.MaxPacketSize
	return p
}

type openConfig struct {
	certs, secrets, revokers pgp.Keyring
	unlock                   pgp.PassphraseFunc
	external                 []pgp.DecryptionKey
	passwords                [][]byte
	recipients               []string
	at                       time.Time
	policy                   *policy.Policy
	legacy                   bool
	limits                   Limits
}

// OpenOption configures [Open] and [OpenAttachment].
type OpenOption func(*openConfig)

// WithCertificates gives the certificates whose signatures are accepted. A
// signature by any other key is reported as of an unknown signer.
func WithCertificates(certs ...*pgp.Certificate) OpenOption {
	return func(c *openConfig) { c.certs = append(c.certs, present(certs)...) }
}

// WithRevokers gives the certificates of designated revokers. Their
// revocations count; their signatures are not accepted.
func WithRevokers(certs ...*pgp.Certificate) OpenOption {
	return func(c *openConfig) { c.revokers = append(c.revokers, present(certs)...) }
}

// WithSecretKeys gives the certificates with secret keys to decrypt with.
// unlock returns the passphrase of a locked key, and may be nil when none is
// locked.
func WithSecretKeys(keys pgp.Keyring, unlock pgp.PassphraseFunc) OpenOption {
	return func(c *openConfig) { c.secrets = append(c.secrets, present(keys)...); c.unlock = unlock }
}

// WithDecryptionKeys gives private keys held outside a certificate: in a
// token or a key service.
func WithDecryptionKeys(keys ...pgp.DecryptionKey) OpenOption {
	return func(c *openConfig) { c.external = append(c.external, keys...) }
}

// WithPasswords gives passwords to try on password-encrypted messages.
func WithPasswords(passwords ...[]byte) OpenOption {
	return func(c *openConfig) { c.passwords = append(c.passwords, passwords...) }
}

// WithRecipientAddresses names the reader, to compare with the recipients a
// signed and encrypted message lists in its protected headers. The default is
// the addresses of the certificates given with [WithSecretKeys].
func WithRecipientAddresses(addresses ...string) OpenOption {
	return func(c *openConfig) { c.recipients = append(c.recipients, addresses...) }
}

// WithTime sets the present: the instant at which algorithms are judged and
// after which a signature is from the future. The default is now. A signing
// key is judged at the time of its signature.
func WithTime(t time.Time) OpenOption { return func(c *openConfig) { c.at = t } }

// WithPolicy sets which algorithms and keys are accepted. The default is
// [policy.Standard], except that signatures of RSA keys under 2048 bits do not
// verify (RFC 9580 section 12.4), nor do signatures over MD5, SHA-1 or
// RIPEMD-160 (section 9.5). Signatures over those digests made since 2020
// never verify. To read old signed mail that has been in safe custody, give
// [policy.Permissive], which accepts the older ones with a warning. The policy's limits are replaced by those of
// [WithLimits].
func WithPolicy(p *policy.Policy) OpenOption { return func(c *openConfig) { c.policy = p } }

// AllowUnauthenticatedEncryption reads old data without integrity protection,
// which anyone can alter without notice. Such a layer carries
// [DefectUnauthenticatedEncryption].
func AllowUnauthenticatedEncryption() OpenOption {
	return func(c *openConfig) { c.legacy = true }
}

// WithLimits sets the limits.
func WithLimits(l Limits) OpenOption { return func(c *openConfig) { c.limits = l } }

type writeConfig struct {
	at               time.Time
	policy           *policy.Policy
	unlock           pgp.PassphraseFunc
	boundary         string
	hash             crypto.Hash
	headers          []eml.Field
	obscure          string
	signers          []pgp.Signer
	passwords        [][]byte
	hidden, version1 bool
	unnamed          bool
	classical        pgp.Keyring
}

// WriteOption configures [Sign] and [Encrypt].
type WriteOption func(*writeConfig)

// WithCreationTime sets the time written into signatures and at which keys are
// chosen and judged. The default is now.
func WithCreationTime(t time.Time) WriteOption { return func(c *writeConfig) { c.at = t } }

// WithWritePolicy sets which algorithms and keys may sign and encrypt. The
// default is [policy.Standard]. SHA-1 and MD5 signatures are never written.
func WithWritePolicy(p *policy.Policy) WriteOption { return func(c *writeConfig) { c.policy = p } }

// WithPassphrase unlocks the signers' secret keys.
func WithPassphrase(unlock pgp.PassphraseFunc) WriteOption {
	return func(c *writeConfig) { c.unlock = unlock }
}

// WithBoundary sets the boundary of the multipart written. The default is
// random. A boundary that occurs in the content is an error.
func WithBoundary(b string) WriteOption { return func(c *writeConfig) { c.boundary = b } }

// WithClassicalOnly names recipients of [Encrypt], also listed as such, whose
// classical encryption key is used although they have a post-quantum one. A
// message to such a key can be read by whoever breaks its curve later.
// Without it, encryption fails rather than fall back when a recipient's
// post-quantum key cannot be used.
func WithClassicalOnly(certs ...*pgp.Certificate) WriteOption {
	return func(c *writeConfig) { c.classical = append(c.classical, present(certs)...) }
}

// WithHash sets the digest of every signer that names none.
func WithHash(h crypto.Hash) WriteOption { return func(c *writeConfig) { c.hash = h } }

// WithProtectedHeaders repeats these header fields inside the signature or
// encryption, marked with the hp parameter of RFC 9788 (and protected-headers="v1", which
// older readers look for), and writes them on the
// outside too, where [Encrypt] also lists them in HP-Outer fields within. See [HeadersToProtect]. Bcc is refused: every recipient would read it.
func WithProtectedHeaders(fields ...eml.Field) WriteOption {
	return func(c *writeConfig) { c.headers = append(c.headers, fields...) }
}

// WithObscuredSubject has [Encrypt] write placeholder as the subject outside
// the encryption, "..." when empty. It needs [WithProtectedHeaders] to carry
// the real one. Keywords and Comments are then left out outside, and protected
// with the subject. [Sign] ignores it: a signed message hides nothing.
func WithObscuredSubject(placeholder string) WriteOption {
	return func(c *writeConfig) {
		if placeholder == "" {
			placeholder = "..."
		}
		c.obscure = placeholder
	}
}

// WithSigners has [Encrypt] sign inside the encryption, so that only the
// recipients see who signed.
func WithSigners(signers ...pgp.Signer) WriteOption {
	return func(c *writeConfig) { c.signers = append(c.signers, signers...) }
}

// WithEncryptionPasswords lets whoever knows one of the passwords decrypt.
func WithEncryptionPasswords(passwords ...[]byte) WriteOption {
	return func(c *writeConfig) { c.passwords = append(c.passwords, passwords...) }
}

// WithHiddenRecipients leaves the recipients' key IDs out of the message.
func WithHiddenRecipients() WriteOption { return func(c *writeConfig) { c.hidden = true } }

// WithoutIntendedRecipients leaves out of the signatures of [WithSigners] the
// recipients they are meant for. By default [Encrypt] names them (RFC 9580
// section 5.2.3.36), so that none can pass the signed content on as if it were
// meant for another. Nobody is named, whatever this option says, when the
// message has a password or a hidden recipient.
func WithoutIntendedRecipients() WriteOption { return func(c *writeConfig) { c.unnamed = true } }

// WithVersion1Data writes CFB encrypted data with a modification detection
// code even when every recipient reads the AEAD form.
func WithVersion1Data() WriteOption { return func(c *writeConfig) { c.version1 = true } }
