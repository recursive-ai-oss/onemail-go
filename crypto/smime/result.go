package smime

import (
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/pkix/validate"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Family is the family of the defects this package reports. Their offset is
// always -1.
const Family item.Family = "smime"

// The defects of a [Result] and its layers.
const (
	// The signature holds over the signed part with its line endings made
	// CRLF, not over the bytes as stored (RFC 8551 section 3.1.1).
	DefectLineEndingsNormalised item.Code = "signed-part-line-endings-normalised"
	// A multipart/signed has no micalg parameter.
	DefectMicalgMissing item.Code = "micalg-missing"
	// The micalg parameter names other digests than the signature uses.
	DefectMicalgMismatch item.Code = "micalg-mismatch"
	// The protocol parameter of a multipart/signed is missing or unexpected.
	DefectProtocolUnexpected item.Code = "protocol-parameter-unexpected"
	// An application/pkcs7-mime entity has no smime-type.
	DefectSMIMETypeMissing item.Code = "smime-type-missing"
	// The smime-type is not that of the CMS content, which decides.
	DefectSMIMETypeMismatch item.Code = "smime-type-mismatch"
	// An application/octet-stream part was read because of its .p7m name.
	DefectRecognisedByFileName item.Code = "recognised-by-file-name"
	// The second part of a multipart/signed is not labelled as a signature.
	DefectSignaturePartType item.Code = "signature-part-type-unexpected"
	// The content was encrypted without authentication (CBC): whoever could
	// change the message could have changed what it decrypts to.
	DefectUnauthenticatedEncryption item.Code = "unauthenticated-encryption"
	// Content encrypted with Triple DES or RC2 was read.
	DefectLegacyCipher item.Code = "legacy-cipher-allowed"
	// The protected content is not a MIME entity; it is given as one
	// application/octet-stream part.
	DefectContentNotMIME item.Code = "inner-content-not-mime"
	// More layers were nested than [Limits.MaxDepth]; the rest is unopened.
	DefectDepthLimit item.Code = "depth-limit-reached"
	// A signer's certificate is not in the message and came from
	// [WithSignerCertificates].
	DefectCertificateFromCaller item.Code = "certificate-from-caller"
	// A signed or encrypted part sits inside a multipart that is not itself
	// protected.
	DefectUnprotectedWrapper item.Code = "signed-part-in-unsigned-wrapper"
)

// LayerKind is what one layer of a message is.
type LayerKind string

// The kinds of layer.
const (
	SignedDetached LayerKind = "signed-detached" // multipart/signed
	SignedOpaque   LayerKind = "signed-opaque"   // SignedData holding its content
	Enveloped      LayerKind = "enveloped"       // EnvelopedData (CBC)
	AuthEnveloped  LayerKind = "auth-enveloped"  // AuthEnvelopedData (GCM, CCM)
	Compressed     LayerKind = "compressed"      // CompressedData
	CertsOnly      LayerKind = "certs-only"      // certificates, nothing signed
)

// Status is the outcome for a layer or a signer.
type Status string

// The statuses. A signer has one of the first nine.
const (
	// The signature is sound. For a layer it also means that every signer is
	// trusted, or that [AllowUntrustedSigner] was given.
	StatusValid Status = "valid"
	// The signed bytes are not the ones the signer digested.
	StatusContentModified     Status = "content-modified"
	StatusSignatureInvalid    Status = "signature-invalid"
	StatusCertificateNotFound Status = "certificate-not-found"
	// An algorithm or key is refused by the policy.
	StatusPolicyRejected Status = "policy-rejected"
	StatusUnsupported    Status = "unsupported"
	// Another rule of CMS does not hold; see [SignerResult.Err].
	StatusRuleFailed Status = "rule-failed"
	// The signature is sound, but the certificate does not chain to an anchor,
	// or no anchor was given.
	StatusUntrustedChain Status = "untrusted-chain"
	// Signed, not checked: the signature is sound and the certificate chains
	// to an anchor, but whether it has been revoked is not known and had to be,
	// because of [WithRevocation] or because revocation data that was given
	// cannot be processed.
	StatusRevocationUnknown Status = "revocation-unknown"

	StatusMalformed        Status = "malformed"
	StatusStructureInvalid Status = "structure-invalid"
	StatusDecrypted        Status = "decrypted"
	StatusDecompressed     Status = "decompressed"
	StatusNoMatchingKey    Status = "no-matching-recipient"
	StatusDecryptionFailed Status = "decryption-failed"
	StatusNoDecryptionKey  Status = "no-decryption-key"
	StatusLimitExceeded    Status = "limit-exceeded"
	StatusCertificatesOnly Status = "certificates-only"
)

// SenderMatch says whether a signer's certificate names the sender.
type SenderMatch string

// The answers. The addresses compared are those of every From header that the
// protected content of any layer carries itself, when there is one, and of the
// message's otherwise; Sender is used when there is no From. Addresses are compared ignoring ASCII
// case, and every mailbox must be named by the certificate (RFC 8550 section 3).
// It is a mismatch when a From field names nobody, can be read only in part or
// holds control characters, when there are more than 100 authors or when the
// fields are longer than 64 KiB together.
const (
	SenderMatches        SenderMatch = "match"
	SenderMismatch       SenderMatch = "mismatch"
	NoSenderAddress      SenderMatch = "no-sender-address"
	NoCertificateAddress SenderMatch = "no-certificate-address"
	NoCertificate        SenderMatch = "no-certificate"
)

// SignerResult is what was found out about one signer.
type SignerResult struct {
	Status Status
	// SignatureValid reports a sound signature. It says nothing about who
	// signed.
	SignatureValid bool
	// Chain is [cms.ChainNotChecked] when no root was given.
	Chain cms.ChainStatus
	// Trusted reports a sound signature by a certificate that chains to one of
	// the caller's roots. It does not say the signer is the sender. A
	// certificate known to be revoked is never trusted, but see Revocation: one
	// of unknown status is, unless [WithRevocation] asks for more.
	Trusted bool
	// Revocation is the worst status of the certificates of the chain below the
	// root, by the revocation data the caller gave and the message carries. It
	// is [cms.RevocationUnknown] when there is none or no root was given.
	Revocation cms.RevocationStatus
	// SenderMatch compares with the From inside the protected content when there
	// is one, which need not be the one the message shows; [Result.Verify]
	// checks both.
	SenderMatch SenderMatch
	// OverEncrypted reports a signature around an encrypted layer: it was made
	// over encrypted bytes, not over what they decrypt to, and its signer need
	// not know what that is. Anyone who has a ciphertext can sign it.
	OverEncrypted bool
	// Certificate is nil when none was found.
	Certificate *x509.Certificate
	// Addresses are the mail addresses the certificate names, at most 100. They
	// are whatever text the certificate holds: like every name in Certificate,
	// and in CMS and Err, not safe to put into a sentence, least of all when
	// the signer is not trusted.
	Addresses []string
	// Weak lists what was accepted but is weak: "digest:sha-1", "digest:md5",
	// "key:weak", "eku:no-emailProtection", "algorithm:NAME".
	Weak            []string
	DigestAlgorithm asn1.ObjectIdentifier
	Algorithm       asn1.ObjectIdentifier
	// SigningTime is the signer's own claim, zero when absent.
	SigningTime time.Time
	// Capabilities are the SMIMECapabilities the signer announced.
	Capabilities []asn1.ObjectIdentifier
	// PrefersKey reports the S/MIME encryption key preference attribute.
	PrefersKey bool
	// Err says why the signature or the chain does not hold.
	Err error
	// CMS is the whole report on this signer, with countersignatures.
	CMS *cms.SignerResult
}

// Layer is one S/MIME wrapping of a message.
type Layer struct {
	Kind   LayerKind
	Status Status
	// Entity is the entity the layer was read from.
	Entity  *eml.Entity
	Defects []item.Defect
	// Err says why the layer did not succeed. For a failed decryption it is
	// the same whatever was wrong.
	Err error

	// Signers, Covered, Micalg and Certificates are of signed layers.
	Signers []*SignerResult
	// Covered holds exactly the bytes whose digest the signature covers.
	// [Result.Message] and [Result.Content] may read the same memory, so the
	// bytes must not be modified.
	Covered []byte
	// CoveredOffset and CoveredLength locate the signed part in the bytes this
	// layer was read from (the message, or the content of the layer around it).
	// The offset is -1 when the content is inside the CMS or the entity was
	// built rather than parsed. With [DefectLineEndingsNormalised] the stored
	// bytes differ from Covered in their line endings.
	CoveredOffset, CoveredLength int64
	Micalg                       string
	// Certificates are those the message carries. Nothing vouches for them.
	Certificates []*x509.Certificate

	// Authenticated, Cipher, ContentAlgorithm, Recipients and Recipient are of
	// encrypted layers.
	Authenticated    bool
	Cipher           policy.Algorithm
	ContentAlgorithm asn1.ObjectIdentifier
	Recipients       int
	// Recipient is the certificate of the key that opened the layer.
	Recipient *x509.Certificate
}

// OK reports whether the layer was opened and, when signed, verified. A signed
// layer is OK only with trusted signers, unless [AllowUntrustedSigner] was
// given.
func (l *Layer) OK() bool {
	switch l.Status {
	case StatusValid, StatusDecrypted, StatusDecompressed, StatusCertificatesOnly:
		return true
	}
	return false
}

func (l *Layer) signed() bool { return l.Kind == SignedDetached || l.Kind == SignedOpaque }

// Outside lists what no layer protects.
type Outside struct {
	// Headers are the names of the message's own header fields, other than
	// MIME ones. A multipart/signed never covers them.
	Headers []string
	// Parts are the parts beside a signed or encrypted one inside a multipart
	// that is not protected.
	Parts []*eml.Entity
	// ProtectedHeaders are the names of the header fields the signed content
	// carries itself, which the signature does cover.
	ProtectedHeaders []string
}

// Result is what [Open] found.
type Result struct {
	// Layers are the S/MIME wrappings, outermost first; none for a message
	// without S/MIME.
	Layers []*Layer
	// Signers are the signers of all signed layers, outermost first. Only those
	// without [SignerResult.OverEncrypted] signed the content.
	Signers []*SignerResult
	// Content is the innermost protected content reached. It is nil when
	// nothing could be opened or a signature does not hold. Use this, and not
	// the message around it, to get at what was signed or encrypted. To show it
	// to a reader, use [Render] or [Result.Message].
	Content *eml.Message
	// Unverified is set instead of Content when a signature does not hold, for
	// showing with a warning.
	Unverified *eml.Message
	Outside    Outside
	// Defects are those of the message as a whole; layers have their own.
	Defects []item.Defect

	untrustedSender bool // the outer From is not the signer's
	revocationData  bool // some was given or carried
	depthReached    bool
	// source is the message opened, shown its form for display, and
	// headersShown that the signed header fields are in it.
	source, shown *eml.Message
	contentSource *io.SectionReader
	headersShown  bool
}

// IsSMIME reports whether the message has an S/MIME layer.
func (r *Result) IsSMIME() bool { return len(r.Layers) > 0 }

// Encrypted reports an encryption layer.
func (r *Result) Encrypted() bool {
	return slices.ContainsFunc(r.Layers, (*Layer).encrypted)
}

// Opened reports that there is at least one layer, every layer is OK, none was
// left unopened and nothing protected sat inside an unprotected multipart. It
// does not say the message is signed; see [Result.Verify].
func (r *Result) Opened() bool {
	if len(r.Layers) == 0 || r.depthReached || r.has(DefectUnprotectedWrapper) {
		return false
	}
	for _, l := range r.Layers {
		if !l.OK() {
			return false
		}
	}
	return true
}

// SignersTrusted reports that the message is opened, has a signature, and every
// signer is trusted. Unlike openpgp's Authenticated, which needs one good
// signature, one signer that is not trusted makes it false. It does not say a
// signer is the sender.
func (r *Result) SignersTrusted() bool {
	if !r.Opened() || len(r.Signers) == 0 {
		return false
	}
	for _, s := range r.Signers {
		if !s.Trusted {
			return false
		}
	}
	return true
}

// The errors of [Result.Verify].
var (
	ErrNotSigned   = errors.New("smime: the message is not signed")
	ErrSignature   = errors.New("smime: a signature does not hold")
	ErrUntrusted   = errors.New("smime: a signer is not trusted")
	ErrNotOpened   = errors.New("smime: a layer could not be opened")
	ErrUnprotected = errors.New("smime: the message holds content the signature does not cover")
	ErrSender      = errors.New("smime: a signer is not the sender")
	// The message was encrypted and then signed, with no signature inside the
	// encryption: nothing says who wrote the content.
	ErrSignedCiphertext = errors.New("smime: the signature covers only encrypted data, not the content")
	// Nothing else is wrong, but a required revocation status is not known
	// ([StatusRevocationUnknown]). It also matches
	// [validate.ErrRevocationUnknown].
	ErrRevocationUnknown = fmt.Errorf("smime: signed, but not checked for revocation: %w", validate.ErrRevocationUnknown)
)

// soundSignature reports the statuses of a signed layer that say nothing
// against its signature, only about trust in its signer.
func (s Status) soundSignature() bool {
	return s == StatusUntrustedChain || s == StatusRevocationUnknown
}

// errNotJudged is what [Result.Verify] returns when a limit was reached.
var errNotJudged = fmt.Errorf("%w: %w", ErrNotOpened, onecrypto.ErrLimit)

// Verify returns nil only if the message is signed, the content and not just
// its encrypted form is what was signed (signing, encrypting and signing again,
// as in RFC 2634 section 1.1, is accepted), every signature is sound,
// every signer is trusted and is the sender, every layer was opened and nothing
// was added around the protected content. The sender must be named by the
// certificate both in the From the signature covers, where there is one, and in
// the message's own From, which is what a mail client shows.
//
// A certificate known to be revoked fails it, but by default one of unknown
// revocation status passes, so a signature made with a stolen and revoked key
// does when no revocation data says so: see [WithRevocation]. With that option
// such a signature gives [ErrRevocationUnknown], which is returned only when
// nothing else is wrong. A signer can also be removed from a message with several without any sign; a caller that
// needs a particular one must look for it in Signers.
//
// A layer over a limit, or more layers than are opened, give an error matching
// both [ErrNotOpened] and [onecrypto.ErrLimit]; a signature already found
// wrong gives [ErrSignature] first.
//
// Verify says nothing about headers other than the
// address in From: the display name, subject, date and recipients of a message
// are normally not signed, and a signed message can be sent on to others.
func (r *Result) Verify() error {
	signed := false
	var opened, untrusted, unchecked, limited bool
	for _, l := range r.Layers {
		if l.signed() {
			signed = true
			for _, s := range l.Signers {
				if !s.SignatureValid {
					return ErrSignature
				}
				if s.Chain == cms.ChainRevocationUnknown {
					unchecked = true
				} else {
					untrusted = untrusted || !s.Trusted
				}
			}
			if l.Status == StatusStructureInvalid || l.Status == StatusMalformed {
				return ErrSignature
			}
		}
		limited = limited || l.Status == StatusLimitExceeded
		opened = opened || !l.OK() && !l.Status.soundSignature()
	}
	switch {
	case limited || r.depthReached:
		return errNotJudged
	case opened:
		return ErrNotOpened
	case !signed || len(r.Signers) == 0:
		return ErrNotSigned
	case untrusted:
		return ErrUntrusted
	case r.has(DefectUnprotectedWrapper):
		return ErrUnprotected
	case r.onlyCiphertextSigned():
		return ErrSignedCiphertext
	}
	for _, s := range r.Signers {
		if s.SenderMatch != SenderMatches {
			return ErrSender
		}
	}
	switch {
	case r.untrustedSender:
		return ErrSender
	case unchecked:
		// Last, so that it says nothing else is wrong.
		return ErrRevocationUnknown
	}
	return nil
}

func (l *Layer) encrypted() bool { return l.Kind == Enveloped || l.Kind == AuthEnveloped }

// markOverEncrypted marks the signers of layers that have encryption inside.
func (r *Result) markOverEncrypted() {
	inside := false
	for _, l := range slices.Backward(r.Layers) {
		for _, s := range l.Signers {
			s.OverEncrypted = inside
		}
		inside = inside || l.encrypted()
	}
}

// onlyCiphertextSigned reports encryption that has a signature around it and
// none inside.
func (r *Result) onlyCiphertextSigned() bool {
	around, inside := false, false
	for _, l := range slices.Backward(r.Layers) {
		switch {
		case l.encrypted():
			for _, s := range r.Signers {
				around = around || s.OverEncrypted
			}
			return around && !inside
		case l.signed():
			inside = true
		}
	}
	return false
}

func (r *Result) has(c item.Code) bool {
	for _, d := range r.Defects {
		if d.Code == c {
			return true
		}
	}
	return false
}

func defect(c item.Code) item.Defect { return item.Defect{Family: Family, Code: c, Offset: -1} }
