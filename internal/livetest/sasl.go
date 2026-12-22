package livetest

import (
	"crypto/tls"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/sasl"
)

// Mechanisms are the password and token mechanisms tried against a server. A
// -PLUS mechanism binds with tls-server-end-point, or with the type after a
// comma.
var Mechanisms = []string{"PLAIN", "LOGIN", "CRAM-MD5", "SCRAM-SHA-1", "SCRAM-SHA-256",
	"SCRAM-SHA-1-PLUS", "SCRAM-SHA-256-PLUS",
	"SCRAM-SHA-1-PLUS,tls-exporter", "SCRAM-SHA-256-PLUS,tls-exporter", "OAUTHBEARER", "XOAUTH2"}

// Mechanism returns the named mechanism for the test account over the session
// state describes, and skips the test when the server does not offer it.
func Mechanism(t testing.TB, name string, offered []string, state tls.ConnectionState, address string) sasl.Mechanism {
	t.Helper()
	name, kind, _ := strings.Cut(name, ",")
	if !slices.ContainsFunc(offered, func(o string) bool { return strings.EqualFold(o, name) }) {
		t.Skipf("not offered: %s (server offers %s)", name, strings.Join(offered, " "))
	}
	user, pass := User(), Password()
	_, portText, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(portText)
	var binding []sasl.SCRAMOption
	if strings.HasSuffix(name, "-PLUS") {
		bind := sasl.TLSServerEndPoint
		if kind == "tls-exporter" {
			bind = sasl.TLSExporter
		}
		b, ok := bind(&state)
		if !ok {
			t.Fatal("no channel binding for this session")
		}
		binding = []sasl.SCRAMOption{sasl.WithChannelBinding(b)}
	}
	switch name {
	case "PLAIN":
		return sasl.Plain("", user, pass)
	case "LOGIN":
		return sasl.Login(user, pass)
	case "CRAM-MD5":
		return sasl.CRAMMD5(user, pass)
	case "SCRAM-SHA-1", "SCRAM-SHA-1-PLUS":
		return sasl.SCRAMSHA1("", user, pass, binding...)
	case "SCRAM-SHA-256", "SCRAM-SHA-256-PLUS":
		return sasl.SCRAMSHA256("", user, pass, binding...)
	}
	if Token() == "" {
		t.Skipf("not offered: no token for %s", name)
	}
	if name == "OAUTHBEARER" {
		return sasl.OAuthBearer(user, Token(), ServerName(), port)
	}
	return sasl.XOAuth2(user, Token())
}

// Refused skips the test when the error says the server does not take the type
// of channel binding, and fails it otherwise.
func Refused(t testing.TB, err error) {
	t.Helper()
	if strings.Contains(err.Error(), "Unsupported channel binding type") {
		t.Skipf("not offered: this channel binding: %v", err)
	}
	t.Fatalf("auth: %v", err)
}
