package smime

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// maxOverhead is what a CMS message may add to its content: certificates,
// signer and recipient records.
const maxOverhead = 16 << 20

var (
	oidEmailAddress  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}
	oidCapabilities  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 15}
	oidKeyPreference = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 11}
	oidSHA1          = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidMD5           = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 5}
)

var micalgNames = map[string]string{
	"1.2.840.113549.2.5": "md5", "1.3.14.3.2.26": "sha1",
	"2.16.840.1.101.3.4.2.4": "sha224", "2.16.840.1.101.3.4.2.1": "sha256",
	"2.16.840.1.101.3.4.2.2": "sha384", "2.16.840.1.101.3.4.2.3": "sha512",
}

func (l *Layer) fail(s Status, err error) { l.Status, l.Err = s, err }

// failFor gives the layer the status of an error of the CMS layer.
func (l *Layer) failFor(err error) {
	switch {
	case errors.Is(err, onecrypto.ErrLimit):
		l.fail(StatusLimitExceeded, err)
	case errors.Is(err, onecrypto.ErrUnsupported):
		l.fail(StatusUnsupported, err)
	case errors.Is(err, onecrypto.ErrPolicy):
		l.fail(StatusPolicyRejected, err)
	default:
		l.fail(StatusMalformed, err)
	}
}

func structure(l *Layer, why string) {
	l.fail(StatusStructureInvalid, errors.New("smime: "+why))
}

// detached verifies a multipart/signed (RFC 1847 section 2.1) and returns the
// bytes of its first part, which are the ones checked.
func (o *opener) detached(l *Layer, e *eml.Entity) ([]byte, error) {
	l.Kind = SignedDetached
	_, params := e.ContentType()
	l.Micalg = params.Get("micalg")
	if !isSignatureType(lower(params.Get("protocol"))) {
		l.Defects = append(l.Defects, defect(DefectProtocolUnexpected))
	}
	parts := e.Parts()
	// A third part would be unsigned content inside the signed structure.
	if len(parts) != 2 {
		structure(l, "a multipart/signed has exactly two parts")
		return nil, nil
	}
	sigPart := parts[1]
	if sigPart.Kind() != eml.KindLeaf {
		structure(l, "the signature part is not a single part")
		return nil, nil
	}
	if ct, _ := sigPart.ContentType(); !isSignatureType(ct) {
		l.Defects = append(l.Defects, defect(DefectSignaturePartType))
	}
	var buf bytes.Buffer
	if _, err := parts[0].WriteTo(&buf); err != nil {
		return nil, readError{err}
	}
	signed := buf.Bytes()
	l.Covered = signed
	start, _ := parts[0].Range()
	l.CoveredOffset, l.CoveredLength = start, int64(len(signed))

	sig, over, err := readLimited(sigPart.Content(), maxOverhead)
	if err != nil {
		return nil, readError{err}
	}
	if over {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
		return signed, nil
	}
	sd, err := cms.ParseSignedData(sig, o.policy.Limits)
	if err != nil {
		l.failFor(err)
		return signed, nil
	}
	// A verifier that preferred content inside the signature would show other
	// text than the text it checked.
	if !sd.Detached {
		structure(l, "a detached signature carries content of its own")
		return signed, nil
	}
	o.certificates(l, sd)
	if !sd.ContentType.Equal(cms.OIDData) {
		structure(l, "the signature is not over mail content")
		return signed, nil
	}
	if len(sd.Signers) == 0 {
		structure(l, "the signature has no signer")
		return signed, nil
	}
	res, err := sd.VerifyDetached(bytes.NewReader(signed), o.verifyOptions())
	if res != nil && modified(res) {
		// RFC 8551 section 3.1.1: the signature is over the CRLF form, and
		// mail stores often rewrite line endings.
		if crlf := toCRLF(signed); !bytes.Equal(crlf, signed) {
			if res2, err2 := sd.VerifyDetached(bytes.NewReader(crlf), o.verifyOptions()); res2 != nil && allValid(res2) {
				res, err, signed = res2, err2, crlf
				l.Covered = crlf
				l.Defects = append(l.Defects, defect(DefectLineEndingsNormalised))
			}
		}
	}
	o.signers(l, sd, res, err)
	o.micalg(l, sd)
	return signed, nil
}

func modified(r *cms.Result) bool {
	return slices.ContainsFunc(r.Signers, func(s *cms.SignerResult) bool {
		return !s.SignatureValid
	})
}

func allValid(r *cms.Result) bool { return len(r.Signers) > 0 && !modified(r) }

func (o *opener) micalg(l *Layer, sd *cms.SignedData) {
	if l.Micalg == "" {
		l.Defects = append(l.Defects, defect(DefectMicalgMissing))
		return
	}
	var said, used []string
	for _, v := range strings.Split(l.Micalg, ",") {
		// RFC 8551 section 3.5.3.2 writes "sha-256"; older mail "sha256".
		said = append(said, strings.ReplaceAll(lower(strings.TrimSpace(v)), "-", ""))
	}
	for _, s := range sd.Signers {
		used = append(used, micalgNames[s.DigestAlgorithm.Algorithm.String()])
	}
	slices.Sort(said)
	slices.Sort(used)
	if !slices.Equal(slices.Compact(said), slices.Compact(used)) {
		l.Defects = append(l.Defects, defect(DefectMicalgMismatch))
	}
}

func (o *opener) verifyOptions() *cms.VerifyOptions {
	return &cms.VerifyOptions{
		Roots:         o.cfg.roots,
		Intermediates: o.cfg.intermediates,
		SignatureOnly: len(o.cfg.roots) == 0,
		Certificates:  o.cfg.signerCerts,
		Time:          o.cfg.at,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
		Policy:        o.policy,
	}
}

func (o *opener) certificates(l *Layer, sd *cms.SignedData) {
	for _, c := range sd.Certificates {
		if x, err := c.X509(); err == nil {
			l.Certificates = append(l.Certificates, x)
		}
	}
}

// signers judges the result of a verification.
func (o *opener) signers(l *Layer, sd *cms.SignedData, res *cms.Result, err error) {
	if res == nil || len(res.Signers) == 0 {
		if err == nil {
			err = onecrypto.ErrFormat
		}
		l.failFor(err)
		return
	}
	var invalid, untrusted *SignerResult
	for _, c := range res.Signers {
		s := signerResult(c)
		l.Signers = append(l.Signers, s)
		switch {
		case !s.SignatureValid:
			if invalid == nil {
				invalid = s
			}
		case !s.Trusted:
			if untrusted == nil {
				untrusted = s
			}
			if s.Chain != cms.ChainNotChecked {
				s.Status = StatusUntrustedChain
			}
		}
		if c.PKIXCertificate != nil && !carried(sd, c) &&
			!slices.ContainsFunc(l.Defects, isCallerCert) {
			l.Defects = append(l.Defects, defect(DefectCertificateFromCaller))
		}
	}
	switch {
	case invalid != nil:
		l.fail(invalid.Status, invalid.Err)
	case untrusted != nil && !o.cfg.untrusted:
		why := untrusted.Err
		if why == nil {
			why = errors.New("smime: the signature is sound but no root was given to trust the certificate by")
		}
		l.fail(StatusUntrustedChain, why)
	default:
		l.Status = StatusValid
	}
}

func signerResult(c *cms.SignerResult) *SignerResult {
	s := &SignerResult{
		Status:         StatusValid,
		SignatureValid: c.SignatureValid,
		Chain:          c.Chain,
		Trusted:        c.Trusted(),
		Certificate:    c.Certificate,
		SigningTime:    c.SigningTime,
		CMS:            c,
		Err:            c.ChainError,
	}
	if si := c.Signer; si != nil {
		s.DigestAlgorithm = si.DigestAlgorithm.Algorithm
		s.Algorithm = si.SignatureAlgorithm.Algorithm
		if values, ok := si.SignedAttribute(oidCapabilities); ok && len(values) == 1 {
			var list []struct {
				ID     asn1.ObjectIdentifier
				Params asn1.RawValue `asn1:"optional"`
			}
			if rest, err := asn1.Unmarshal(values[0], &list); err == nil && len(rest) == 0 {
				for _, capability := range list[:min(len(list), 100)] {
					s.Capabilities = append(s.Capabilities, capability.ID)
				}
			}
		}
		_, s.PrefersKey = si.SignedAttribute(oidKeyPreference)
	}
	if !c.SignatureValid {
		s.Status, s.Err = statusOf(c.SignatureError), c.SignatureError
	}
	s.Addresses = certificateAddresses(c)
	s.Weak = weaknesses(s, c)
	return s
}

func statusOf(err error) Status {
	var se *cms.SignerError
	rule := ""
	if errors.As(err, &se) {
		rule = se.Rule
	}
	switch {
	case errors.Is(err, onecrypto.ErrUnsupported):
		return StatusUnsupported
	case rule == "policy":
		return StatusPolicyRejected
	case rule == "message-digest" && errors.Is(err, onecrypto.ErrTampered):
		return StatusContentModified
	case rule == "signature" && errors.Is(err, onecrypto.ErrTampered):
		return StatusSignatureInvalid
	case rule == "signer-certificate":
		return StatusCertificateNotFound
	}
	return StatusRuleFailed
}

func weaknesses(s *SignerResult, c *cms.SignerResult) []string {
	var weak []string
	add := func(tag string) {
		if !slices.Contains(weak, tag) {
			weak = append(weak, tag)
		}
	}
	if s.DigestAlgorithm.Equal(oidSHA1) {
		add("digest:sha-1")
	}
	if s.DigestAlgorithm.Equal(oidMD5) {
		add("digest:md5")
	}
	if cert := c.Certificate; cert != nil {
		if k, ok := cert.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() < 2048 {
			add("key:weak")
		}
		// RFC 8550 section 4.4.4.
		if (len(cert.ExtKeyUsage) > 0 || len(cert.UnknownExtKeyUsage) > 0) &&
			!slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageEmailProtection) &&
			!slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageAny) {
			add("eku:no-emailProtection")
		}
	}
	for _, d := range c.Warnings {
		switch d.Algorithm {
		case policy.SHA1, policy.MD5, policy.RSA:
		default:
			add("algorithm:" + string(d.Algorithm))
		}
	}
	return weak
}

// certificateAddresses returns the rfc822Name entries of the subject
// alternative name, then the subject's emailAddress (RFC 8550 section 3).
//
// An authority limited to some mail domains is checked by crypto/x509 against
// the alternative names only, so under one the subject's address is not taken
// (RFC 5280 section 4.2.1.10).
func certificateAddresses(r *cms.SignerResult) []string {
	c := r.Certificate
	if c == nil {
		return nil
	}
	subject := true
	for _, chain := range r.Chains {
		for _, ca := range chain {
			if len(ca.PermittedEmailAddresses) > 0 || len(ca.ExcludedEmailAddresses) > 0 {
				subject = false
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	add := func(a string) {
		if a != "" && !seen[lower(a)] {
			seen[lower(a)] = true
			out = append(out, a)
		}
	}
	for _, a := range c.EmailAddresses {
		add(a)
	}
	if subject {
		for _, n := range c.Subject.Names {
			if v, ok := n.Value.(string); ok && n.Type.Equal(oidEmailAddress) {
				add(v)
			}
		}
	}
	return out
}

// authors returns the mailboxes of every From field of e, or of every Sender
// field when there is no From; ok is false when there is neither field. All
// fields count, so that a second From cannot hide behind the first.
func authors(e *eml.Entity) (list []string, ok bool) {
	for _, name := range []string{"from", "sender"} {
		for f := range e.Header.All() {
			if lower(f.Name()) != name {
				continue
			}
			ok = true
			for _, a := range f.Addresses() {
				if !a.Group {
					list = append(list, a.Addr)
					continue
				}
				for _, m := range a.Members {
					list = append(list, m.Addr)
				}
			}
		}
		if ok {
			break
		}
	}
	return list, ok
}

// covers reports whether every address of from is one the certificate names.
func covers(certificate, from []string) bool {
	named := make(map[string]bool, len(certificate))
	for _, a := range certificate {
		named[lower(a)] = true
	}
	for _, a := range from {
		if !named[lower(a)] {
			return false
		}
	}
	return len(from) > 0
}

// claim notes the authors that the content of a layer names, in its own header
// and in that of a message it wraps: a mail program may show either.
func (o *opener) claim(content *eml.Message) {
	entities := []*eml.Entity{content.Root}
	if in := signedHeaders(content); in != content.Root {
		entities = append(entities, in)
	}
	for _, e := range entities {
		if from, ok := authors(e); ok {
			if len(from) == 0 {
				from = []string{""} // a From that names nobody matches no one
			}
			o.claimed = append(o.claimed, from...)
		}
	}
}

// sender compares a signer with the authors the protected content names, or
// else with those of the message.
func (o *opener) sender(s *SignerResult) {
	outer, hasOuter := authors(o.outer)
	from := outer
	if len(o.claimed) > 0 {
		from = o.claimed
	}
	switch {
	case s.Certificate == nil:
		s.SenderMatch = NoCertificate
	case len(from) == 0:
		s.SenderMatch = NoSenderAddress
	case len(s.Addresses) == 0:
		s.SenderMatch = NoCertificateAddress
	case covers(s.Addresses, from):
		s.SenderMatch = SenderMatches
	default:
		s.SenderMatch = SenderMismatch
	}
	if hasOuter && !covers(s.Addresses, outer) {
		o.res.untrustedSender = true
	}
}

func carried(sd *cms.SignedData, c *cms.SignerResult) bool {
	for _, have := range sd.Certificates {
		if bytes.Equal(have.Raw, c.PKIXCertificate.Raw) {
			return true
		}
	}
	return false
}

func isCallerCert(d item.Defect) bool { return d.Code == DefectCertificateFromCaller }
