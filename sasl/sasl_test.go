package sasl_test

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/sasl"
)

func b64(t testing.TB, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func names(ms []sasl.Mechanism) string {
	var s []string
	for _, m := range ms {
		s = append(s, m.Info().Name)
	}
	return strings.Join(s, " ")
}

func TestSelectNeedsEncryption(t *testing.T) {
	cred := sasl.Credentials{Username: "u", Password: "p", Token: "t"}
	offered := []string{"plain", "LOGIN", "NTLM", "XOAUTH2", "OAUTHBEARER"}
	if got, err := sasl.Select(offered, cred, sasl.Target{}); !errors.Is(err, sasl.ErrNoMechanism) {
		t.Fatalf("chosen without TLS: %s", names(got))
	}
	got, err := sasl.Select(offered, cred, sasl.Target{TLS: &tls.ConnectionState{}})
	if err != nil || names(got) != "OAUTHBEARER XOAUTH2 NTLM PLAIN LOGIN" {
		t.Fatalf("%s, %v", names(got), err)
	}
	cred.NoLegacy = true
	got, err = sasl.Select([]string{"SCRAM-SHA-1", "CRAM-MD5", "SCRAM-SHA-256", "EXTERNAL", "GSSAPI"}, cred, sasl.Target{})
	if err != nil || names(got) != "SCRAM-SHA-256 SCRAM-SHA-1" {
		t.Fatalf("%s, %v", names(got), err)
	}
}

// Asked to act as someone else, only a mechanism that can say so is chosen.
func TestSelectAuthzID(t *testing.T) {
	cred := sasl.Credentials{Username: "u", Password: "p", Token: "t", AuthzID: "other"}
	target := sasl.Target{TLS: &tls.ConnectionState{}}
	offered := []string{"LOGIN", "CRAM-MD5", "NTLM", "XOAUTH2", "OAUTHBEARER", "PLAIN", "SCRAM-SHA-256"}
	got, err := sasl.Select(offered, cred, target)
	if err != nil || names(got) != "OAUTHBEARER SCRAM-SHA-256 PLAIN" {
		t.Fatalf("%s, %v", names(got), err)
	}
	if first, err := got[0].Start(); err != nil || !bytes.HasPrefix(first, []byte("n,a=other,")) {
		t.Fatalf("%q, %v", first, err)
	}
	_, err = sasl.Select(offered[:4], cred, target)
	if !errors.Is(err, sasl.ErrNoMechanism) || !strings.Contains(err.Error(), "another identity") {
		t.Fatal(err)
	}
	// One's own name is no other identity.
	cred.AuthzID = "u"
	if got, err = sasl.Select(offered[:4], cred, target); err != nil || names(got) != "XOAUTH2 NTLM CRAM-MD5 LOGIN" {
		t.Fatalf("%s, %v", names(got), err)
	}
}

func TestSeparatorsRefused(t *testing.T) {
	for _, m := range []sasl.Mechanism{
		sasl.Plain("", "a\x00b", "p"), sasl.Plain("", "u", "p\x00"), sasl.External("\x00"),
		sasl.Login("u", "a\x00"), sasl.CRAMMD5("u\r\n", "p"), sasl.XOAuth2("a\x01auth=Bearer x", "t"),
		sasl.OAuthBearer("u", "a\x01b", "", 0), sasl.SCRAMSHA256("", "a\x00", "p"), sasl.NTLM("", "a\x00", "p"),
	} {
		if _, err := m.Start(); !errors.Is(err, sasl.ErrCredentials) {
			t.Errorf("%s: %v", m.Info().Name, err)
		}
	}
}

// The example of RFC 7677 section 3.
const (
	scramNonce = "rOprNGfwEbeRWgbNEkqO"
	scramFirst = "r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096"
	scramFinal = "v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="
)

func scram() sasl.Mechanism {
	return sasl.SCRAMSHA256("", "user", "pencil", sasl.WithNonce(scramNonce))
}

func TestSCRAM(t *testing.T) {
	m := scram()
	for range 2 { // Start begins again
		first, err := m.Start()
		if err != nil || string(first) != "n,,n=user,r="+scramNonce {
			t.Fatalf("%q, %v", first, err)
		}
		if m.Done() == nil {
			t.Fatal("done before the server proved anything")
		}
		final, err := m.Next([]byte(scramFirst))
		if err != nil || !strings.HasSuffix(string(final), ",p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=") {
			t.Fatalf("%q, %v", final, err)
		}
		if m.Done() == nil {
			t.Fatal("done before the server's proof")
		}
		if _, err := m.Next([]byte(scramFinal)); err != nil {
			t.Fatal(err)
		}
		if err := m.Done(); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{
		"m=x," + scramFirst, "r=other,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096", "r=" + scramNonce + ",s=QUJD,i=1",
		"r=" + scramNonce + "x,s=!!,i=4096", "r=" + scramNonce + "x,s=QUJD,i=0", "r=" + scramNonce + "x,s=QUJD,i=1048577",
		"r=" + scramNonce + "x,s=QUJD,i=2000000000", "r=" + scramNonce + "x,s=QUJD,i=99999999999999999999", "",
	} {
		m := scram()
		m.Start()
		if _, err := m.Next([]byte(bad)); !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"v=AAAA", "e=invalid-proof", ""} {
		m := scram()
		m.Start()
		m.Next([]byte(scramFirst))
		if _, err := m.Next([]byte(bad)); !errors.Is(err, sasl.ErrExchange) || m.Done() == nil {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// The examples of RFC 4013 section 3.
func TestSASLprep(t *testing.T) {
	for in, want := range map[string]string{
		"I\u00adX": "IX", "user": "user", "USER": "USER", "\u00aa": "a", "\u2168": "IX", "a\u00a0b": "a b",
		"e\u0301": "\u00e9", "\u1100\u1161\u11a8": "\uac01",
	} {
		first, err := sasl.SCRAMSHA256("", in, "p", sasl.WithNonce("n")).Start()
		if err != nil || string(first) != "n,,n="+want+",r=n" {
			t.Errorf("%+q: %+q, %v", in, first, err)
		}
	}
	for _, in := range []string{"\u0007", "a\ue000", "\xff", strings.Repeat("a", 5000)} {
		if _, err := sasl.SCRAMSHA256("", "u", in).Start(); !errors.Is(err, sasl.ErrCredentials) {
			t.Errorf("%+q accepted: %v", in, err)
		}
	}
}

// The seven strings of RFC 1320 appendix A.5, and RFC 2195 section 2.
func TestDigests(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "31d6cfe0d16ae931b73c59d7e0c089c0",
		"a":                          "bde52cb31de33e46245e05fbdbd6fb24",
		"abc":                        "a448017aaf21d8525fc10ae87aa6729d",
		"message digest":             "d9130a8164549fe818874806e1c7014b",
		"abcdefghijklmnopqrstuvwxyz": "d79e1c308aa5bbcdeea8ed63df412da9",
		"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789": "043f8582f241db351ce627e153e7f0e4",
		strings.Repeat("1234567890", 8):                                  "e33b4ddc9c38f2199c3e7b164fcc0536",
	} {
		if got := sasl.MD4([]byte(in)); hex.EncodeToString(got[:]) != want {
			t.Errorf("MD4(%q) = %x", in, got)
		}
	}
	m := sasl.CRAMMD5("tim", "tanstaaftanstaaf")
	m.Start()
	got, _ := m.Next([]byte("<1896.697170952@postoffice.reston.mci.net>"))
	if string(got) != "tim b913a602c7eda7a495b4e6e7334d3890" {
		t.Errorf("%q", got)
	}
}

// The challenge of MS-NLMP section 4.2.4.
const ntlmChallenge = "TlRMTVNTUAACAAAADAAMADgAAAAzgoriASNFZ4mrze8AAAAAAAAAACQAJABEAAAABgBwFwAAAA9TAGUAcgB2AGUAcgACAAwARABvAG0AYQBpAG4AAQAMAFMAZQByAHYAZQByAAAAAAA="

func ntlm() sasl.Mechanism {
	return sasl.NTLM("Domain", "User", "Password", sasl.WithWorkstation("COMPUTER"),
		sasl.WithClientChallenge([8]byte(bytes.Repeat([]byte{0xaa}, 8))), sasl.WithTime(windowsEpoch))
}

func TestNTLM(t *testing.T) {
	m := ntlm()
	if _, err := m.Start(); err != nil {
		t.Fatal(err)
	}
	got, err := m.Next(b64(t, ntlmChallenge))
	if err != nil {
		t.Fatal(err)
	}
	proof, _ := hex.DecodeString("68cd0ab851e51c96aabc927bebef6a1c")
	lm, _ := hex.DecodeString("86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa")
	if !bytes.Contains(got, proof) || !bytes.Contains(got, lm) {
		t.Fatalf("%x", got)
	}
	full := b64(t, ntlmChallenge)
	outside := bytes.Clone(full)
	outside[44], outside[47] = 0xff, 0x7f
	for _, bad := range [][]byte{full[:29], full[:50], outside, []byte("hello there, this is not it, not at all")} {
		m := ntlm()
		m.Start()
		if _, err := m.Next(bad); !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%x: %v", bad, err)
		}
	}
}

// fake is a security context that is complete after its first token.
type fake struct{ done bool }

func (f *fake) NewContext(sasl.GSSTarget) (sasl.GSSContext, error) { return f, nil }
func (f *fake) Step([]byte) ([]byte, bool, error)                  { return []byte("token"), f.done, nil }
func (f *fake) Wrap(p []byte) ([]byte, error)                      { return append([]byte("w:"), p...), nil }
func (f *fake) Unwrap(p []byte) ([]byte, error) {
	if out, ok := bytes.CutPrefix(p, []byte("w:")); ok {
		return out, nil
	}
	return nil, errors.New("not wrapped")
}

func TestGSSAPI(t *testing.T) {
	m := sasl.GSSAPI(&fake{done: true}, "smtp", "mail.example.test", "bob")
	if first, err := m.Start(); err != nil || string(first) != "token" {
		t.Fatal(err)
	}
	if m.Done() == nil {
		t.Fatal("done before the security layer was agreed")
	}
	if got, err := m.Next([]byte("server-context")); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%q, %v", got, err)
	}
	if got, err := m.Next([]byte("w:\x07\x00\xff\xff")); err != nil || string(got) != "w:\x01\x00\x00\x00bob" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := m.Done(); err != nil {
		t.Fatal(err)
	}
	for _, offer := range []string{"w:\x04\x00\xff\xff", "w:\x01"} {
		m.Start()
		m.Next([]byte("server-context"))
		if _, err := m.Next([]byte(offer)); !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%q: %v", offer, err)
		}
	}
}

// Some servers follow GSS-SPNEGO with the security layer exchange of GSSAPI,
// once the context is established; others report success at once.
func TestSPNEGOSecurityLayer(t *testing.T) {
	m := sasl.GSSSPNEGO(&fake{done: true}, "imap", "mail.example.test")
	if _, err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if err := m.Done(); err != nil {
		t.Errorf("success without a security layer: %v", err)
	}
	if got, err := m.Next([]byte("w:\x07\x00\xff\xff")); err != nil || string(got) != "w:\x01\x00\x00\x00" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := m.Done(); err != nil {
		t.Error(err)
	}
	for _, challenge := range []string{"w:\x04\x00\xff\xff", "w:\x01", "not wrapped"} {
		m.Start()
		if _, err := m.Next([]byte(challenge)); !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%q: %v", challenge, err)
		}
	}
}

// FuzzChallenge feeds a server's messages to every mechanism.
func FuzzChallenge(f *testing.F) {
	f.Add([]byte(scramFirst), []byte(scramFinal))
	f.Add(b64(f, ntlmChallenge), []byte("w:\x01\x00\x00\x00"))
	f.Add([]byte(`{"status":"400"}`), []byte(""))
	f.Fuzz(func(t *testing.T, one, two []byte) {
		for _, m := range []sasl.Mechanism{
			sasl.Plain("", "u", "p"), sasl.External(""), sasl.Login("u", "p"), sasl.CRAMMD5("u", "p"),
			sasl.XOAuth2("u", "t"), sasl.OAuthBearer("u", "t", "h", 1), ntlm(),
			sasl.SCRAMSHA256("", "user", "pencil", sasl.WithNonce(scramNonce), sasl.WithMaxIterations(5000)),
			sasl.GSSAPI(&fake{done: true}, "smtp", "h", ""), sasl.GSSSPNEGO(&fake{}, "smtp", "h"),
		} {
			if _, err := m.Start(); err != nil {
				t.Fatal(err)
			}
			for _, c := range [][]byte{one, two, two} {
				if _, err := m.Next(c); err != nil {
					if !errors.Is(err, sasl.ErrExchange) {
						t.Fatal(err)
					}
					break
				}
			}
			m.Done()
		}
	})
}

var windowsEpoch = time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC)

// A mechanism used again draws a new nonce, so that an exchange seen before
// cannot be replayed.
func TestSCRAMNewNonce(t *testing.T) {
	m := sasl.SCRAMSHA256("", "user", "pencil")
	seen := map[string]bool{}
	for range 4 {
		first, err := m.Start()
		if err != nil {
			t.Fatal(err)
		}
		_, nonce, _ := strings.Cut(string(first), ",r=")
		if len(nonce) < 24 || seen[nonce] {
			t.Errorf("nonce %q short or used before", nonce)
		}
		seen[nonce] = true
	}
}
