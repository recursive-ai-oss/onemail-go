package openpgp

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/internal/sender"
	"recursiveai.org/go/onemail/crypto/internal/show"
	"recursiveai.org/go/onemail/eml"
)

// defaultProtected are the fields [HeadersToProtect] takes when none is named.
var defaultProtected = []string{"from", "sender", "to", "cc", "reply-to", "subject", "date",
	"message-id", "in-reply-to", "references", "keywords", "comments"}

// HeadersToProtect returns the header fields of a draft to give
// [WithProtectedHeaders], in their order: those named, or From, Sender, To, Cc,
// Reply-To, Subject, Date, Message-ID, In-Reply-To, References, Keywords and
// Comments. Bcc is never among the defaults.
func HeadersToProtect(draft *eml.Message, names ...string) []eml.Field {
	want := defaultProtected
	if len(names) > 0 {
		want = nil
		for _, n := range names {
			want = append(want, lower(n))
		}
	}
	var out []eml.Field
	if draft == nil || draft.Root == nil {
		return nil
	}
	for f := range draft.Root.Header.All() {
		if slices.Contains(want, lower(f.Name())) {
			out = append(out, f)
		}
	}
	return out
}

func writeOptions(opts []WriteOption) (*writeConfig, error) {
	cfg := &writeConfig{}
	for _, o := range opts {
		o(cfg)
	}
	for _, f := range cfg.headers {
		n := lower(f.Name())
		switch {
		case sender.IsBcc(n):
			return nil, errors.New("openpgp: Bcc cannot be a protected header: every recipient would read it")
		case n == "" || n == "mime-version" || strings.HasPrefix(n, "content-"):
			return nil, errors.New("openpgp: a MIME field cannot be a protected header")
		case bareCR(f.Raw()):
			return nil, eml.ErrInvalidHeader
		}
	}
	return cfg, nil
}

// checkSigners refuses to sign with another key than the newest one because
// that could not be judged.
func (c *writeConfig) checkSigners(signers []pgp.Signer) error {
	for _, s := range signers {
		if s.Certificate == nil || s.Subkey != nil {
			continue
		}
		// An error here is one that signing gives too.
		if k, err := s.Certificate.SigningKey(c.at, c.policy); err == nil &&
			passedOver(s.Certificate, []*pgp.Key{k}, pgp.UsageSign, c.at, c.policy) {
			return fmt.Errorf("openpgp: signer %X: %w", s.Certificate.Fingerprint(), errUnjudged)
		}
	}
	return nil
}

// checkRecipients is checkSigners for the keys to encrypt to.
func (c *writeConfig) checkRecipients(to pgp.Keyring) error {
	to, _, err := joinCopies(to)
	if err != nil {
		return err
	}
	for _, r := range to {
		// With no key at all, encrypting gives the error.
		if keys := r.EncryptionKeys(c.at, c.policy); len(keys) > 0 && passedOver(r, keys, encryption, c.at, c.policy) {
			return fmt.Errorf("openpgp: recipient %X: %w", r.Fingerprint(), errUnjudged)
		}
	}
	return nil
}

func (c *writeConfig) signersWithHash(signers []pgp.Signer) []pgp.Signer {
	signers = slices.Clone(signers)
	for i := range signers {
		if signers[i].Hash == 0 {
			signers[i].Hash = c.hash
		}
	}
	return signers
}

// oneDigest has all signers use one digest, the longest of those they would
// choose: RFC 3156 section 5 lets micalg name only one.
func oneDigest(signers []pgp.Signer, opts *pgp.SignOptions) ([]pgp.Signer, error) {
	var longest crypto.Hash
	named := map[crypto.Hash]bool{}
	for _, s := range signers {
		if s.Certificate == nil {
			return nil, errors.New("openpgp: a signer has no certificate")
		}
		h, err := s.DigestAlgorithm(opts)
		if err != nil {
			return nil, err
		}
		if s.Hash != 0 {
			named[s.Hash] = true
		}
		if longest == 0 || h.Size() > longest.Size() {
			longest = h
		}
	}
	if len(named) > 1 {
		return nil, errors.New("openpgp: the signers of a multipart/signed use one digest")
	}
	for h := range named {
		longest = h
	}
	for i := range signers {
		signers[i].Hash = longest
	}
	return signers, nil
}

func (c *writeConfig) signOptions() pgp.SignOptions {
	return pgp.SignOptions{Passphrase: c.unlock, Time: c.at, Policy: c.policy}
}

// protect puts the protected headers into the entity and returns the fields to
// write outside it.
func (c *writeConfig) protect(outer []eml.Field, entity *eml.Message, inside bool, hp string) ([]eml.Field, error) {
	if len(c.headers) == 0 {
		return outer, nil
	}
	var names []string
	for _, f := range c.headers {
		names = append(names, lower(f.Name()))
	}
	outer = slices.DeleteFunc(outer, func(f eml.Field) bool { return slices.Contains(names, lower(f.Name())) })
	outer = append(outer, c.headers...)
	if !inside {
		return outer, nil
	}
	h := &entity.Root.Header
	value := "text/plain; charset=us-ascii"
	if f, ok := h.Lookup("Content-Type"); ok {
		value = strings.TrimSpace(string(toCRLF(f.Raw())))
		value = strings.TrimRight(strings.NewReplacer("\r\n", "").Replace(value), "; \t")
	}
	if _, params := entity.Root.ContentType(); params.Get("hp") == "" {
		value += `; hp="` + hp + `"`
	}
	// Readers older than RFC 9788 look for this one.
	if _, params := entity.Root.ContentType(); params.Get("protected-headers") == "" {
		value += `; protected-headers="v1"`
	}
	if err := h.Set("Content-Type", value); err != nil {
		return nil, err
	}
	for _, f := range c.headers {
		if err := h.Insert(h.Len(), f); err != nil {
			return nil, err
		}
	}
	return outer, nil
}

func informational(f eml.Field) bool {
	n := lower(f.Name())
	return n == "keywords" || n == "comments"
}

// recordOuter copies into the entity, as HP-Outer fields, the header fields
// written outside the encryption (RFC 9788 sections 2.2 and 5.2), so that a
// reader can tell which were kept from view.
func recordOuter(entity *eml.Message, outer []eml.Field) error {
	h := &entity.Root.Header
	for _, f := range outer {
		_, value, _ := bytes.Cut(sender.FieldLine(f), []byte(":"))
		line := append([]byte("HP-Outer: "+f.Name()+":"), value...)
		m, err := eml.Parse(append(line, '\r', '\n'))
		if err != nil {
			return err
		}
		if err := h.Insert(h.Len(), m.Root.Header.At(0)); err != nil {
			return err
		}
	}
	return nil
}

// boundaryFor returns the boundary to use around the parts.
func (c *writeConfig) boundaryFor(content []byte) (string, error) {
	b := c.boundary
	if b == "" {
		for b == "" || bytes.Contains(content, []byte("--"+b)) {
			var random [18]byte
			rand.Read(random[:])
			b = "pgp-" + hex.EncodeToString(random[:])
		}
		return b, nil
	}
	if !validBoundary(b) {
		return "", errors.New("openpgp: not a boundary of RFC 2046 section 5.1.1")
	}
	if bytes.Contains(content, []byte("--"+b)) {
		return "", eml.ErrBoundaryInContent
	}
	return b, nil
}

func validBoundary(b string) bool {
	if len(b) == 0 || len(b) > 70 || strings.HasSuffix(b, " ") {
		return false
	}
	for _, c := range []byte(b) {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("'()+_,-./:=? ", c) >= 0) {
			return false
		}
	}
	return true
}

func header(outer []eml.Field) *bytes.Buffer {
	out := &bytes.Buffer{}
	for _, f := range outer {
		out.Write(sender.FieldLine(f))
	}
	out.WriteString("MIME-Version: 1.0\r\n")
	return out
}

// Sign signs a message and returns a new multipart/signed (RFC 3156 section 5);
// m is not changed.
//
// What is signed is the MIME entity of m: its Content-* header fields and its
// body, brought into canonical form: CRLF line endings, and parts that a
// transport could change re-encoded. The other header fields, From and Subject
// among them, stay outside and are not signed; [WithProtectedHeaders] signs a
// copy of them. Bcc and Resent-Bcc are left out of the new message.
//
// The error matches [onecrypto.ErrLimit] when a signer's key cannot be judged
// within the limit on signature checks. That includes a signer without a named
// subkey whose newer signing subkey may have been left unjudged: another key
// is not used in its place.
func Sign(m *eml.Message, signers []pgp.Signer, opts ...WriteOption) (*eml.Message, error) {
	cfg, err := writeOptions(opts)
	if err != nil {
		return nil, err
	}
	if len(signers) == 0 {
		return nil, errors.New("openpgp: no signer")
	}
	if err := cfg.checkSigners(signers); err != nil {
		return nil, err
	}
	outer, c, err := split(m)
	if err != nil {
		return nil, err
	}
	if outer, err = cfg.protect(outer, c, true, "clear"); err != nil {
		return nil, err
	}
	entity, err := canonical(c, true)
	if err != nil {
		return nil, err
	}
	so := cfg.signOptions()
	so.Armor = true
	if signers, err = oneDigest(cfg.signersWithHash(signers), &so); err != nil {
		return nil, err
	}
	micalg, err := pgp.MICAlg(&so, signers...)
	if err != nil {
		return nil, err
	}
	boundary, err := cfg.boundaryFor(entity)
	if err != nil {
		return nil, err
	}
	out := header(outer)
	out.WriteString("Content-Type: multipart/signed; protocol=\"application/pgp-signature\";\r\n micalg=" +
		micalg + "; boundary=\"" + boundary + "\"\r\n\r\n--" + boundary + "\r\n")
	out.Write(entity)
	out.WriteString("\r\n--" + boundary + "\r\nContent-Type: application/pgp-signature; name=\"signature.asc\"\r\n" +
		"Content-Disposition: attachment; filename=\"signature.asc\"\r\n\r\n")
	tail := "\r\n--" + boundary + "--\r\n"
	// What is signed is the part as a reader of the message gets it, so that
	// no oddity of the entity can make the two differ.
	signed, err := firstPart(append(slices.Clip(out.Bytes()), tail...))
	if err != nil {
		return nil, err
	}
	var sig bytes.Buffer
	if err := pgp.SignDetached(&sig, bytes.NewReader(signed), signers, &so); err != nil {
		return nil, err
	}
	out.Write(toCRLF(sig.Bytes()))
	out.WriteString(tail)
	return eml.Parse(out.Bytes())
}

// firstPart returns the first part of a multipart message as it is read.
func firstPart(data []byte) ([]byte, error) {
	m, err := eml.Parse(slices.Clone(data))
	if err != nil {
		return nil, err
	}
	parts := m.Root.Parts()
	if len(parts) != 2 {
		return nil, errors.New("openpgp: the message cannot be made into a multipart/signed")
	}
	var b bytes.Buffer
	if _, err := parts[0].WriteTo(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Encrypt encrypts a message to the certificates and returns a new
// multipart/encrypted (RFC 3156 section 4); m is not changed. Each certificate
// receives it on its newest usable encryption key; whether to trust the
// certificates is the caller's decision (see [ResolveRecipients]). Recipients
// are not read from the message; add the sender's certificate to keep a copy
// readable. to may be empty with [WithEncryptionPasswords].
//
// What is encrypted is the MIME entity of m, with [WithSigners] in the
// canonical form [Sign] describes. The other header fields, the subject among
// them, stay readable outside.
//
// Bcc and Resent-Bcc fields are left out of the new message: take the envelope
// recipients from m. Every recipient can read which keys a message is
// encrypted to, so when m has Bcc recipients, a certificate with no user ID of
// an address of From, Sender, To or Cc is given a hidden key ID. That hides
// which key it is, not that there is one more recipient; encrypt separately for
// each Bcc recipient to hide that too, and after [Sign], which removes Bcc, use
// [WithHiddenRecipients] or separate messages.
//
// [WithSigners] signs inside the encryption;
// encrypting the result of Sign instead keeps the signature a separate layer.
// Given the same [WithProtectedHeaders] as that Sign, only the outer fields are
// written.
//
// Nothing is written and the error matches [onecrypto.ErrLimit] when a
// recipient's or signer's key cannot be judged within the limit on signature
// checks, also where an older key could be: the newer one may be what the
// owner means to be used, or may revoke the older.
func Encrypt(m *eml.Message, to pgp.Keyring, opts ...WriteOption) (*eml.Message, error) {
	cfg, err := writeOptions(opts)
	if err != nil {
		return nil, err
	}
	if len(to) == 0 && len(cfg.passwords) == 0 {
		return nil, errors.New("openpgp: no recipient")
	}
	if err := cfg.checkSigners(cfg.signers); err != nil {
		return nil, err
	}
	if err := cfg.checkRecipients(to); err != nil {
		return nil, err
	}
	outer, c, err := split(m)
	if err != nil {
		return nil, err
	}
	if cfg.obscure != "" {
		// Keywords and comments say what the subject does, so they go inside
		// with it (RFC 9788 section 3.2.1).
		chosen := cfg.headers
		for _, f := range outer {
			same := func(h eml.Field) bool { return lower(h.Name()) == lower(f.Name()) }
			if informational(f) && !slices.ContainsFunc(chosen, same) {
				cfg.headers = append(cfg.headers, f)
			}
		}
	}
	// Signed already, the content says what it says of its header fields.
	inside := classify(c.Root) != mimeSigned
	if outer, err = cfg.protect(outer, c, inside, "cipher"); err != nil {
		return nil, err
	}
	if cfg.obscure != "" {
		placeholder, err := eml.NewField("Subject", cfg.obscure)
		if err != nil {
			return nil, err
		}
		for i, f := range outer {
			if lower(f.Name()) == "subject" {
				outer[i] = placeholder
			}
		}
		outer = slices.DeleteFunc(outer, informational)
	}
	if inside && len(cfg.headers) > 0 {
		if err := recordOuter(c, outer); err != nil {
			return nil, err
		}
	}
	entity, err := canonical(c, len(cfg.signers) > 0)
	if err != nil {
		return nil, err
	}
	eo := &pgp.EncryptOptions{
		Passwords:            cfg.passwords,
		Signers:              cfg.signersWithHash(cfg.signers),
		Sign:                 cfg.signOptions(),
		Armor:                true,
		HideRecipients:       cfg.hidden,
		NoIntendedRecipients: cfg.unnamed,
		ClassicalOnly:        cfg.classical,
		Time:                 cfg.at,
		Policy:               cfg.policy,
	}
	// The recipient list of a message is read by every recipient, so whoever
	// is only in Bcc is left out of it.
	to, eo.Hidden = blind(m, to, cfg.at, cfg.policy)
	if cfg.version1 {
		eo.Format = pgp.FormatSEIPD1
	}
	data, err := pgp.EncryptBytes(entity, to, eo)
	if err != nil {
		return nil, err
	}
	data = toCRLF(data)
	boundary, err := cfg.boundaryFor(data)
	if err != nil {
		return nil, err
	}
	out := header(outer)
	out.WriteString("Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\";\r\n boundary=\"" +
		boundary + "\"\r\n\r\n--" + boundary + "\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n" +
		"--" + boundary + "\r\nContent-Type: application/octet-stream; name=\"encrypted.asc\"\r\n" +
		"Content-Disposition: inline; filename=\"encrypted.asc\"\r\n\r\n")
	out.Write(data)
	out.WriteString("\r\n--" + boundary + "--\r\n")
	return eml.Parse(out.Bytes())
}

// blind divides the recipients into those to name and those to hide. In a
// message with Bcc recipients only a certificate with a user ID of an address
// that every recipient may see is named. Only a user ID the key certified
// counts: anyone can add another to a public certificate.
func blind(m *eml.Message, to pgp.Keyring, at time.Time, p *policy.Policy) (named, hidden pgp.Keyring) {
	headers := []*eml.Header{&m.Root.Header}
	if in := show.HeaderEntity(m); in != m.Root {
		headers = append(headers, &in.Header)
	}
	visible, bcc := sender.Recipients(headers...)
	for _, c := range to {
		seen := func(u *pgp.UserID) bool {
			return u.Attribute == nil && visible[sender.Fold(u.Email())] && c.UserIDState(u, at, p).Signature != nil
		}
		if bcc && c != nil && !slices.ContainsFunc(c.UserIDs, seen) {
			hidden = append(hidden, c)
		} else {
			named = append(named, c)
		}
	}
	return named, hidden
}
