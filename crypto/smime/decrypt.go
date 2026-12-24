package smime

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"encoding/asn1"
	"errors"
	"slices"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/eml"
)

var (
	oidSignedData        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidEnvelopedData     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3}
	oidAuthEnvelopedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 23}
	oidCompressedData    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 9}
)

// pkcs7 opens an application/pkcs7-mime entity (RFC 8551 section 3.2) and
// returns its content, or nil when there is none to give.
func (o *opener) pkcs7(l *Layer, e *eml.Entity, how int) ([][]byte, error) {
	_, params := e.ContentType()
	smimeType := lower(params.Get("smime-type"))
	switch smimeType {
	case "enveloped-data":
		l.Kind = Enveloped
	case "authenveloped-data":
		l.Kind = AuthEnveloped
	case "compressed-data":
		l.Kind = Compressed
	case "certs-only":
		l.Kind = CertsOnly
	default:
		l.Kind = SignedOpaque
	}
	if how == pkcs7ByName {
		l.Defects = append(l.Defects, defect(DefectRecognisedByFileName))
	}
	limit := o.cfg.limits.content()
	data, over, err := readLimited(e.Content(), limit+min(maxOverhead, 1<<62-limit))
	if err != nil {
		return nil, readError{err}
	}
	if over {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
		return nil, nil
	}
	ci, err := cms.ParseContentInfo(data, o.policy.Limits)
	if err != nil {
		l.failFor(err)
		return nil, nil
	}
	var want []string
	switch t := ci.ContentType; {
	case t.Equal(oidSignedData):
		l.Kind, want = SignedOpaque, []string{"signed-data"}
	case t.Equal(oidEnvelopedData):
		l.Kind, want = Enveloped, []string{"enveloped-data"}
	case t.Equal(oidAuthEnvelopedData):
		l.Kind, want = AuthEnveloped, []string{"authenveloped-data"}
	case t.Equal(oidCompressedData):
		l.Kind, want = Compressed, []string{"compressed-data"}
	default:
		l.fail(StatusUnsupported, errors.New("smime: CMS content of type "+t.String()))
		return nil, nil
	}
	if o.left <= 0 && l.Kind != SignedOpaque {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
		return nil, nil
	}
	var content []byte
	var pieces [][]byte
	switch l.Kind {
	case SignedOpaque:
		content = o.opaque(l, data)
		if l.Kind == CertsOnly {
			want = []string{"certs-only"}
		}
	case Compressed:
		pieces = o.decompress(l, data)
	default:
		content = o.decrypt(l, data)
	}
	switch {
	case smimeType == "":
		l.Defects = append(l.Defects, defect(DefectSMIMETypeMissing))
	case !slices.Contains(want, smimeType):
		l.Defects = append(l.Defects, defect(DefectSMIMETypeMismatch))
	}
	if content != nil {
		pieces = [][]byte{content}
	}
	return pieces, nil
}

func (o *opener) opaque(l *Layer, data []byte) []byte {
	if !o.withinLimits(l, data) {
		return nil
	}
	sd, err := cms.ParseSignedData(data, o.policy.Limits)
	if err != nil {
		l.failFor(err)
		return nil
	}
	o.certificates(l, sd)
	if len(sd.Signers) == 0 {
		if !sd.Detached {
			structure(l, "content without a signer")
			return nil
		}
		l.Kind, l.Status = CertsOnly, StatusCertificatesOnly
		return nil
	}
	if sd.Detached {
		structure(l, "a signed message without its content")
		return nil
	}
	// Anything else signed with a mail key is not mail (RFC 8551 section 3.5).
	if !sd.ContentType.Equal(cms.OIDData) {
		structure(l, "the signature is not over mail content")
		return nil
	}
	if int64(len(sd.Content)) > o.left {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
		return nil
	}
	content := sd.Content
	if content == nil {
		content = []byte{}
	}
	l.Covered, l.CoveredLength = content, int64(len(content))
	if !o.takeSigners(l, len(sd.Signers)) || !o.attributesWithinLimit(l, sd) {
		return nil
	}
	res, err := sd.Verify(o.verifyOptions())
	o.signers(l, sd, res, err)
	return content
}

func (o *opener) decrypt(l *Layer, data []byte) []byte {
	if !o.withinLimits(l, data) {
		return nil
	}
	var recipients []*cms.RecipientInfo
	var algorithm asn1.ObjectIdentifier
	var err error
	if l.Kind == AuthEnveloped {
		var ed *cms.AuthEnvelopedData
		if ed, err = cms.ParseAuthEnvelopedData(data, o.policy.Limits); err == nil {
			recipients, algorithm = ed.Recipients, ed.ContentEncryptionAlgorithm.Algorithm
		}
	} else {
		var ed *cms.EnvelopedData
		if ed, err = cms.ParseEnvelopedData(data, o.policy.Limits); err == nil {
			recipients, algorithm = ed.Recipients, ed.ContentEncryptionAlgorithm.Algorithm
		}
		l.Defects = append(l.Defects, defect(DefectUnauthenticatedEncryption))
	}
	if err != nil {
		l.failFor(err)
		return nil
	}
	l.Recipients, l.ContentAlgorithm = len(recipients), algorithm
	if len(o.cfg.keys) == 0 {
		l.fail(StatusNoDecryptionKey, errors.New("smime: no decryption key was given"))
		return nil
	}
	keys, leftOut := o.cfg.keys, false
	if !o.cfg.refusePKCS1 && slices.ContainsFunc(recipients, isPKCS1v15) {
		keys, leftOut = withStandIn(keys)
	}
	if leftOut && len(keys) == 0 {
		l.fail(StatusPolicyRejected, ErrNoStandInSecret)
		return nil
	}
	plain, res, err := cms.DecryptBytes(data, keys, &cms.DecryptOptions{
		AllowLegacyCiphers: o.cfg.legacy,
		RefusePKCS1v15:     o.cfg.refusePKCS1,
		// Most mail is CBC, which does not show alteration.
		// [Layer.Authenticated] says which was read.
		AllowUnauthenticated: !o.cfg.requireAuth,
		Time:                 o.cfg.at,
		Policy:               o.remaining(),
	})
	switch {
	case err == nil:
	case errors.Is(err, onecrypto.ErrDecryption):
		// One answer whatever was wrong (RFC 3218 section 2.3).
		l.fail(StatusDecryptionFailed, onecrypto.ErrDecryption)
		return nil
	case errors.Is(err, onecrypto.ErrWrongKey) && leftOut:
		// The message may be for the key that was not tried.
		l.fail(StatusPolicyRejected, ErrNoStandInSecret)
		return nil
	case errors.Is(err, onecrypto.ErrWrongKey):
		l.fail(StatusNoMatchingKey, err)
		return nil
	case errors.Is(err, onecrypto.ErrPolicy) && legacyCipher(algorithm) && !o.cfg.legacy:
		l.fail(StatusUnsupported, err)
		return nil
	default:
		l.failFor(err)
		return nil
	}
	l.Status, l.Cipher, l.Authenticated = StatusDecrypted, res.Cipher, res.Authenticated
	if res.Key >= 0 && res.Key < len(keys) {
		l.Recipient = keys[res.Key].Certificate
		if c := keys[res.Key].PKIXCertificate; l.Recipient == nil && c != nil {
			l.Recipient, _ = c.X509()
		}
	}
	if res.Cipher == policy.TripleDESCBC || res.Cipher == policy.RC2CBC {
		l.Defects = append(l.Defects, defect(DefectLegacyCipher))
	}
	if plain == nil {
		plain = []byte{}
	}
	return plain
}

// ErrNoStandInSecret is the error of a layer that was not decrypted because it
// uses RSA PKCS #1 v1.5 key transport and the RSA key is held elsewhere (a
// crypto.Decrypter that is not an *rsa.PrivateKey) with no
// [cms.RecipientKey.StandInSecret] of at least 16 bytes. See
// [WithDecryptionKeys].
var ErrNoStandInSecret = errors.New("smime: an RSA key held elsewhere needs a StandInSecret for PKCS #1 v1.5")

func isPKCS1v15(r *cms.RecipientInfo) bool {
	return r.Type == cms.RecipientKeyTransport &&
		r.KeyEncryptionAlgorithm.Algorithm.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1})
}

// withStandIn leaves out the RSA keys held elsewhere that have no secret to
// make their stand-in content keys from. It does not ask which recipient a key
// matches: any doubt leaves it out.
func withStandIn(keys []cms.RecipientKey) (usable []cms.RecipientKey, leftOut bool) {
	for _, k := range keys {
		if d, ok := k.Key.(crypto.Decrypter); ok && len(k.StandInSecret) < 16 {
			_, software := k.Key.(*rsa.PrivateKey)
			if _, isRSA := d.Public().(*rsa.PublicKey); isRSA && !software {
				leftOut = true
				continue
			}
		}
		usable = append(usable, k)
	}
	return usable, leftOut
}

// legacyCipher reports Triple DES and RC2 (RFC 3370 section 5).
func legacyCipher(a asn1.ObjectIdentifier) bool {
	return a.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}) || a.Equal(asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 2})
}

// remaining is the policy with what is left of the content budget.
func (o *opener) remaining() *policy.Policy {
	p := o.policy.Clone()
	p.Limits.MaxContentSize, p.Limits.MaxDecompressedSize = o.left, o.left
	return p
}

func (o *opener) decompress(l *Layer, data []byte) [][]byte {
	out := &bound.Buffer{Left: o.left, Over: onecrypto.ErrLimit}
	if _, err := cms.Decompress(out, bytes.NewReader(data), &cms.DecompressOptions{Policy: o.remaining()}); err != nil {
		l.failFor(err)
		return nil
	}
	l.Status = StatusDecompressed
	return out.Pieces()
}
