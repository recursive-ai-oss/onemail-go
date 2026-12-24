package openpgp

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Family is the family of the defects this package reports. Their offset is
// always -1.
const Family item.Family = "openpgp"

// The defects of a [Result] and its layers.
const (
	// The protocol parameter of a multipart is missing or unexpected.
	DefectProtocolUnexpected item.Code = "protocol-parameter-unexpected"
	// A multipart/signed has no micalg parameter.
	DefectMicalgMissing item.Code = "micalg-missing"
	// The signature part is not labelled application/pgp-signature.
	DefectSignaturePartType item.Code = "signature-part-type-unexpected"
	// The control part of a multipart/encrypted is not "Version: 1".
	DefectControlPart item.Code = "control-part-unexpected"
	// The signature holds over the signed part with its line endings made
	// CRLF, not over the bytes as stored (RFC 3156 section 5).
	DefectLineEndingsNormalised item.Code = "signed-part-line-endings-normalised"
	// The signature holds only with white space at line ends removed
	// (RFC 3156 section 3).
	DefectTrailingWhitespaceStripped item.Code = "signed-part-trailing-whitespace-stripped"
	// An accepted or refused signature uses a weak algorithm or key.
	DefectWeakAlgorithms item.Code = "weak-algorithms"
	// More layers were nested than [Limits.MaxDepth]; the rest is unopened.
	DefectDepthLimit item.Code = "depth-limit-reached"
	// A signed or encrypted part sits inside a multipart that is not itself
	// protected.
	DefectUnprotectedWrapper item.Code = "protected-part-in-unprotected-wrapper"
	// An inline block has text around it, which nothing protects.
	DefectTextOutsideArmor item.Code = "inline-text-outside-armor"
	// A quoted inline block was read with its quote prefix removed. Only a
	// block that is all the text holds is read this way.
	DefectQuotePrefixRemoved item.Code = "inline-quote-prefix-removed"
	// An inline block was read after decoding quoted-printable escapes that
	// the transfer encoding had not accounted for.
	DefectQuotedPrintableRepaired item.Code = "inline-quoted-printable-repaired"
	// An inline signature holds over the text converted to UTF-8.
	DefectCharsetReencoded item.Code = "inline-charset-reencoded"
	// The inline block was found in an HTML body; the content is its markup.
	DefectInlineHTML item.Code = "inline-html-part"
	// The message was encrypted and not signed: anyone could have written it.
	DefectEncryptedUnsigned item.Code = "encrypted-without-signature"
	// The data had no integrity protection: it may have been altered.
	DefectUnauthenticatedEncryption item.Code = "unauthenticated-encryption"
	// No headers are protected: subject, date and recipients are anyone's.
	DefectHeadersNotProtected item.Code = "headers-not-protected"
	// The signed content repeats header fields, which are therefore signed.
	DefectProtectedHeaders item.Code = "protected-headers-present"
	// The protected To and Cc do not name the reader: the message may have
	// been re-encrypted to someone it was not written to, or sent blind.
	DefectRecipientMismatch item.Code = "protected-recipient-mismatch"
	// The protected headers hold neither To nor Cc.
	DefectRecipientsMissing item.Code = "protected-recipients-missing"
	// The protected From or Sender is named by no valid signer's key, so the
	// message's own are shown.
	DefectProtectedSenderMismatch item.Code = "protected-sender-mismatch"
	// Header fields outside the protection that the protected ones do not
	// repeat were left out of [Result.Message]; [Outside.Dropped] names them.
	DefectOuterHeadersDropped item.Code = "unprotected-headers-dropped"
	// A cleartext signature covers bytes that are not UTF-8, and what they
	// read as depends on a character set nothing signs.
	DefectCharsetUnsigned item.Code = "inline-charset-unsigned"
	// More keys were attached than are read, or an attached key part is larger
	// than [Limits.MaxCertificateBytes].
	DefectAttachmentLimit item.Code = "attachment-limit-reached"
	// An attached key part was not read: the keys in it are of a version or
	// size that is not supported.
	DefectAttachmentUnsupported item.Code = "attachment-key-unsupported"
)

// LayerKind is what one layer of a message is.
type LayerKind string

// The kinds of layer.
const (
	SignedDetached LayerKind = "signed-detached"         // multipart/signed
	Encrypted      LayerKind = "encrypted"               // multipart/encrypted
	InlineSigned   LayerKind = "inline-cleartext-signed" // cleartext signature
	InlineMessage  LayerKind = "inline-message"          // armored message in a text body
)

// Status is the outcome for a layer.
type Status string

// The statuses of a layer.
const (
	StatusValid                     Status = "valid"
	StatusDecrypted                 Status = "decrypted"
	StatusSignatureInvalid          Status = "signature-invalid"
	StatusSignerUnknown             Status = "signer-unknown"
	StatusKeyNotValid               Status = "key-not-valid"
	StatusPolicyRejected            Status = "policy-rejected"
	StatusUnsupported               Status = "unsupported"
	StatusMicalgMismatch            Status = "micalg-mismatch"
	StatusStructureInvalid          Status = "structure-invalid"
	StatusMalformed                 Status = "malformed"
	StatusDecryptionFailed          Status = "decryption-failed"
	StatusNoDecryptionKey           Status = "no-decryption-key"
	StatusUnauthenticatedEncryption Status = "unauthenticated-encryption"
	StatusLimitExceeded             Status = "limit-exceeded"
	StatusNoSignature               Status = "no-signature"
)

// SenderMatch says whether a signer's certificate names the sender.
type SenderMatch string

// The answers. The addresses compared are those of every From header of the
// message and of every From that protected content carries itself; Sender is
// used where there is no From. Addresses are compared ignoring ASCII case.
// Only user IDs that the key certified, and had not revoked when it signed,
// count.
const (
	SenderMatches        SenderMatch = "match"
	SenderMismatch       SenderMatch = "mismatch"
	NoSenderAddress      SenderMatch = "no-sender-address"
	NoCertificateAddress SenderMatch = "no-certificate-address"
	NoCertificate        SenderMatch = "no-certificate"
)

// SignerResult is what was found out about one signature.
type SignerResult struct {
	// Status is [pgp.StatusValid] for a sound signature by a usable key of a
	// certificate the caller gave.
	Status pgp.Status
	// Certificate is nil when none of those given made the signature.
	Certificate *pgp.Certificate
	// KeyFingerprint names the signing key: proven when the signature is
	// valid, otherwise what the signature claims, if anything.
	KeyFingerprint []byte
	// UserIDs are the user IDs the key certifies, as of the signing time.
	UserIDs []string
	// UserID is the one that names the sender, or "".
	UserID      string
	SenderMatch SenderMatch
	// OverEncrypted reports a signature around an encrypted layer: it was made
	// over encrypted bytes, not over what they decrypt to, and its signer need
	// not know what that is. Anyone who has a ciphertext can sign it.
	OverEncrypted bool
	// Signature is the whole report: creation time, warnings, error.
	Signature *pgp.Signature

	addresses []string
}

// Unchecked reports a signature that was not judged because a limit was
// reached: there are over 16 of version 6, each of which needs a hash of the
// content of its own, or judging the signer's certificate takes more signature
// checks than are spent on one. Its Status is [pgp.StatusRejected] or
// [pgp.StatusKeyNotValid] and its Signature.Err matches [onecrypto.ErrLimit];
// it is neither valid nor shown to be wrong, and its key is not shown to be
// revoked. The layer then has [StatusLimitExceeded] unless another signature
// of it fails a check.
func (s *SignerResult) Unchecked() bool {
	return s.Status != pgp.StatusValid && s.Signature != nil && errors.Is(s.Signature.Err, onecrypto.ErrLimit)
}

// Valid reports a sound signature. It says nothing about who signed.
func (s *SignerResult) Valid() bool { return s.Status == pgp.StatusValid }

// Created is the creation time the signature states.
func (s *SignerResult) Created() time.Time { return s.Signature.Created }

// Layer is one OpenPGP wrapping of a message.
type Layer struct {
	// encryptedTo is the certificate whose key opened this layer.
	encryptedTo []byte
	// keyIgnored reports a public key that came along with the signature.
	keyIgnored bool

	Kind   LayerKind
	Status Status
	// Entity is the entity the layer was read from.
	Entity  *eml.Entity
	Defects []item.Defect
	// Err says why the layer did not succeed. A failed decryption does not
	// tell a wrong key from altered data.
	Err     error
	Signers []*SignerResult
	// Protection is how encrypted data was protected against alteration;
	// [pgp.NotEncrypted] for a layer that was not encrypted.
	Protection pgp.Protection
	// Micalg is the parameter of a multipart/signed.
	Micalg string
	// Covered holds exactly the bytes a signature was checked against: the
	// signed part of a multipart/signed, or the text of a cleartext
	// signature. [Result.Message] and [Result.Content] may read the same
	// memory, so the bytes must not be modified.
	Covered []byte
	// CoveredOffset and CoveredLength locate the signed part of a
	// multipart/signed in the bytes the message was parsed from. The offset is
	// -1 for other layers.
	CoveredOffset, CoveredLength int64
}

// OK reports that the layer was opened and, if signed, that its signatures
// hold: at least one is valid and none is invalid, rejected or made with a key
// that was not fit to sign. A co-signer whose key was not given does not spoil
// a valid signature.
func (l *Layer) OK() bool { return l.Status == StatusValid || l.Status == StatusDecrypted }

// Outside lists what of a message no layer protects.
type Outside struct {
	// Headers are the names, lower-cased, of the message's header fields,
	// which RFC 3156 never covers.
	Headers []string
	// Parts are the parts beside a signed or encrypted part.
	Parts []*eml.Entity
	// ProtectedHeaders are the names, lower-cased, of the header fields that
	// signed content repeats. It is empty unless a signature holds.
	ProtectedHeaders []string
	// Dropped are the names of the message's header fields that
	// [Result.Message] leaves out because the protected ones do not repeat
	// them: of From, Sender, Reply-To, To, Cc, Subject, Date, Message-ID,
	// In-Reply-To and References.
	Dropped []string
}

// AttachedKey is a part that holds public keys. A key that a message carries
// is the sender's claim, not evidence of who the sender is.
type AttachedKey struct {
	Name string
	// Path is the part's position, such as "2" or "1.3"; "protected:" precedes
	// the path of a part inside the protected content.
	Path          string
	Entity        *eml.Entity
	FromProtected bool
	Certificates  pgp.Keyring
}

// Attachment is an attachment that holds OpenPGP data; see [OpenAttachment].
type Attachment struct {
	Name   string
	Path   string
	Entity *eml.Entity
}

// Result is what opening a message found.
type Result struct {
	// Layers are outermost first; empty when the message is not OpenPGP.
	Layers []*Layer
	// Signers are the signatures of all layers.
	Signers []*SignerResult
	// Content is the innermost protected entity reached, or nil when nothing
	// was opened, a signature does not hold or a layer could not be checked.
	Content *eml.Message
	// Unverified is the content in those last two cases, for showing with a
	// warning.
	Unverified *eml.Message
	Outside    Outside
	// Attachments hold OpenPGP data, outside or inside the protection.
	Attachments []Attachment
	// Keys are the attached public keys.
	Keys []AttachedKey
	// Defects are those of the message as a whole; layers have their own.
	Defects []item.Defect

	// source is the message opened and shown its form for display.
	source, shown *eml.Message
	depthReached  bool
	// The two senders of a protected-sender-mismatch.
	claimedAddress, outerAddress string
}

// IsOpenPGP reports that the message has at least one layer.
func (r *Result) IsOpenPGP() bool { return len(r.Layers) > 0 }

// Encrypted reports an encryption layer.
func (r *Result) Encrypted() bool {
	for _, l := range r.Layers {
		if l.Protection != pgp.NotEncrypted {
			return true
		}
	}
	return false
}

// Opened reports that every layer was opened and its signatures hold, and that
// the protected part was not inside an unprotected multipart. It does not say
// there was a signature.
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

// Authenticated reports that the message is opened and has a valid signature by
// a certificate the caller gave over what the content says. Unlike smime's
// SignersTrusted, which asks it of every signer, any one such signature will
// do. A signature made
// over encrypted data does not show that its signer could read it, and does not
// count. It does not say who the sender is.
func (r *Result) Authenticated() bool {
	return r.Opened() && slices.ContainsFunc(r.covering(), (*SignerResult).Valid)
}

// covering are the signers that signed the content, not only ciphertext.
func (r *Result) covering() []*SignerResult {
	var out []*SignerResult
	for _, s := range r.Signers {
		if !s.OverEncrypted {
			out = append(out, s)
		}
	}
	return out
}

// markOverEncrypted marks the signers of layers that have encryption inside.
func (r *Result) markOverEncrypted() {
	inside := false
	for _, l := range slices.Backward(r.Layers) {
		for _, s := range l.Signers {
			s.OverEncrypted = inside
		}
		inside = inside || l.Protection != pgp.NotEncrypted
	}
}

// HeadersProtected reports that the message is authenticated and its signed
// content repeats header fields, which [Result.Message] then shows.
func (r *Result) HeadersProtected() bool {
	return len(r.Outside.ProtectedHeaders) > 0 && r.Authenticated()
}

// Message is what to show: the protected content under the message's header
// fields, with those that signed content repeats taken from it. The protected
// From and Sender are taken only if a valid signer's key names them, and then
// the outer display fields the content does not repeat are left out
// ([Outside.Dropped]). Autocrypt-Gossip is never taken from outside. When a
// signature does not hold it is built from [Result.Unverified] under the
// message's own fields. When there is no content, as after a failed
// decryption, it has the header fields and an empty body. It is nil only for a
// message that is not OpenPGP, unlike Content and Unverified, so show this.
// It may read the memory of [Layer.Covered] and of the content, so those bytes
// must not be modified.
func (r *Result) Message() *eml.Message { return r.shown }

// The errors of [Result.Verify].
var (
	ErrNotSigned   = errors.New("openpgp: the message is not signed")
	ErrSignature   = errors.New("openpgp: a signature does not hold")
	ErrUntrusted   = errors.New("openpgp: no certificate given made the signature")
	ErrNotOpened   = errors.New("openpgp: a layer could not be opened")
	ErrUnprotected = errors.New("openpgp: the message holds content the signature does not cover")
	ErrSender      = errors.New("openpgp: no signer is the sender")
	// The message was encrypted and then signed, with no signature inside the
	// encryption: nothing says who wrote the content.
	ErrSignedCiphertext = errors.New("openpgp: the signature covers only encrypted data, not the content")
	// A cleartext signature covers bytes whose character set is not signed
	// and is not UTF-8 (RFC 9580 section 7).
	ErrCharsetUnsigned = errors.New("openpgp: the signature does not cover the character set the text is read in")
)

// Verify returns nil only if the message is signed by a certificate the caller
// gave whose own user IDs name every address in From, every layer was opened,
// and nothing was added around the protected content: no part beside it, no
// text around an inline block. A signature over encrypted data does not count
// ([ErrSignedCiphertext]).
//
// A layer over a limit, or more layers than are opened, give an error matching
// both [ErrNotOpened] and [onecrypto.ErrLimit].
//
// It says nothing about header fields other than the address in From: the
// display name, subject, date and recipients of a message are normally not
// signed, and a signed message can be sent on to others.
func (r *Result) Verify() error {
	for _, l := range r.Layers {
		switch {
		case l.OK():
		case l.Status == StatusLimitExceeded:
			return errNotJudged
		case l.Status == StatusSignerUnknown:
			return ErrUntrusted
		case l.Status == StatusSignatureInvalid, l.Status == StatusKeyNotValid, l.Status == StatusMicalgMismatch,
			l.Status == StatusPolicyRejected && len(l.Signers) > 0:
			return ErrSignature
		default:
			return ErrNotOpened
		}
	}
	if r.depthReached {
		return errNotJudged
	}
	signed := r.covering()
	switch {
	case !slices.ContainsFunc(r.Signers, (*SignerResult).Valid):
		return ErrNotSigned
	case r.has(DefectUnprotectedWrapper), r.has(DefectTextOutsideArmor):
		return ErrUnprotected
	case r.has(DefectCharsetUnsigned):
		return ErrCharsetUnsigned
	case !slices.ContainsFunc(signed, (*SignerResult).Valid):
		return ErrSignedCiphertext
	case !slices.ContainsFunc(signed, func(s *SignerResult) bool { return s.Valid() && s.SenderMatch == SenderMatches }):
		return ErrSender
	}
	return nil
}

// errNotJudged is what [Result.Verify] returns for a layer over a limit.
var errNotJudged = fmt.Errorf("%w: %w", ErrNotOpened, onecrypto.ErrLimit)

// has reports whether the message or a layer carries the defect.
func (r *Result) has(c item.Code) bool {
	for _, d := range r.Defects {
		if d.Code == c {
			return true
		}
	}
	for _, l := range r.Layers {
		for _, d := range l.Defects {
			if d.Code == c {
				return true
			}
		}
	}
	return false
}

func defect(c item.Code) item.Defect { return item.Defect{Family: Family, Code: c, Offset: -1} }

func (l *Layer) add(c item.Code) {
	for _, d := range l.Defects {
		if d.Code == c {
			return
		}
	}
	l.Defects = append(l.Defects, defect(c))
}
