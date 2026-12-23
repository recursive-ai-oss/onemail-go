package imap_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/sasl"
)

// The mechanism follows from what the server offers and the caller holds. A
// token goes out as RFC 7628 has it, with the host and port that were dialled.
func TestWithCredentials(t *testing.T) {
	password := sasl.Credentials{Username: "ann", Password: "pw"}
	token := sasl.Credentials{Username: "ann", Token: "tok"}
	for _, tt := range []struct {
		offered string
		cred    sasl.Credentials
		command string
		initial string // decoded; PORT stands for the server's port
	}{
		{"AUTH=PLAIN AUTH=XOAUTH2", password, "AUTHENTICATE PLAIN", "\x00ann\x00pw"},
		{"AUTH=PLAIN AUTH=XOAUTH2", token, "AUTHENTICATE XOAUTH2", "user=ann\x01auth=Bearer tok\x01\x01"},
		{"AUTH=XOAUTH2 AUTH=OAUTHBEARER", token, "AUTHENTICATE OAUTHBEARER", "n,a=ann,\x01host=127.0.0.1\x01port=PORT\x01auth=Bearer tok\x01\x01"},
		{"", password, "LOGIN", ""},
		{"AUTH=XOAUTH2", password, "LOGIN", ""},
	} {
		greeting := "* OK [CAPABILITY IMAP4rev1 SASL-IR " + tt.offered + "] ready"
		c, s := connect(t, strings.Replace(greeting, " ]", "]", 1), nil, imap.WithCredentials(tt.cred), imap.AllowInsecureAuth())
		if !c.Authenticated() {
			t.Errorf("%q: not authenticated", tt.offered)
		}
		sent := s.commands()
		if len(sent) == 0 || !strings.HasPrefix(sent[0], tt.command+" ") {
			t.Errorf("%q: sent %q, want %s", tt.offered, sent, tt.command)
			continue
		}
		if tt.initial == "" {
			continue
		}
		_, port, _ := net.SplitHostPort(s.address)
		got, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sent[0], tt.command+" "))
		if want := strings.Replace(tt.initial, "PORT", port, 1); err != nil || string(got) != want {
			t.Errorf("%s: initial response %q, %v; want %q", tt.command, got, err, want)
		}
	}
}

// Neither a password nor a token leaves on an unencrypted connection unless
// the caller allows it, and a token has no LOGIN to fall back to.
func TestCredentialsStayHomeWithoutEncryption(t *testing.T) {
	for _, cred := range []sasl.Credentials{{Username: "ann", Password: "pw"}, {Username: "ann", Token: "tok"}} {
		for _, offered := range []string{"", " AUTH=PLAIN AUTH=LOGIN AUTH=XOAUTH2 AUTH=OAUTHBEARER"} {
			s := newFakeServer("* OK [CAPABILITY IMAP4rev1 SASL-IR"+offered+"] ready", nil)
			c, err := imap.Dial(context.Background(), s.address, imap.WithSecurity(imap.NoTLS), imap.WithCredentials(cred))
			if err == nil {
				c.Close()
				t.Errorf("%+v with %q: signed in", cred, offered)
			}
			s.close()
			if got := s.commands(); len(got) != 0 {
				t.Errorf("%+v with %q: sent %q", cred, offered, got)
			}
		}
	}
}

// A caller who asked to act as someone else is not signed in as himself, by a
// mechanism or by LOGIN.
func TestAuthzIDNotDropped(t *testing.T) {
	cred := sasl.Credentials{Username: "ann", Password: "pw", Token: "tok", AuthzID: "bob"}
	for _, offered := range []string{"", " AUTH=LOGIN AUTH=CRAM-MD5 AUTH=NTLM AUTH=XOAUTH2"} {
		s := newFakeServer("* OK [CAPABILITY IMAP4rev1 SASL-IR"+offered+"] ready", nil)
		c, err := imap.Dial(context.Background(), s.address, imap.WithSecurity(imap.NoTLS), imap.AllowInsecureAuth(), imap.WithCredentials(cred))
		if !errors.Is(err, sasl.ErrNoMechanism) {
			t.Errorf("%q: %v", offered, err)
		}
		if err == nil {
			c.Close()
		}
		s.close()
		if got := s.commands(); len(got) != 0 {
			t.Errorf("%q: sent %q", offered, got)
		}
	}
}

func TestDefaultPort(t *testing.T) {
	stop := errors.New("stop")
	for _, tt := range []struct {
		address  string
		security imap.Security
		want     string
	}{
		{"mail.example", imap.StartTLS, "mail.example:143"},
		{"mail.example", imap.TLS, "mail.example:993"},
		{"mail.example", imap.StartTLSIfOffered, "mail.example:143"},
		{"mail.example", imap.NoTLS, "mail.example:143"},
		{"mail.example:1143", imap.TLS, "mail.example:1143"},
		{"[2001:db8::1]", imap.TLS, "[2001:db8::1]:993"},
		{"2001:db8::1", imap.StartTLS, "[2001:db8::1]:143"},
	} {
		var got string
		_, err := imap.Dial(context.Background(), tt.address, imap.WithSecurity(tt.security),
			imap.WithDialer(func(_ context.Context, _, address string) (net.Conn, error) {
				got = address
				return nil, stop
			}))
		if got != tt.want || !errors.Is(err, stop) {
			t.Errorf("%s: dialled %q, %v; want %q", tt.address, got, err, tt.want)
		}
	}
}
