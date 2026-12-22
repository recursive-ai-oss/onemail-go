package smime_test

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"io"
	"testing"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
)

// token stands for a key held in a device: a crypto.Decrypter that is not an
// *rsa.PrivateKey.
type token struct{ key crypto.Decrypter }

func (k token) Public() crypto.PublicKey { return k.key.Public() }
func (k token) Decrypt(r io.Reader, b []byte, o crypto.DecrypterOpts) ([]byte, error) {
	return k.key.Decrypt(r, b, o)
}

func TestTokenKeyAndPKCS1v15(t *testing.T) {
	alice := pki().alice
	secret := []byte("a fixed secret of the right size")
	// RSAES-OAEP, which the library writes, needs no secret.
	oaep := encrypt(t, plain, alice)
	pkcs1 := pkcs1v15Message(t, alice)
	for _, c := range []struct {
		name, message string
		secret        []byte
		want          smime.Status
	}{
		{"OAEP", oaep, nil, smime.StatusDecrypted},
		{"v1.5 without a secret", pkcs1, nil, smime.StatusPolicyRejected},
		{"v1.5 with a short secret", pkcs1, secret[:15], smime.StatusPolicyRejected},
		{"v1.5 with a secret", pkcs1, secret, smime.StatusDecrypted},
	} {
		r := open(t, c.message, smime.WithDecryptionKeys(cms.RecipientKey{
			Certificate: alice.cert, Key: token{alice.key.(crypto.Decrypter)}, StandInSecret: c.secret}))
		l := r.Layers[0]
		if l.Status != c.want || (l.Status == smime.StatusPolicyRejected) != errors.Is(l.Err, smime.ErrNoStandInSecret) {
			t.Errorf("%s: %s %v", c.name, l.Status, l.Err)
		}
	}
	// A key in memory has a secret of its own.
	r := open(t, pkcs1, smime.WithDecryptionKeys(alice.opener()))
	if r.Layers[0].Status != smime.StatusDecrypted {
		t.Error(r.Layers[0].Status, r.Layers[0].Err)
	}
}

// pkcs1v15Message is an EnvelopedData as older mail programs write it: RSA
// PKCS #1 v1.5 key transport and AES-CBC (RFC 5652 section 6.1). The library
// never writes one.
func pkcs1v15Message(t *testing.T, to identity) string {
	key, iv := make([]byte, 32), make([]byte, aes.BlockSize)
	rand.Read(key)
	rand.Read(iv)
	plain := []byte("Content-Type: text/plain\r\n\r\nhello\r\n")
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(must2(aes.NewCipher(key)), iv).CryptBlocks(plain, plain)

	type recipient struct {
		Version int
		ID      struct {
			Issuer asn1.RawValue
			Serial asn1.RawValue
		}
		Algorithm pkix.AlgorithmIdentifier
		Key       []byte
	}
	ri := recipient{
		Algorithm: pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}, Parameters: asn1.NullRawValue},
		Key:       must2(rsa.EncryptPKCS1v15(rand.Reader, to.key.Public().(*rsa.PublicKey), key)),
	}
	ri.ID.Issuer = asn1.RawValue{FullBytes: to.cert.RawIssuer}
	ri.ID.Serial = asn1.RawValue{FullBytes: must2(asn1.Marshal(to.cert.SerialNumber))}
	der := must2(asn1.Marshal(struct {
		Type asn1.ObjectIdentifier
		Data struct {
			Version    int
			Recipients []recipient `asn1:"set"`
			Content    struct {
				Type      asn1.ObjectIdentifier
				Algorithm pkix.AlgorithmIdentifier
				Encrypted []byte `asn1:"tag:0"`
			}
		} `asn1:"explicit,tag:0"`
	}{
		Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3},
		Data: struct {
			Version    int
			Recipients []recipient `asn1:"set"`
			Content    struct {
				Type      asn1.ObjectIdentifier
				Algorithm pkix.AlgorithmIdentifier
				Encrypted []byte `asn1:"tag:0"`
			}
		}{Recipients: []recipient{ri}, Content: struct {
			Type      asn1.ObjectIdentifier
			Algorithm pkix.AlgorithmIdentifier
			Encrypted []byte `asn1:"tag:0"`
		}{
			Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1},
			Algorithm: pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42},
				Parameters: asn1.RawValue{Tag: asn1.TagOctetString, Bytes: iv}},
			Encrypted: plain,
		}},
	}))
	return "Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64(der)
}
