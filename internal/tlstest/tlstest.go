// Package tlstest runs a scripted line server over TLS on the loopback
// address, for the tests of the protocol clients.
package tlstest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server is a server for one connection.
type Server struct {
	Address string
	// Client is the configuration that trusts the server.
	Client *tls.Config

	done chan struct{}

	mu       sync.Mutex
	bindings []string
}

// Serve starts a server that writes greeting and answers each line with what
// reply returns for it.
func Serve(t testing.TB, greeting string, reply func(line string) string) *Server {
	t.Helper()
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
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Address: l.Addr().String(), Client: &tls.Config{RootCAs: roots, ServerName: "localhost"}}
	done := make(chan struct{})
	s.done = done
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		io.WriteString(c, greeting+"\r\n")
		for r := bufio.NewReader(c); ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			s.note(line)
			io.WriteString(c, reply(line)+"\r\n")
		}
	}()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
	return s
}

// note records the channel binding a SCRAM first message on the line asks for.
func (s *Server) note(line string) {
	data, err := base64.StdEncoding.DecodeString(line[strings.LastIndexByte(line, ' ')+1:])
	if err != nil {
		return
	}
	if rest, ok := strings.CutPrefix(string(data), "p="); ok {
		s.mu.Lock()
		defer s.mu.Unlock()
		binding, _, _ := strings.Cut(rest, ",")
		s.bindings = append(s.bindings, binding)
	}
}

// Bindings returns the channel bindings asked for, in order.
func (s *Server) Bindings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bindings...)
}

// Wait returns when the client's connection has ended.
func (s *Server) Wait() { <-s.done }

// Impostor answers the lines of a SCRAM exchange (RFC 5802) as a server that
// does not know the password. Asked for its proof it sends a wrong one, or
// with none set returns false, for the caller to report success without one.
func Impostor(line, prefix string, none bool) (string, bool) {
	data, err := base64.StdEncoding.DecodeString(line[strings.LastIndexByte(line, ' ')+1:])
	if err != nil {
		return "", false
	}
	message := string(data)
	if _, nonce, ok := strings.Cut(message, ",r="); ok && !strings.HasPrefix(message, "c=") {
		return prefix + base64.StdEncoding.EncodeToString([]byte("r="+nonce+"x,s=c2FsdA==,i=4096")), true
	}
	if none || !strings.HasPrefix(message, "c=") {
		return "", false
	}
	return prefix + base64.StdEncoding.EncodeToString([]byte("v=c2FsdA==")), true
}
