package sasl

import (
	"crypto/hmac"
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"strings"
)

// Login returns the LOGIN mechanism, which has no RFC: the server asks for the
// name and then for the password, and the prompts are answered in that order
// whatever they say. It is a [Info.Legacy] mechanism that needs encryption;
// prefer PLAIN.
func Login(username, password string) Mechanism {
	return &login{username: username, password: password}
}

type login struct {
	username, password string
	step               int
}

func (*login) Info() Info { return Info{Name: "LOGIN", Legacy: true} }

func (m *login) Start() ([]byte, error) {
	m.step = 0
	return nil, check("\x00", m.username, m.password)
}

func (m *login) Next([]byte) ([]byte, error) {
	m.step++
	switch m.step {
	case 1:
		return []byte(m.username), nil
	case 2:
		return []byte(m.password), nil
	}
	return nil, exchangeError("LOGIN", "more than two prompts")
}

// Done fails when the server reports success before it has been given both the
// name and the password.
func (m *login) Done() error {
	if m.step < 2 {
		return exchangeError("LOGIN", "success before the exchange was complete")
	}
	return nil
}

// CRAMMD5 returns the CRAM-MD5 mechanism (RFC 2195). The password does not
// cross the wire, so it may run without encryption, but a recorded exchange
// can be guessed offline: it is a [Info.Legacy] mechanism, and it does not
// authenticate the server.
func CRAMMD5(username, password string) Mechanism {
	return &cramMD5{username: username, password: password}
}

type cramMD5 struct {
	username, password string
	answered           bool
}

func (*cramMD5) Info() Info { return Info{Name: "CRAM-MD5", Cleartext: true, Legacy: true} }

func (m *cramMD5) Start() ([]byte, error) {
	m.answered = false
	return nil, check("\x00\r\n", m.username)
}

func (m *cramMD5) Next(challenge []byte) ([]byte, error) {
	h := hmac.New(md5.New, []byte(m.password))
	h.Write(challenge)
	m.answered = true
	return []byte(m.username + " " + hex.EncodeToString(h.Sum(nil))), nil
}

// Done fails when the server reports success without having sent its challenge.
func (m *cramMD5) Done() error {
	if !m.answered {
		return exchangeError("CRAM-MD5", "success before the challenge")
	}
	return nil
}

// XOAuth2 returns the XOAUTH2 mechanism, as Google and Microsoft publish it,
// with an OAuth 2.0 access token the caller has obtained. The token is as good
// as a password, so the connection must be encrypted.
func XOAuth2(username, token string) Mechanism {
	return &bearer{name: "XOAUTH2", username: username, token: token}
}

// OAuthBearer returns the OAUTHBEARER mechanism (RFC 7628). host and port name
// the server and are sent when not empty and not zero. The connection must be
// encrypted.
func OAuthBearer(username, token, host string, port int) Mechanism {
	return &bearer{name: "OAUTHBEARER", username: username, token: token, host: host, port: port}
}

type bearer struct {
	name, username, token, host string
	port                        int
	failed                      bool
}

func (m *bearer) Info() Info { return Info{Name: m.name} }

func (m *bearer) Start() ([]byte, error) {
	m.failed = false
	// 0x01 separates the fields of both mechanisms.
	if err := check("\x00\x01\r\n", m.username, m.token, m.host); err != nil {
		return nil, err
	}
	if m.name == "XOAUTH2" {
		return []byte("user=" + m.username + "\x01auth=Bearer " + m.token + "\x01\x01"), nil
	}
	var b strings.Builder
	b.WriteString("n,")
	if m.username != "" {
		b.WriteString("a=" + saslName(m.username))
	}
	b.WriteString(",\x01")
	if m.host != "" {
		b.WriteString("host=" + m.host + "\x01")
	}
	if m.port != 0 {
		b.WriteString("port=" + strconv.Itoa(m.port) + "\x01")
	}
	b.WriteString("auth=Bearer " + m.token + "\x01\x01")
	return []byte(b.String()), nil
}

// Next acknowledges the error report a server sends as a challenge, after which
// it fails the exchange.
func (m *bearer) Next([]byte) ([]byte, error) {
	if m.failed {
		return nil, exchangeError(m.name, "unexpected challenge")
	}
	m.failed = true
	if m.name == "XOAUTH2" {
		return []byte{}, nil
	}
	return []byte{1}, nil // RFC 7628 section 3.2.3
}

func (m *bearer) Done() error {
	if m.failed {
		return exchangeError(m.name, "the server reported an error and then success")
	}
	return nil
}

// saslName escapes a name for a GS2 header or a SCRAM message (RFC 5801
// section 4).
func saslName(s string) string {
	return strings.NewReplacer("=", "=3D", ",", "=2C").Replace(s)
}
