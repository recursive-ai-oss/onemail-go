package imap_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"testing"
	"time"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/sasl"
)

// A caller that chooses the mechanism itself needs the state of the session to
// bind the authentication to it.
func TestTLSState(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)

	for _, encrypted := range []bool{false, true} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		if encrypted {
			l = tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
		}
		go func() {
			if c, err := l.Accept(); err == nil {
				defer c.Close()
				io.WriteString(c, "* OK [CAPABILITY IMAP4rev1] ready\r\n")
				io.Copy(io.Discard, c)
			}
		}()
		opts := []imap.Option{imap.WithStartTLS(imap.StartTLSDisabled)}
		if encrypted {
			opts = []imap.Option{imap.WithImplicitTLS(), imap.WithTLSConfig(&tls.Config{RootCAs: roots, ServerName: "localhost"})}
		}
		c, err := imap.Dial(context.Background(), l.Addr().String(), opts...)
		if err != nil {
			t.Fatal(err)
		}
		state, ok := c.Conn().TLSState()
		if ok != encrypted {
			t.Fatalf("TLSState = %v on a connection with encryption %v", ok, encrypted)
		}
		if _, bound := sasl.TLSServerEndPoint(&state); bound != encrypted {
			t.Errorf("channel binding = %v", bound)
		}
		c.Close()
	}
}
