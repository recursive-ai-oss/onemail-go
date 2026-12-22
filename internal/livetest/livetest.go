// Package livetest holds what the tests against real mail servers share.
//
// Those tests are skipped unless the environment names a server. They only
// ever connect to a loopback address, so that running them cannot send mail
// anywhere else.
//
//	ONEMAIL_TEST_SMTP, _SMTPS    submission, with STARTTLS and with implicit TLS
//	ONEMAIL_TEST_IMAP, _IMAPS    IMAP
//	ONEMAIL_TEST_POP3, _POP3S    POP3
//	ONEMAIL_TEST_CA              PEM file of the certificate authority of the server
//	ONEMAIL_TEST_SERVER_NAME     name in the server's certificate (default "localhost")
//	ONEMAIL_TEST_USER            account name
//	ONEMAIL_TEST_ADDRESS         mail address of the account (default the user name)
//	ONEMAIL_TEST_PASSWORD        its password
//	ONEMAIL_TEST_TOKEN           an OAuth bearer token for it, when the server takes one
//	ONEMAIL_TEST_SINK            directory of *.eml files, where a relay puts what it accepts
package livetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Env returns the variable ONEMAIL_TEST_name, or def when it is unset.
func Env(name, def string) string {
	if v := os.Getenv("ONEMAIL_TEST_" + name); v != "" {
		return v
	}
	return def
}

// Dialer connects to one address whatever it is asked for.
type Dialer = func(ctx context.Context, network, address string) (net.Conn, error)

// Server returns how to reach the server ONEMAIL_TEST_name names: the address
// to give a client, which carries the name the certificate is checked against,
// and a dialer that goes to the loopback address. The test is skipped when the
// variable is unset.
func Server(t testing.TB, name string) (address string, dial Dialer) {
	t.Helper()
	real := Env(name, "")
	if real == "" {
		t.Skipf("ONEMAIL_TEST_%s is not set", name)
	}
	host, port, err := net.SplitHostPort(real)
	if err != nil {
		t.Fatalf("ONEMAIL_TEST_%s: %v", name, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		t.Fatalf("ONEMAIL_TEST_%s must be a loopback address", name)
	}
	return net.JoinHostPort(ServerName(), port), func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, real)
	}
}

// ServerName is the name in the server's certificate.
func ServerName() string { return Env("SERVER_NAME", "localhost") }

// TLS returns a configuration that trusts the test certificate authority.
func TLS(t testing.TB) *tls.Config {
	t.Helper()
	pem, err := os.ReadFile(Env("CA", ""))
	if err != nil {
		t.Fatalf("ONEMAIL_TEST_CA: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		t.Fatal("ONEMAIL_TEST_CA holds no certificate")
	}
	return &tls.Config{RootCAs: pool, ServerName: ServerName()}
}

// User, Password, Address and Token are the account's.
func User() string     { return Env("USER", "test") }
func Password() string { return Env("PASSWORD", "") }
func Address() string  { return Env("ADDRESS", User()) }
func Token() string    { return Env("TOKEN", "") }

// NoPassword checks that what a client sent holds no password, plain or in
// base64, and none of the commands that carry one in the clear. A session
// without encryption may still sign in with a mechanism that sends no secret.
func NoPassword(t testing.TB, sent string) {
	t.Helper()
	for _, s := range []string{Password(), base64.StdEncoding.EncodeToString([]byte(Password())), "\x00" + Password(), "AUTH PLAIN", "AUTH LOGIN", "AUTHENTICATE PLAIN", "AUTHENTICATE LOGIN", "USER ", "PASS ", "APOP ", " LOGIN "} {
		if len(s) > 1 && strings.Contains(sent, s) {
			t.Errorf("sent %q without encryption: %q", s, sent)
		}
	}
}

// Eventually repeats check until it reports true, for what a server does in
// its own time, and reports whether it did.
func Eventually(check func() bool) bool {
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if check() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// Context returns a context that ends with the test.
func Context(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// ID returns a new token to find a message by.
func ID() string {
	var b [8]byte
	rand.Read(b[:])
	return "live" + hex.EncodeToString(b[:])
}

// Message builds a message from the test account to itself whose body holds
// what a transfer is likely to damage: lines that start with a dot, a line
// that is only a dot, trailing space, 8-bit text and a line of the longest
// length allowed.
func Message(id string) []byte {
	return []byte("From: <" + Address() + ">\r\n" +
		"To: <" + Address() + ">\r\n" +
		"Subject: " + id + "\r\n" +
		"Date: Tue, 22 Dec 2026 10:00:00 +0000\r\n" +
		"Message-ID: <" + id + "@example.test>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		".\r\n..\r\n.a line that starts with a dot\r\n. and a space\r\n" +
		"trailing space \r\n\tand tab\t\r\nGr\u00fc\u00dfe \u2713\r\n\r\n" +
		"From here\r\n+OK\r\n" + strings.Repeat("x", 998) + "\r\n" +
		".\r\n")
}

// SameMessage checks that got is sent with nothing changed, apart from header
// fields a server may put in front of it.
func SameMessage(t testing.TB, got, sent []byte) {
	t.Helper()
	i := bytes.Index(got, sent)
	if i < 0 {
		// Show where they part, from the first line of the sent message.
		at := bytes.Index(got, sent[:bytes.IndexByte(sent, '\n')+1])
		if at < 0 {
			t.Errorf("message changed; got %d bytes: %.600q", len(got), got)
			return
		}
		n := 0
		for at+n < len(got) && n < len(sent) && got[at+n] == sent[n] {
			n++
		}
		t.Errorf("message differs at byte %d of %d: got %.80q, sent %.80q", n, len(sent), got[at+n:], sent[n:])
		return
	}
	if i+len(sent) != len(got) {
		t.Errorf("%d bytes added after the message: %.80q", len(got)-i-len(sent), got[i+len(sent):])
	}
	if i > 0 && (!bytes.HasSuffix(got[:i], []byte("\r\n")) || bytes.Contains(got[:i], []byte("\r\n\r\n"))) {
		t.Errorf("what was put in front is not header fields: %.200q", got[:i])
	}
}

// Sunk waits for the message with the token in the sink directory.
func Sunk(t testing.TB, id string) []byte {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		files, _ := filepath.Glob(filepath.Join(Env("SINK", ""), "*.eml"))
		for _, f := range files {
			if data, err := os.ReadFile(f); err == nil && bytes.Contains(data, []byte(id)) {
				return data
			}
		}
	}
	t.Fatalf("message %s did not reach the sink", id)
	return nil
}
