package krb5

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"hash"
)

// EncryptionType is a Kerberos encryption type number.
type EncryptionType int32

// The supported encryption types.
const (
	AES128SHA1   EncryptionType = 17 // aes128-cts-hmac-sha1-96, RFC 3962
	AES256SHA1   EncryptionType = 18 // aes256-cts-hmac-sha1-96, RFC 3962
	AES128SHA256 EncryptionType = 19 // aes128-cts-hmac-sha256-128, RFC 8009
	AES256SHA384 EncryptionType = 20 // aes256-cts-hmac-sha384-192, RFC 8009
)

type profile struct {
	name       string
	keyLen     int
	derivedLen int // of the integrity and checksum keys
	macLen     int
	iterations int // string-to-key default
	checksum   int32
	hash       func() hash.Hash
	sha2       bool
}

var profiles = map[EncryptionType]*profile{
	AES128SHA1:   {"aes128-cts-hmac-sha1-96", 16, 16, 12, 4096, 15, sha1.New, false},
	AES256SHA1:   {"aes256-cts-hmac-sha1-96", 32, 32, 12, 4096, 16, sha1.New, false},
	AES128SHA256: {"aes128-cts-hmac-sha256-128", 16, 16, 16, 32768, 19, sha256.New, true},
	AES256SHA384: {"aes256-cts-hmac-sha384-192", 32, 24, 24, 32768, 20, sha512.New384, true},
}

// defaultTypes is what is offered when the configuration names none.
var defaultTypes = []EncryptionType{AES256SHA384, AES128SHA256, AES256SHA1, AES128SHA1}

var refusedNames = map[EncryptionType]string{
	1: "des-cbc-crc", 2: "des-cbc-md4", 3: "des-cbc-md5", 16: "des3-cbc-sha1",
	23: "rc4-hmac", 24: "rc4-hmac-exp",
}

// String returns the registered name.
func (t EncryptionType) String() string {
	if p := profiles[t]; p != nil {
		return p.name
	}
	if n := refusedNames[t]; n != "" {
		return n
	}
	return fmt.Sprintf("encryption type %d", int32(t))
}

func (t EncryptionType) profile() (*profile, error) {
	if p := profiles[t]; p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrEncryptionType, t)
}

// Key is a secret key and the encryption type it is for.
type Key struct {
	Type  EncryptionType
	Value []byte
}

// String names the type and leaves the secret out.
func (k Key) String() string { return k.Type.String() + " key" }

func (k Key) profile() (*profile, error) {
	p, err := k.Type.profile()
	if err == nil && len(k.Value) != p.keyLen {
		err = fmt.Errorf("%w: %s key of %d bytes", ErrFormat, k.Type, len(k.Value))
	}
	return p, err
}

// stringToKey derives a key from a password, as RFC 3962 and RFC 8009 define.
// An iterations of zero takes the type's default.
func stringToKey(t EncryptionType, password, salt string, iterations int) (Key, error) {
	p, err := t.profile()
	if err != nil {
		return Key{}, err
	}
	if iterations == 0 {
		iterations = p.iterations
	}
	if iterations < 0 {
		return Key{}, fmt.Errorf("%w: negative iteration count", ErrFormat)
	}
	if p.sha2 {
		// RFC 8009 section 4: the salt is prefixed with the type's name.
		salt = p.name + "\x00" + salt
	}
	tkey, err := pbkdf2.Key(p.hash, password, []byte(salt), iterations, p.keyLen)
	if err != nil {
		return Key{}, fmt.Errorf("krb5: %w", err)
	}
	value, err := p.derive(tkey, []byte("kerberos"), p.keyLen)
	if err != nil {
		return Key{}, err
	}
	return Key{t, value}, nil
}

func randomKey(t EncryptionType) (Key, error) {
	p, err := t.profile()
	if err != nil {
		return Key{}, err
	}
	return Key{t, randomBytes(p.keyLen)}, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails since Go 1.24
	return b
}

// derive is DK of RFC 3961 section 5.1, or KDF-HMAC-SHA2 of RFC 8009 section
// 3 for the SHA-2 types.
func (p *profile) derive(base, constant []byte, length int) ([]byte, error) {
	if p.sha2 {
		m := hmac.New(p.hash, base)
		m.Write([]byte{0, 0, 0, 1})
		m.Write(constant)
		m.Write([]byte{0})
		m.Write(binary.BigEndian.AppendUint32(nil, uint32(length*8)))
		return m.Sum(nil)[:length], nil
	}
	block, err := aes.NewCipher(base)
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	in := nfold(constant, aes.BlockSize)
	var out []byte
	for len(out) < length {
		block.Encrypt(in, in)
		out = append(out, in...)
	}
	return out[:length], nil
}

// The last octet of a derivation constant says what the key is for.
const (
	forChecksum   = 0x99
	forEncryption = 0xaa
	forIntegrity  = 0x55
)

func (p *profile) usageKey(base []byte, usage uint32, kind byte) ([]byte, error) {
	length := p.derivedLen
	if kind == forEncryption {
		length = p.keyLen
	}
	return p.derive(base, append(binary.BigEndian.AppendUint32(nil, usage), kind), length)
}

func (p *profile) mac(key []byte, parts ...[]byte) []byte {
	m := hmac.New(p.hash, key)
	for _, b := range parts {
		m.Write(b)
	}
	return m.Sum(nil)[:p.macLen]
}

// encryptRandom protects plaintext under the key for one key usage number (RFC 4120
// section 7.5.1), with a random confounder.
func (k Key) encryptRandom(usage uint32, plaintext []byte) ([]byte, error) {
	return k.encrypt(usage, randomBytes(aes.BlockSize), plaintext)
}

func (k Key) encrypt(usage uint32, confounder, plaintext []byte) ([]byte, error) {
	p, err := k.profile()
	if err != nil {
		return nil, err
	}
	ke, err := p.usageKey(k.Value, usage, forEncryption)
	if err != nil {
		return nil, err
	}
	ki, err := p.usageKey(k.Value, usage, forIntegrity)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(ke)
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	data := append(append([]byte(nil), confounder...), plaintext...)
	out := ctsEncrypt(block, data)
	if p.sha2 {
		// RFC 8009 section 5: the MAC covers the cipher state (zero) and
		// the ciphertext; RFC 3962 covers the plaintext.
		return append(out, p.mac(ki, make([]byte, aes.BlockSize), out)...), nil
	}
	return append(out, p.mac(ki, data)...), nil
}

// decrypt checks and removes the protection of encryptRandom. Altered data, another
// key or another usage give ErrIntegrity.
func (k Key) decrypt(usage uint32, ciphertext []byte) ([]byte, error) {
	p, err := k.profile()
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < aes.BlockSize+p.macLen {
		return nil, ErrIntegrity
	}
	ke, err := p.usageKey(k.Value, usage, forEncryption)
	if err != nil {
		return nil, err
	}
	ki, err := p.usageKey(k.Value, usage, forIntegrity)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(ke)
	if err != nil {
		return nil, fmt.Errorf("krb5: %w", err)
	}
	body, sum := ciphertext[:len(ciphertext)-p.macLen], ciphertext[len(ciphertext)-p.macLen:]
	if p.sha2 && !hmac.Equal(sum, p.mac(ki, make([]byte, aes.BlockSize), body)) {
		return nil, ErrIntegrity
	}
	data := ctsDecrypt(block, body)
	if !p.sha2 && !hmac.Equal(sum, p.mac(ki, data)) {
		return nil, ErrIntegrity
	}
	return data[aes.BlockSize:], nil
}

// checksum returns the keyed checksum of the key's type over data for one key
// usage number.
func (k Key) checksum(usage uint32, data []byte) ([]byte, error) {
	p, err := k.profile()
	if err != nil {
		return nil, err
	}
	kc, err := p.usageKey(k.Value, usage, forChecksum)
	if err != nil {
		return nil, err
	}
	return p.mac(kc, data), nil
}

// ctsEncrypt is CBC with ciphertext stealing (RFC 3962 section 5) and a zero
// initial vector. data holds at least one block.
func ctsEncrypt(block cipher.Block, data []byte) []byte {
	const n = aes.BlockSize
	padded := make([]byte, (len(data)+n-1)/n*n)
	copy(padded, data)
	cipher.NewCBCEncrypter(block, make([]byte, n)).CryptBlocks(padded, padded)
	if len(data) > n {
		// The last two blocks change places.
		var last [n]byte
		end := len(padded)
		copy(last[:], padded[end-n:])
		copy(padded[end-n:], padded[end-2*n:end-n])
		copy(padded[end-2*n:], last[:])
	}
	return padded[:len(data)]
}

func ctsDecrypt(block cipher.Block, data []byte) []byte {
	const n = aes.BlockSize
	out := make([]byte, len(data))
	if len(data) == n {
		block.Decrypt(out, data)
		return out
	}
	tail := (len(data)-1)%n + 1 // length of the final, possibly short, block
	head := len(data) - n - tail
	prev := make([]byte, n)
	if head > 0 {
		cipher.NewCBCDecrypter(block, prev).CryptBlocks(out[:head], data[:head])
		copy(prev, data[head-n:head])
	}
	// data[head:head+n] is the encryption of the padded final block; what
	// follows is the start of the block before it.
	var last, stolen [n]byte
	block.Decrypt(last[:], data[head:head+n])
	copy(stolen[:], data[head+n:])
	copy(stolen[tail:], last[tail:])
	for i := range tail {
		out[head+n+i] = last[i] ^ stolen[i]
	}
	block.Decrypt(last[:], stolen[:])
	for i := range n {
		out[head+i] = last[i] ^ prev[i]
	}
	return out
}

// nfold is the n-fold operation of RFC 3961 section 5.1: copies of in, each
// rotated 13 bits further right, are laid end to end up to the least common
// multiple of the lengths, cut into pieces of size bytes and added with
// end-around carry.
func nfold(in []byte, size int) []byte {
	gcd, b := len(in), size
	for b != 0 {
		gcd, b = b, gcd%b
	}
	total := len(in) / gcd * size
	bits := len(in) * 8
	buf := make([]byte, total)
	for i := range total {
		copyNo := i / len(in)
		for j := range 8 {
			src := ((i%len(in)*8+j-13*copyNo)%bits + bits) % bits
			buf[i] |= (in[src/8] >> (7 - src%8) & 1) << (7 - j)
		}
	}
	out := make([]byte, size)
	carry := 0
	for i := total - 1; i >= 0; i-- {
		carry += int(out[i%size]) + int(buf[i])
		out[i%size] = byte(carry)
		carry >>= 8
	}
	for carry != 0 {
		for i := size - 1; i >= 0; i-- {
			carry += int(out[i])
			out[i] = byte(carry)
			carry >>= 8
		}
	}
	return out
}
