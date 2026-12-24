package sasl_test

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"testing"

	"recursiveai.org/go/onemail/sasl"
)

// A mechanism is not satisfied by a success that comes before it has given
// what it has to give.
func TestDoneBeforeComplete(t *testing.T) {
	for _, m := range []sasl.Mechanism{
		sasl.Login("u", "p"), sasl.CRAMMD5("u", "p"), sasl.SCRAMSHA256("", "u", "p"), sasl.NTLM("d", "u", "p"),
		sasl.GSSAPI(&fake{done: true}, "smtp", "h", ""), sasl.GSSSPNEGO(&fake{done: false}, "smtp", "h"),
	} {
		if _, err := m.Start(); err != nil {
			t.Fatal(err)
		}
		if err := m.Done(); !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%s at once: %v", m.Info().Name, err)
		}
	}
	// LOGIN is complete only after both prompts.
	m := sasl.Login("u", "p")
	m.Start()
	m.Next([]byte("Username:"))
	if err := m.Done(); !errors.Is(err, sasl.ErrExchange) {
		t.Error("LOGIN after the name:", err)
	}
	m.Next([]byte("Password:"))
	if err := m.Done(); err != nil {
		t.Error(err)
	}
}

// RFC 5929 section 4.1: the hash of a certificate's signature algorithm,
// which for RSASSA-PSS is in its parameters.
func TestServerEndPointPSS(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		algorithm x509.SignatureAlgorithm
		hash      crypto.Hash
	}{{x509.SHA384WithRSAPSS, crypto.SHA384}, {x509.SHA512WithRSAPSS, crypto.SHA512}} {
		template := &x509.Certificate{SerialNumber: big.NewInt(1), SignatureAlgorithm: c.algorithm}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		// The same with a salt of 20 octets, which crypto/x509 does not name:
		// the [2] INTEGER at the end of the parameters, in both places.
		salt := []byte{0xa2, 0x03, 0x02, 0x01, byte(c.hash.Size())}
		if n := bytes.Count(der, salt); n != 2 {
			t.Fatal("salt lengths found:", n)
		}
		for _, der := range [][]byte{der, bytes.ReplaceAll(der, salt, []byte{0xa2, 0x03, 0x02, 0x01, 20})} {
			cert, err := x509.ParseCertificate(der)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := sasl.TLSServerEndPoint(&tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}})
			h := c.hash.New()
			h.Write(der)
			if !ok || !bytes.Equal(got.Data, h.Sum(nil)) {
				t.Errorf("%v (%v): %v, %d bytes", c.algorithm, cert.SignatureAlgorithm, ok, len(got.Data))
			}
		}
	}
}
