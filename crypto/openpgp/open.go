package openpgp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/internal/bound"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Open unwraps the OpenPGP layers of a message, outermost first: signatures are
// verified and content is decrypted.
//
// A layer is a multipart/signed or multipart/encrypted of RFC 3156, or, only
// when the message itself has neither, an inline block in a text body. Each
// further layer must be the whole content of the one around it: a signed or
// encrypted part further inside, an armored block in protected text and the
// parts of attached messages are content, not layers. If the message is a
// multipart holding an OpenPGP part, the first such part is opened and the
// parts beside it are reported as unprotected.
//
// A signature that names its intended recipients (RFC 9580 section 5.2.3.36)
// verifies only inside content encrypted to the certificate of one of them, so
// that it cannot be passed on as if it were meant for someone else. It is
// rejected where no certificate's key opened the content: outside encryption,
// with a password, or with a key of [WithDecryptionKeys] that belongs to no
// certificate.
//
// What is wrong with a message is told by the result, never by the error. The
// error reports only that the message's bytes could not be read.
//
// The message is held in memory, as is the content of each layer.
func Open(m *eml.Message, opts ...OpenOption) (*Result, error) {
	if m == nil || m.Root == nil {
		return nil, errors.New("openpgp: no message")
	}
	o := newOpener(opts)
	o.outer = m.Root
	if err := o.run(m); err != nil {
		return nil, err
	}
	o.res.source = m
	return o.res, nil
}

type opener struct {
	cfg openConfig
	// decryption and verification judge keys differently: an old RSA key may
	// still decrypt old mail, but its signatures no longer verify.
	decrypt, verify *policy.Policy
	res             *Result
	outer           *eml.Entity
	// content and signatures that the layers to come may still use.
	budget  int64
	signers int
	// source is what the content read last was read from, and shownFrom that
	// of the content to show.
	source, shownFrom *io.SectionReader
	// encryptedTo is the certificate that the content now being opened was
	// encrypted to; nil outside encryption, or when no certificate's key
	// opened it.
	encryptedTo []byte
	// claimed holds the authors that protected content names itself.
	claimed sender.Authors
}

func newOpener(opts []OpenOption) *opener {
	o := &opener{res: &Result{}}
	for _, opt := range opts {
		opt(&o.cfg)
	}
	dec, ver := o.cfg.policy, o.cfg.policy
	if dec == nil {
		dec, ver = policy.Standard(), policy.Standard()
		ver.MinRSABitsExisting = 2048
	}
	o.decrypt, o.verify = o.cfg.limits.policy(dec), o.cfg.limits.policy(ver)
	o.budget, o.signers = o.cfg.limits.content(), o.decrypt.Limits.MaxSigners
	return o
}

// readError marks a failure to read the input, as against damage in it.
type readError struct{ err error }

func (e readError) Error() string { return "openpgp: reading the message: " + e.err.Error() }
func (e readError) Unwrap() error { return e.err }

type shape int

const (
	notPGP shape = iota
	mimeSigned
	mimeEncrypted
	inlineBlock
)

func (o *opener) run(m *eml.Message) error {
	r := o.res
	r.Outside.Headers = headerNames(o.outer)
	msg := m
	var content *eml.Message
	bad := false // a check failed
	for {
		// Only the message itself is searched for a part to open. Inside a
		// layer the content is the next layer or it is the content.
		e, how, beside := msg.Root, classify(msg.Root), []*eml.Entity(nil)
		var block *inline
		if len(r.Layers) == 0 {
			var err error
			if e, how, beside, block, err = o.find(msg.Root); err != nil {
				return err
			}
		}
		if how == notPGP {
			break
		}
		if len(r.Layers) >= o.cfg.limits.depth() {
			r.depthReached = true
			r.Defects = append(r.Defects, defect(DefectDepthLimit))
			break
		}
		if len(r.Layers) == 0 {
			o.budget = bound.Content(e, o.budget, o.cfg.limits.MaxDecompressionRatio)
		}
		l := &Layer{Entity: e, CoveredOffset: -1, Protection: pgp.NotEncrypted}
		r.Layers = append(r.Layers, l)
		if e != msg.Root {
			if len(beside) > 0 {
				r.Defects = append(r.Defects, defect(DefectUnprotectedWrapper))
				r.Outside.Parts = beside
			}
		}
		var next *eml.Message
		var err error
		switch how {
		case mimeSigned:
			next, err = o.detached(l, e)
		case mimeEncrypted:
			next, err = o.encrypted(l, e)
		case inlineBlock:
			next, err = o.inline(l, e, block)
		}
		if err != nil {
			return err
		}
		o.identify(l)
		// Set only once a layer is settled, so that a failed attempt to read a
		// block lends nothing to the next.
		if l.encryptedTo != nil {
			o.encryptedTo = l.encryptedTo
		}
		// A layer that fails a check, or whose check could not be made,
		// taints what is inside it.
		if !l.OK() {
			bad = true
		}
		if next == nil {
			break
		}
		content, msg = next, next
		o.shownFrom = o.source
		// Text in an inline block is text, whatever it looks like.
		if how == inlineBlock {
			break
		}
		o.claim(next)
	}
	o.finish(content, bad)
	o.attachments(m.Root, content)
	return nil
}

// classify says whether e is a PGP/MIME structure.
func classify(e *eml.Entity) shape {
	if e.Kind() != eml.KindMultipart {
		return notPGP
	}
	ct, params := e.ContentType()
	protocol := lower(params.Get("protocol"))
	parts := e.Parts()
	switch ct {
	case "multipart/signed":
		if protocol == "application/pgp-signature" {
			return mimeSigned
		}
		if protocol != "application/pkcs7-signature" && protocol != "application/x-pkcs7-signature" && len(parts) > 1 {
			if t, _ := parts[1].ContentType(); t == "application/pgp-signature" {
				return mimeSigned
			}
		}
	case "multipart/encrypted":
		if protocol == "application/pgp-encrypted" {
			return mimeEncrypted
		}
		if len(parts) > 0 {
			if t, _ := parts[0].ContentType(); t == "application/pgp-encrypted" {
				return mimeEncrypted
			}
		}
	}
	return notPGP
}

// inlineCandidate reports a leaf whose text may hold an inline block.
func inlineCandidate(e *eml.Entity) bool {
	if e.Kind() != eml.KindLeaf {
		return false
	}
	if d, _ := e.Disposition(); lower(d) == "attachment" {
		return false
	}
	ct, _ := e.ContentType()
	return strings.HasPrefix(ct, "text/") || ct == "application/pgp"
}

// find returns the first OpenPGP entity at or below root, in document order,
// and every part beside it or beside a multipart around it.
func (o *opener) find(root *eml.Entity) (*eml.Entity, shape, []*eml.Entity, *inline, error) {
	type node struct {
		e  *eml.Entity
		up *node
	}
	stack := []*node{{e: root}}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		how := classify(n.e)
		var block *inline
		if how == notPGP && inlineCandidate(n.e) {
			data, over, err := readLimited(n.e.Content(), o.cfg.limits.inline())
			if err != nil {
				return nil, notPGP, nil, nil, readError{err}
			}
			if !over {
				ct, _ := n.e.ContentType()
				if block = findInline(data, ct == "text/html"); block != nil {
					how = inlineBlock
				}
			}
		}
		if how != notPGP {
			var beside []*eml.Entity
			for c := n; c.up != nil; c = c.up {
				for _, p := range c.up.e.Parts() {
					if p != c.e {
						beside = append(beside, p)
					}
				}
			}
			return n.e, how, beside, block, nil
		}
		if n.e.Kind() == eml.KindMultipart {
			for _, p := range slices.Backward(n.e.Parts()) {
				stack = append(stack, &node{e: p, up: n})
			}
		}
	}
	return nil, notPGP, nil, nil, nil
}

func (l *Layer) fail(s Status, err error) {
	l.Status, l.Err = s, err
}

func structure(l *Layer, why string) {
	l.fail(StatusStructureInvalid, errors.New("openpgp: "+why))
}

var errArmored = fmt.Errorf("openpgp: the armored block is over the limit: %w", onecrypto.ErrLimit)

// dearmor returns the binary packets of data, which is armored or binary.
func (o *opener) dearmor(data []byte) ([]byte, error) {
	if len(data) > 0 && data[0]&0x80 != 0 {
		return data, nil
	}
	a, err := packet.DecodeArmor(data, nil)
	if err != nil {
		return nil, err
	}
	if int64(len(a.Data)) > o.cfg.limits.armored() {
		return nil, errArmored
	}
	return a.Data, nil
}

func statusOf(err error) Status {
	switch {
	case errors.Is(err, errArmored), errors.Is(err, errContent), errors.Is(err, onecrypto.ErrLimit):
		return StatusLimitExceeded
	case errors.Is(err, onecrypto.ErrUnsupported):
		return StatusUnsupported
	case errors.Is(err, onecrypto.ErrTampered):
		return StatusDecryptionFailed
	case errors.Is(err, onecrypto.ErrWrongKey), errors.Is(err, onecrypto.ErrPassphrase):
		return StatusNoDecryptionKey
	case errors.Is(err, onecrypto.ErrPolicy):
		return StatusPolicyRejected
	}
	return StatusMalformed
}

func (o *opener) verifyOptions() *pgp.VerifyOptions {
	return &pgp.VerifyOptions{
		Signers:  o.cfg.certs,
		Revokers: o.cfg.revokers,
		Time:     o.cfg.at,
		Policy:   o.verify,
		// RFC 9580 section 5.2.3.36: a signature inside encrypted content
		// may name whom it is for, and must then name this recipient.
		EncryptedTo: o.encryptedTo,
	}
}

// refuseBrokenDigests rejects the signatures of data that rest on a broken
// digest, however old: RFC 9580 section 9.5 says they SHOULD NOT be validated
// unless the reader is sure the message was in its custody all along, which
// only the caller can know.
func refuseBrokenDigests(sigs []*pgp.Signature) {
	for _, s := range sigs {
		if s.Status != pgp.StatusValid || s.Packet == nil {
			continue
		}
		switch s.Packet.Hash {
		case packet.MD5, packet.SHA1, packet.RIPEMD160:
			const why = "a signature over a broken digest (RFC 9580 section 9.5)"
			s.Status = pgp.StatusRejected
			s.Err = &pgp.SignatureError{Status: s.Status, Reason: why, Err: onecrypto.ErrPolicy}
		}
	}
}

// judged records the signatures of a verification and the layer's status.
func (o *opener) judged(l *Layer, sigs []*pgp.Signature, ok Status) {
	if o.cfg.policy == nil {
		refuseBrokenDigests(sigs)
	}
	var n [6]int
	var first [6]error
	var unchecked error
	for _, s := range sigs {
		signer := &SignerResult{Status: s.Status, Signature: s}
		l.Signers = append(l.Signers, signer)
		if signer.Unchecked() {
			unchecked = s.Err
			continue
		}
		if i := int(s.Status); i < len(n) {
			if n[i]++; first[i] == nil {
				first[i] = s.Err
			}
		}
	}
	for _, c := range []struct {
		status pgp.Status
		layer  Status
	}{
		{pgp.StatusInvalid, StatusSignatureInvalid},
		{pgp.StatusKeyNotValid, StatusKeyNotValid},
		{pgp.StatusRejected, StatusPolicyRejected},
	} {
		if n[c.status] > 0 {
			l.fail(c.layer, first[c.status])
			return
		}
	}
	// A layer with signatures left unchecked is not one whose signatures hold.
	if unchecked != nil {
		l.fail(StatusLimitExceeded, unchecked)
		return
	}
	for _, c := range []struct {
		status pgp.Status
		layer  Status
	}{
		{pgp.StatusValid, ok},
		{pgp.StatusUnsupported, StatusUnsupported},
		{pgp.StatusNoKey, StatusSignerUnknown},
	} {
		if n[c.status] > 0 {
			l.fail(c.layer, first[c.status])
			return
		}
	}
	l.fail(StatusNoSignature, pgp.ErrNoSignatures)
}

// detached verifies a multipart/signed (RFC 3156 section 5).
func (o *opener) detached(l *Layer, e *eml.Entity) (*eml.Message, error) {
	l.Kind = SignedDetached
	_, params := e.ContentType()
	l.Micalg = params.Get("micalg")
	if lower(params.Get("protocol")) != "application/pgp-signature" {
		l.add(DefectProtocolUnexpected)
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
	if ct, _ := sigPart.ContentType(); ct != "application/pgp-signature" {
		l.add(DefectSignaturePartType)
	}
	var buf bytes.Buffer
	if _, err := parts[0].WriteTo(&buf); err != nil {
		return nil, readError{err}
	}
	signed := buf.Bytes()
	if int64(len(signed)) > o.budget {
		l.fail(StatusLimitExceeded, errContent)
		return nil, nil
	}
	o.budget -= int64(len(signed))
	l.Covered = signed
	start, _ := parts[0].Range()
	l.CoveredOffset, l.CoveredLength = start, int64(len(signed))

	sig, over, err := readLimited(sigPart.Content(), maxSignature)
	if err != nil {
		return nil, readError{err}
	}
	if over {
		l.fail(StatusLimitExceeded, onecrypto.ErrLimit)
		return o.content(l, signed)
	}
	// VerifyDetached gets the part as it is, so that it reads every signature
	// block, passes over public keys that follow them, without trusting them,
	// and refuses any other kind.
	// For the limit on armored data.
	if err = o.armoredWithin(sig); err != nil {
		l.fail(statusOf(err), err)
		return o.content(l, signed)
	}
	check := func(data []byte) (*pgp.Result, error) {
		return pgp.VerifyDetached(bytes.NewReader(sig), bytes.NewReader(data), o.verifyOptions())
	}
	res, err := check(signed)
	if res != nil && modified(res) {
		// RFC 3156 sections 3 and 5: the signature is over CRLF lines
		// without trailing white space, which transports do not all keep.
		crlf := toCRLF(signed)
		for _, repair := range []struct {
			data []byte
			code item.Code
		}{{crlf, DefectLineEndingsNormalised}, {stripTrailing(crlf), DefectTrailingWhitespaceStripped}} {
			if bytes.Equal(repair.data, signed) {
				continue
			}
			if res2, err2 := check(repair.data); res2 != nil && !modified(res2) {
				res, err, signed = res2, err2, repair.data
				l.Covered = signed
				l.add(repair.code)
				break
			}
		}
	}
	if res == nil {
		l.fail(statusOf(err), err)
		return o.content(l, signed)
	}
	l.keyIgnored = res.IgnoredKeyBlocks > 0
	o.judged(l, res.Signatures, StatusValid)
	switch {
	case l.Micalg == "":
		l.add(DefectMicalgMissing)
	case l.OK() && !micalgNames(l.Micalg, res.Signatures):
		l.fail(StatusMicalgMismatch, errors.New("openpgp: the micalg parameter names other digests than the signature uses"))
	}
	return o.content(l, signed)
}

// armoredWithin applies the limit on an armored block to every block of a
// signature part, public keys included. A later block that cannot be decoded
// is left to [pgp.VerifyDetached] to refuse.
func (o *opener) armoredWithin(data []byte) error {
	if _, err := o.dearmor(data); err != nil {
		return err
	}
	header := []byte("\n-----BEGIN PGP ")
	for at := bytes.Index(data, header); at >= 0; at = bytes.Index(data, header) {
		data = data[at+1:]
		if a, err := packet.DecodeArmor(data, nil); err == nil && int64(len(a.Data)) > o.cfg.limits.armored() {
			return errArmored
		}
	}
	return nil
}

func modified(r *pgp.Result) bool {
	return slices.ContainsFunc(r.Signatures, func(s *pgp.Signature) bool { return s.Status == pgp.StatusInvalid })
}

// micalgNames reports whether micalg names exactly the digests of the
// signatures (RFC 3156 section 5).
func micalgNames(micalg string, sigs []*pgp.Signature) bool {
	var said, used []string
	for _, v := range strings.Split(micalg, ",") {
		said = append(said, lower(strings.TrimSpace(v)))
	}
	for _, s := range sigs {
		if s.Packet != nil {
			if name := HashName(s.Packet.Hash); name != "" {
				used = append(used, "pgp-"+name)
			}
		}
	}
	slices.Sort(said)
	slices.Sort(used)
	return slices.Equal(slices.Compact(said), slices.Compact(used))
}

// HashName is the name of a digest as the micalg parameter writes it, without
// "pgp-", such as "sha256"; "" for one it does not know.
func HashName(h packet.HashAlgorithm) string {
	switch h {
	case packet.MD5:
		return "md5"
	case packet.SHA1:
		return "sha1"
	case packet.RIPEMD160:
		return "ripemd160"
	case packet.SHA224:
		return "sha224"
	case packet.SHA256:
		return "sha256"
	case packet.SHA384:
		return "sha384"
	case packet.SHA512:
		return "sha512"
	case packet.SHA3_256:
		return "sha3-256"
	case packet.SHA3_512:
		return "sha3-512"
	}
	return ""
}

// encrypted decrypts a multipart/encrypted (RFC 3156 section 4).
func (o *opener) encrypted(l *Layer, e *eml.Entity) (*eml.Message, error) {
	l.Kind = Encrypted
	l.Protection = pgp.ProtectionNone
	_, params := e.ContentType()
	if lower(params.Get("protocol")) != "application/pgp-encrypted" {
		l.add(DefectProtocolUnexpected)
	}
	parts := e.Parts()
	if len(parts) != 2 || parts[1].Kind() != eml.KindLeaf || parts[0].Kind() != eml.KindLeaf {
		structure(l, "a multipart/encrypted has exactly two single parts")
		return nil, nil
	}
	control, _, err := readLimited(parts[0].Content(), maxSignature)
	if err != nil {
		return nil, readError{err}
	}
	ct, _ := parts[0].ContentType()
	if ct != "application/pgp-encrypted" || !strings.HasPrefix(lower(string(bytes.TrimSpace(control))), "version: 1") {
		l.add(DefectControlPart)
	}
	data, over, err := readLimited(parts[1].Content(), o.cfg.limits.armored())
	if err != nil {
		return nil, readError{err}
	}
	if over {
		l.fail(StatusLimitExceeded, errArmored)
		return nil, nil
	}
	if data, err = o.dearmor(data); err != nil {
		l.fail(statusOf(err), err)
		return nil, nil
	}
	plain := o.message(l, data, false)
	if plain == nil {
		return nil, nil
	}
	return o.content(l, plain.Pieces()...)
}

var errContent = fmt.Errorf("openpgp: the content is over the limit: %w", onecrypto.ErrLimit)

// leadTag returns the tag of the first packet that is not a session key.
func leadTag(data []byte) packet.Tag {
	r := packet.NewReader(bytes.NewReader(data))
	for range 1 << 16 {
		h, _, err := r.Next()
		if err != nil {
			break
		}
		switch h.Tag {
		case packet.TagPublicKeySessionKey, packet.TagSymmetricKeySessionKey, packet.TagMarker, packet.TagPadding:
		default:
			return h.Tag
		}
	}
	return 0
}

// message opens a binary OpenPGP message: encrypted, or, when unencrypted is
// allowed, signed. It returns the content only when the data is whole; the
// layer then says how its signatures fared.
func (o *opener) message(l *Layer, data []byte, unencrypted bool) *bound.Buffer {
	lead := leadTag(data)
	switch lead {
	case packet.TagLiteralData, packet.TagCompressedData, packet.TagOnePassSignature, packet.TagSignature:
		if !unencrypted {
			structure(l, "the message is not encrypted")
			return nil
		}
		l.Protection = pgp.NotEncrypted
	}
	out := &bound.Buffer{Left: o.budget, Over: errContent}
	// Decompression stops soon after the content does, with room for the
	// packets around it.
	decrypt, verify := o.decrypt.Clone(), o.verifyOptions()
	decrypt.Limits.MaxDecompressedSize = o.budget + 1<<20
	verify.Policy = verify.Policy.Clone()
	verify.Policy.Limits.MaxDecompressedSize = o.budget + 1<<20
	res, err := pgp.Decrypt(out, bytes.NewReader(data), o.cfg.secrets, &pgp.DecryptOptions{
		Passphrase:           o.cfg.unlock,
		Passwords:            o.cfg.passwords,
		External:             o.cfg.external,
		AllowUnauthenticated: o.cfg.legacy,
		AllowUnencrypted:     unencrypted,
		Verify:               verify,
		Policy:               decrypt,
	})
	o.budget -= out.Len()
	if res == nil {
		if errors.Is(err, onecrypto.ErrPolicy) && lead == packet.TagSymmetricallyEncrypted && !o.cfg.legacy {
			l.fail(StatusUnauthenticatedEncryption, err)
		} else {
			l.fail(statusOf(err), err)
		}
		return nil
	}
	l.Protection = res.Protection
	l.encryptedTo = res.EncryptedTo
	ok := StatusDecrypted
	if res.Protection == pgp.NotEncrypted {
		ok = StatusValid
	}
	if res.Protection == pgp.ProtectionNone {
		l.add(DefectUnauthenticatedEncryption)
	}
	switch {
	case len(res.Signatures) > 0:
		o.judged(l, res.Signatures, ok)
	case err != nil && !errors.Is(err, pgp.ErrNoSignatures):
		l.fail(statusOf(err), err)
		return nil
	case res.Protection == pgp.NotEncrypted:
		// Neither encrypted nor signed: an armored file, not protection.
		l.fail(StatusNoSignature, pgp.ErrNoSignatures)
	default:
		l.fail(ok, nil)
		l.add(DefectEncryptedUnsigned)
	}
	return out
}

// content reads protected bytes as a MIME entity.
func (o *opener) content(l *Layer, pieces ...[]byte) (*eml.Message, error) {
	if !looksMIME(pieces[0]) {
		pieces = append([][]byte{[]byte("Content-Type: application/octet-stream\r\n\r\n")}, pieces...)
	}
	m, source, err := bound.Parse(pieces...)
	o.source = source
	if err != nil {
		return nil, readError{err}
	}
	return m, nil
}

// looksMIME reports whether data starts with a header field or an empty line.
func looksMIME(data []byte) bool {
	if bytes.HasPrefix(data, []byte("\r\n")) || bytes.HasPrefix(data, []byte("\n")) {
		return true
	}
	i := 0
	for i < len(data) && data[i] > ' ' && data[i] < 0x7F && data[i] != ':' {
		i++
	}
	if i == 0 {
		return false
	}
	// RFC 5322 section 4.5: obsolete headers allow space before the colon.
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	return i < len(data) && data[i] == ':'
}

func headerNames(e *eml.Entity) []string {
	var names []string
	seen := map[string]bool{}
	for f := range e.Header.All() {
		name := lower(f.Name())
		if name == "" || name == "mime-version" || strings.HasPrefix(name, "content-") || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// readLimited reads content of at most limit bytes; over reports more.
func readLimited(c item.Content, limit int64) (data []byte, over bool, err error) {
	if c == nil {
		return nil, false, nil
	}
	rc, err := c.Open()
	if err != nil {
		return nil, false, err
	}
	defer rc.Close()
	data, err = io.ReadAll(io.LimitReader(rc, min(limit, 1<<62)+1))
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, err
}

// lower folds ASCII only: Unicode folding would equate other letters with
// ASCII ones.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
