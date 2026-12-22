package dkim

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
)

// Bounds on a key record, applied before anything is decoded.
const (
	maxRecordChars = 8192
	maxKeyBytes    = 2400
	maxRSABits     = 8192
	minSigningBits = 2048
)

// KeyError says why a key record cannot be used.
type KeyError string

// The reasons.
const (
	KeyTooLargeRecord     KeyError = "too-large"
	KeyMalformedTagList   KeyError = "malformed-tag-list"
	KeyDuplicateTag       KeyError = "duplicate-tag"
	KeyUnsupportedVersion KeyError = "unsupported-version"
	KeyMissingPublicKey   KeyError = "missing-public-key"
	KeyInvalidBase64      KeyError = "invalid-base64"
	KeyUnsupportedType    KeyError = "unsupported-key-type"
	KeyInvalidPublicKey   KeyError = "invalid-public-key"
	KeyTooLarge           KeyError = "key-too-large"
)

// Error implements error.
func (e KeyError) Error() string { return "dkim: key record: " + string(e) }

// KeyRecord is a DKIM key record (RFC 6376 section 3.6.1, RFC 8463).
type KeyRecord struct {
	// Type is the k= value, "rsa" or "ed25519".
	Type string
	// PublicKey is the decoded p= value, empty for a revoked key.
	PublicKey []byte
	// Bits is the size of the key: the modulus for RSA, 256 for Ed25519, 0
	// for a revoked key.
	Bits int
	// Revoked reports an empty p=.
	Revoked bool
	// Testing and Strict are the t= flags "y" and "s".
	Testing, Strict bool
	// HashAlgorithms is h= in lower case, nil when any is allowed.
	HashAlgorithms []string
	// ServiceTypes is s=, "*" when the record does not say.
	ServiceTypes []string
	// Notes is n= as written.
	Notes string

	key crypto.PublicKey
}

// Key returns the public key, a *rsa.PublicKey or an ed25519.PublicKey, or nil
// for a revoked key or a KeyRecord not made by ParseKeyRecord or NewKeyRecord.
func (k KeyRecord) Key() crypto.PublicKey { return k.key }

// AppliesToEmail reports whether s= allows signing mail.
func (k KeyRecord) AppliesToEmail() bool {
	return slices.Contains(k.ServiceTypes, "*") || slices.Contains(k.ServiceTypes, "email")
}

// String returns the text to publish: v=, k= and p=, with t=, h= and s= where
// they differ from the defaults.
func (k KeyRecord) String() string {
	var b strings.Builder
	b.WriteString("v=DKIM1; k=" + k.Type)
	if k.HashAlgorithms != nil {
		b.WriteString("; h=" + strings.Join(k.HashAlgorithms, ":"))
	}
	if len(k.ServiceTypes) > 0 && !slices.Equal(k.ServiceTypes, []string{"*"}) {
		b.WriteString("; s=" + strings.Join(k.ServiceTypes, ":"))
	}
	var flags []string
	if k.Testing {
		flags = append(flags, "y")
	}
	if k.Strict {
		flags = append(flags, "s")
	}
	if flags != nil {
		b.WriteString("; t=" + strings.Join(flags, ":"))
	}
	b.WriteString("; p=" + base64.StdEncoding.EncodeToString(k.PublicKey))
	return b.String()
}

// NewKeyRecord returns the record that publishes a public key, a *rsa.PublicKey
// or an ed25519.PublicKey.
func NewKeyRecord(public crypto.PublicKey) (KeyRecord, error) {
	k := KeyRecord{ServiceTypes: []string{"*"}}
	switch p := public.(type) {
	case *rsa.PublicKey:
		der, err := x509.MarshalPKIXPublicKey(p)
		if err != nil {
			return k, KeyInvalidPublicKey
		}
		k.Type, k.PublicKey, k.Bits, k.key = "rsa", der, p.N.BitLen(), p
	case ed25519.PublicKey:
		if len(p) != ed25519.PublicKeySize {
			return k, KeyInvalidPublicKey
		}
		k.Type, k.PublicKey, k.Bits, k.key = "ed25519", bytes.Clone(p), 256, p
	default:
		return k, KeyUnsupportedType
	}
	return k, nil
}

// ParseKeyRecord parses the text of a DKIM key record. The record is bounded
// before it is decoded: 8,192 characters, 2,400 decoded bytes, RSA up to 8,192
// bits. p= may hold a SubjectPublicKeyInfo or a bare PKCS #1 key for RSA, and
// the 32 raw bytes or a SubjectPublicKeyInfo for Ed25519. The error is a
// KeyError.
func ParseKeyRecord(record string) (KeyRecord, error) {
	k := KeyRecord{Type: "rsa", ServiceTypes: []string{"*"}}
	if len(record) > maxRecordChars {
		return k, KeyTooLargeRecord
	}
	tags, err := ParseTags([]byte(record))
	switch {
	case errors.Is(err, ErrDuplicateTag):
		return k, KeyDuplicateTag
	case err != nil:
		return k, KeyMalformedTagList
	}
	if v, ok := tags.Get("v"); ok && v != "DKIM1" {
		return k, KeyUnsupportedVersion
	}
	p, ok := tags.Get("p")
	if !ok {
		return k, KeyMissingPublicKey
	}
	if v, ok := tags.Get("k"); ok {
		k.Type = v
	}
	list := func(s string) []string {
		out := strings.Split(lower(stripFWS(s)), ":")
		return slices.DeleteFunc(out, func(s string) bool { return s == "" })
	}
	if v, ok := tags.Get("h"); ok {
		k.HashAlgorithms = list(v)
	}
	if v, ok := tags.Get("s"); ok {
		k.ServiceTypes = list(v)
	}
	if v, ok := tags.Get("t"); ok {
		flags := list(v)
		k.Testing, k.Strict = slices.Contains(flags, "y"), slices.Contains(flags, "s")
	}
	k.Notes, _ = tags.Get("n")
	if k.Type != "rsa" && k.Type != "ed25519" {
		return k, KeyUnsupportedType
	}
	p = stripFWS(p)
	if p == "" {
		k.Revoked = true
		return k, nil
	}
	if len(p) > base64.StdEncoding.EncodedLen(maxKeyBytes) {
		return k, KeyTooLargeRecord
	}
	der, err := base64.StdEncoding.DecodeString(p)
	if err != nil {
		return k, KeyInvalidBase64
	}
	if len(der) > maxKeyBytes {
		return k, KeyTooLargeRecord
	}
	k.PublicKey = der
	if k.Type == "ed25519" && len(der) == ed25519.PublicKeySize {
		k.key, k.Bits = ed25519.PublicKey(der), 256
		return k, nil
	}
	var public any
	if public, err = x509.ParsePKIXPublicKey(der); err != nil && k.Type == "rsa" {
		public, err = x509.ParsePKCS1PublicKey(der)
	}
	if err != nil {
		return k, KeyInvalidPublicKey
	}
	switch key := public.(type) {
	case *rsa.PublicKey:
		if k.Type != "rsa" {
			return k, KeyInvalidPublicKey
		}
		k.Bits = key.N.BitLen()
		if k.Bits > maxRSABits {
			return k, KeyTooLarge
		}
		if key.E < 3 || key.E&1 == 0 || key.N.Bit(0) == 0 {
			return k, KeyInvalidPublicKey
		}
		k.key = key
	case ed25519.PublicKey:
		if k.Type != "ed25519" {
			return k, KeyInvalidPublicKey
		}
		k.key, k.Bits, k.PublicKey = key, 256, []byte(key)
	default:
		return k, KeyInvalidPublicKey
	}
	return k, nil
}

// verifyDigest checks a signature over a SHA-1 or SHA-256 digest.
func verifyDigest(public crypto.PublicKey, h crypto.Hash, digest, sig []byte) bool {
	switch p := public.(type) {
	case ed25519.PublicKey:
		// RFC 8463 section 3: Ed25519 signs the SHA-256 digest.
		return ed25519.Verify(p, digest, sig)
	case *rsa.PublicKey:
		if p.N.BitLen() >= 1024 {
			return rsa.VerifyPKCS1v15(p, h, digest, sig) == nil
		}
		return verifyShortRSA(p, h, digest, sig)
	}
	return false
}

var digestPrefix = map[crypto.Hash]string{
	crypto.SHA1:   "\x30\x21\x30\x09\x06\x05\x2b\x0e\x03\x02\x1a\x05\x00\x04\x14",
	crypto.SHA256: "\x30\x31\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x01\x05\x00\x04\x20",
}

// verifyShortRSA is RSASSA-PKCS1-v1_5 verification (RFC 8017 section 8.2.2) for
// the keys under 1024 bits that crypto/rsa refuses. It is used only when a
// caller lowers the minimum; verification handles no secret.
func verifyShortRSA(p *rsa.PublicKey, h crypto.Hash, digest, sig []byte) bool {
	size := (p.N.BitLen() + 7) / 8
	t := append([]byte(digestPrefix[h]), digest...)
	s := new(big.Int).SetBytes(sig)
	if len(sig) != size || size < len(t)+11 || s.Cmp(p.N) >= 0 {
		return false
	}
	want := bytes.Repeat([]byte{0xFF}, size)
	want[0], want[1], want[size-len(t)-1] = 0, 1, 0
	copy(want[size-len(t):], t)
	got := s.Exp(s, big.NewInt(int64(p.E)), p.N).FillBytes(make([]byte, size))
	return bytes.Equal(got, want)
}

// ErrSigningKey is matched by errors for keys that may not sign.
var ErrSigningKey = errors.New("dkim: unusable signing key")

func checkSigningKey(public crypto.PublicKey) error {
	switch p := public.(type) {
	case *rsa.PublicKey:
		if p.N.BitLen() < minSigningBits {
			return errors.Join(ErrSigningKey, errors.New("dkim: RSA keys under 2048 bits may not sign"))
		}
		if p.N.BitLen() > maxRSABits {
			return errors.Join(ErrSigningKey, errors.New("dkim: RSA key over 8192 bits"))
		}
	case ed25519.PublicKey:
		if len(p) != ed25519.PublicKeySize {
			return ErrSigningKey
		}
	default:
		return errors.Join(ErrSigningKey, errors.New("dkim: the key is neither RSA nor Ed25519"))
	}
	return nil
}

// ParsePrivateKey reads a PEM private key for signing: PKCS #8 with RSA or
// Ed25519, or PKCS #1 RSA. Encrypted keys and RSA under 2048 bits are refused.
// Errors match ErrSigningKey.
func ParsePrivateKey(pemData []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(pemData)
	if block == nil {
		return nil, errors.Join(ErrSigningKey, errors.New("dkim: no PEM block"))
	}
	var key any
	var err error
	switch block.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	default:
		return nil, errors.Join(ErrSigningKey, errors.New("dkim: the PEM block is not a private key"))
	}
	if err != nil {
		return nil, errors.Join(ErrSigningKey, err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, ErrSigningKey
	}
	if err := checkSigningKey(signer.Public()); err != nil {
		return nil, err
	}
	return signer, nil
}
