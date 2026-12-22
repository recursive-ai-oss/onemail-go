package dkim

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrSigning is matched by errors for settings or messages that cannot be
// signed.
var ErrSigning = errors.New("dkim: cannot sign")

func signingError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrSigning}, args...)...)
}

var defaultHeaders = []string{
	"From", "Sender", "Reply-To", "Subject", "Date", "Message-ID", "To", "Cc",
	"MIME-Version", "Content-Type", "Content-Transfer-Encoding", "Content-ID", "Content-Description",
	"Resent-Date", "Resent-From", "Resent-Sender", "Resent-To", "Resent-Cc", "Resent-Message-ID",
	"In-Reply-To", "References",
	"List-Id", "List-Help", "List-Unsubscribe", "List-Subscribe", "List-Post", "List-Owner", "List-Archive",
}

// DefaultHeaders returns the fields a Signer signs when not told otherwise,
// after RFC 6376 section 5.4.1. A Sealer adds DKIM-Signature to them.
func DefaultHeaders() []string { return slices.Clone(defaultHeaders) }

type signConfig struct {
	identity     string
	algorithm    Algorithm
	header, body Canonicalization
	headers      []string
	overSign     bool
	bodyLength   bool
	noTimestamp  bool
	lifetime     time.Duration
	now          func() time.Time
}

// SignOption changes how a Signer or Sealer signs.
type SignOption func(*signConfig)

// WithIdentity sets i=, which must be in the signing domain or a subdomain of
// it. A Sealer has no identity.
func WithIdentity(identity string) SignOption { return func(c *signConfig) { c.identity = identity } }

// WithAlgorithm states the algorithm; it must be the key's. rsa-sha1 is refused.
func WithAlgorithm(a Algorithm) SignOption { return func(c *signConfig) { c.algorithm = a } }

// WithCanonicalization sets c=. The default, and the meaning of "", is relaxed
// for both.
func WithCanonicalization(header, body Canonicalization) SignOption {
	return func(c *signConfig) { c.header, c.body = header, body }
}

// WithHeaders sets the names of the fields to sign, in place of DefaultHeaders.
// From is always signed.
func WithHeaders(names ...string) SignOption {
	return func(c *signConfig) { c.headers = slices.Clone(names) }
}

// WithOverSigning lists each name once more than the message has it, so that
// adding such a field later breaks the signature (RFC 6376 section 8.15).
func WithOverSigning() SignOption { return func(c *signConfig) { c.overSign = true } }

// WithBodyLength writes l=. Verifiers may then accept appended content, so this
// is rarely wanted (RFC 6376 section 8.2).
func WithBodyLength() SignOption { return func(c *signConfig) { c.bodyLength = true } }

// WithoutTimestamp leaves out t=.
func WithoutTimestamp() SignOption { return func(c *signConfig) { c.noTimestamp = true } }

// WithLifetime writes x=, that long after the signing time.
func WithLifetime(d time.Duration) SignOption { return func(c *signConfig) { c.lifetime = d } }

// WithSigningClock sets the signing time. The default is time.Now.
func WithSigningClock(now func() time.Time) SignOption { return func(c *signConfig) { c.now = now } }

// Signer adds DKIM signatures. It is safe for concurrent use when its key is.
type Signer struct {
	signConfig
	domain, selector string
	key              crypto.Signer
}

// NewSigner returns a signer for the key published at
// selector._domainkey.domain. The key is a *rsa.PrivateKey of at least 2048
// bits, an ed25519.PrivateKey, or any crypto.Signer with such a public key.
// Errors match ErrSigning or ErrSigningKey.
func NewSigner(domain, selector string, key crypto.Signer, opts ...SignOption) (*Signer, error) {
	s := &Signer{domain: domain, selector: selector, key: key}
	s.now = time.Now
	for _, o := range opts {
		o(&s.signConfig)
	}
	if key == nil {
		return nil, ErrSigningKey
	}
	if err := checkSigningKey(key.Public()); err != nil {
		return nil, err
	}
	natural := RSASHA256
	if _, ok := key.Public().(ed25519.PublicKey); ok {
		natural = Ed25519SHA256
	}
	if s.algorithm == "" {
		s.algorithm = natural
	} else if s.algorithm != natural {
		return nil, signingError("algorithm %q does not suit the key", s.algorithm)
	}
	for _, c := range []*Canonicalization{&s.header, &s.body} {
		switch *c {
		case "":
			*c = Relaxed
		case Simple, Relaxed:
		default:
			return nil, signingError("unknown canonicalisation %q", *c)
		}
	}
	if !isDomain(domain) || !isDomain(selector) {
		return nil, signingError("domain and selector must be plain DNS names")
	}
	if s.identity != "" {
		if len(s.identity) > 320 || strings.ContainsFunc(s.identity, func(c rune) bool { return c < 0x20 || c == 0x7F }) {
			return nil, signingError("identity is too long or has control characters")
		}
		if _, ok := identityInDomain(s.identity, domain); !ok {
			return nil, signingError("identity is outside the domain")
		}
	}
	for _, n := range s.headers {
		if !isSignableName(n) {
			return nil, signingError("%q is not a header field name that can be listed", n)
		}
	}
	return s, nil
}

// isSignableName reports a field name (RFC 5322 section 3.6.8) that can stand in
// h=, where ";" would end the tag.
func isSignableName(n string) bool {
	for i := 0; i < len(n); i++ {
		if c := n[i]; c <= ' ' || c >= 0x7F || c == ':' || c == ';' {
			return false
		}
	}
	return n != "" && len(n) <= 200
}

// Algorithm returns the algorithm the signer uses.
func (s *Signer) Algorithm() Algorithm { return s.algorithm }

// KeyRecord returns the record to publish for the signer's key.
func (s *Signer) KeyRecord() KeyRecord {
	k, _ := NewKeyRecord(s.key.Public())
	return k
}

// Sign returns the message with a DKIM-Signature field on top, the original
// bytes unchanged after it.
func (s *Signer) Sign(msg []byte) ([]byte, error) {
	h, err := s.Header(msg)
	if err != nil {
		return nil, err
	}
	return append(h, msg...), nil
}

// Header returns the DKIM-Signature field for the message, folded and ending in
// the message's line ending. The message must have a From field.
func (s *Signer) Header(msg []byte) ([]byte, error) {
	m, _ := splitMessage(msg, -1)
	if len(m.byName["from"]) == 0 {
		return nil, signingError("the message has no From field")
	}
	headers := s.headers
	if headers == nil {
		headers = defaultHeaders
	}
	identity := ""
	if s.identity != "" {
		identity = qpEncode(s.identity)
	}
	return s.messageSignature(m, headers, identity, 0)
}

// signedNames lists the h= names: each wanted name once per field the message
// has, and once more when over-signing.
func (s *signConfig) signedNames(m *message, headers []string) []string {
	var names []string
	seen := map[string]bool{}
	for _, n := range append([]string{"From"}, headers...) {
		l := lower(n)
		if seen[l] {
			continue
		}
		seen[l] = true
		count := len(m.byName[l])
		if s.overSign {
			count++
		}
		for range count {
			names = append(names, n)
		}
	}
	return names
}

// messageSignature writes a DKIM-Signature, or with an instance an
// ARC-Message-Signature.
func (s *Signer) messageSignature(m *message, headers []string, identity string, instance int) ([]byte, error) {
	f := folder{eol: m.eol()}
	if instance == 0 {
		f.start("DKIM-Signature:")
		f.tag("v=1")
	} else {
		f.start("ARC-Message-Signature:")
		f.tag("i=" + strconv.Itoa(instance))
	}
	f.tag("a=" + string(s.algorithm))
	f.tag("c=" + string(s.header) + "/" + string(s.body))
	f.tag("d=" + s.domain)
	f.tag("s=" + s.selector)
	if identity != "" {
		f.tag("i=" + identity)
	}
	now := s.now().Unix()
	if !s.noTimestamp {
		f.tag("t=" + strconv.FormatInt(now, 10))
	}
	if s.lifetime > 0 {
		f.tag("x=" + strconv.FormatInt(now+max(1, int64(s.lifetime/time.Second)), 10))
	}
	names := s.signedNames(m, headers)
	f.list("h=", names)
	body := hashBody(m.data[m.body:], bodyKey{s.body, crypto.SHA256, -1})
	if s.bodyLength {
		f.tag("l=" + strconv.FormatInt(body.total, 10))
	}
	f.tag("bh=" + base64.StdEncoding.EncodeToString(body.sum))
	picked, _, _ := m.selection(names, -1)
	return f.sign(s, func(own []byte) []byte {
		return signatureHash(m, crypto.SHA256, picked, own, s.header)
	})
}

func (s *Signer) signDigest(digest []byte) ([]byte, error) {
	opts := crypto.Hash(0)
	if s.algorithm != Ed25519SHA256 {
		if _, ok := s.key.Public().(*rsa.PublicKey); !ok {
			return nil, ErrSigningKey
		}
		opts = crypto.SHA256
	}
	return s.key.Sign(rand.Reader, digest, opts)
}

// folder writes a tag list folded at 78 columns where the values allow.
type folder struct {
	b    []byte
	eol  string
	line int
}

func (f *folder) start(name string) {
	f.b = append(f.b, name...)
	f.line = len(name)
}

// piece appends text, on a new line when it does not fit.
func (f *folder) piece(space, text string) {
	if f.line+len(space)+len(text) > 77 {
		f.b = append(f.b, f.eol...)
		f.b = append(f.b, ' ')
		f.line = 1
	} else {
		f.b = append(f.b, space...)
		f.line += len(space)
	}
	f.b = append(f.b, text...)
	f.line += len(text)
}

func (f *folder) tag(t string) { f.piece(" ", t+";") }

func (f *folder) list(tag string, names []string) {
	space, text := " ", tag
	for i, n := range names {
		sep := ":"
		if i == len(names)-1 {
			sep = ";"
		}
		f.piece(space, text+n+sep)
		space, text = "", ""
	}
}

// sign ends the field with b=, signing the digest of the field as it stands
// without the value.
func (f *folder) sign(s *Signer, digest func(own []byte) []byte) ([]byte, error) {
	f.piece(" ", "b=")
	sig, err := s.signDigest(digest(f.b))
	if err != nil {
		return nil, err
	}
	v := base64.StdEncoding.EncodeToString(sig)
	for len(v) > 0 {
		n := 76 - f.line
		if n < 4 {
			f.b = append(f.b, f.eol...)
			f.b = append(f.b, ' ')
			f.line = 1
			n = 75
		}
		n = min(n, len(v))
		f.b = append(f.b, v[:n]...)
		f.line += n
		v = v[n:]
	}
	return append(f.b, f.eol...), nil
}

func qpEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7F || c == ';' || c == '=' {
			fmt.Fprintf(&b, "=%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
