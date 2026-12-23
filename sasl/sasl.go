// Package sasl is the client side of SASL authentication (RFC 4422), as used by
// SMTP AUTH (RFC 4954), IMAP AUTHENTICATE (RFC 9051) and POP3 AUTH (RFC 5034).
//
// A [Mechanism] only turns the server's messages into responses; the protocol
// packages carry them, with their base64 and their ways of cancelling. [Select]
// picks mechanisms from what a server offers and what the caller holds.
//
// A secret is never chosen for an unencrypted connection unless the caller
// allows it.
package sasl

import (
	"errors"
	"fmt"
	"strings"
)

// Mechanism is the client side of one authentication exchange. A value serves
// one exchange at a time; Start begins again from the beginning.
//
// Callers may implement it to add mechanisms of their own.
type Mechanism interface {
	// Info describes the mechanism.
	Info() Info
	// Start begins an exchange and returns the initial response. A nil
	// response means the server speaks first; an empty one that is not nil is
	// an initial response with no bytes.
	Start() (initial []byte, err error)
	// Next answers a challenge, decoded from whatever encoding the protocol
	// uses.
	Next(challenge []byte) (response []byte, err error)
	// Done is called when the server reports success. It returns an error
	// when the mechanism is not satisfied, as SCRAM is until the server has
	// proved that it knows the password.
	Done() error
}

// Info describes a mechanism. The zero values of the flags are the cautious
// ones.
type Info struct {
	// Name is the registered name, such as "PLAIN".
	Name string
	// Cleartext reports that the exchange may run without encryption. When
	// false the protocol clients refuse to start it on an unencrypted
	// connection unless the caller opts in.
	Cleartext bool
	// Legacy marks a mechanism built on weak primitives, which Select offers
	// only after the stronger ones and not at all when the caller says so.
	Legacy bool
}

var (
	// ErrExchange is matched by errors.Is for every failure of an exchange on
	// the client's side: a challenge that is malformed or out of place, or a
	// server that fails to prove itself.
	ErrExchange = errors.New("sasl: authentication exchange failed")
	// ErrServerProof reports a server that did not prove that it knows the
	// password, though the mechanism requires it (SCRAM, RFC 5802 section 5):
	// its proof was wrong, or it reported success without one. It may not be
	// the server it claims to be. The error matches ErrExchange too, and the
	// clients of smtp, imap and pop3 close the connection.
	ErrServerProof = errors.New("the server did not prove that it knows the password")
	// ErrCredentials reports credentials that cannot be put in a mechanism's
	// message safely, such as a name holding the separator of its fields.
	ErrCredentials = errors.New("sasl: credentials cannot be sent safely")
	// ErrNoMechanism reports that nothing the server offers can be used.
	ErrNoMechanism = errors.New("sasl: no usable mechanism")
)

func exchangeError(mechanism, format string, args ...any) error {
	return fmt.Errorf("%w: %s: "+format, append([]any{ErrExchange, mechanism}, args...)...)
}

// check refuses fields that hold any of the bytes in separators.
func check(separators string, fields ...string) error {
	for _, f := range fields {
		if strings.ContainsAny(f, separators) {
			return ErrCredentials
		}
	}
	return nil
}

// Plain returns the PLAIN mechanism (RFC 4616). authzid is the identity to act
// as, "" for the user's own. The password is sent as it is, so the connection
// must be encrypted.
func Plain(authzid, username, password string) Mechanism {
	return &plain{authzid: authzid, username: username, password: password}
}

type plain struct{ authzid, username, password string }

func (*plain) Info() Info { return Info{Name: "PLAIN"} }

func (m *plain) Start() ([]byte, error) {
	if err := check("\x00", m.authzid, m.username, m.password); err != nil {
		return nil, err
	}
	return []byte(m.authzid + "\x00" + m.username + "\x00" + m.password), nil
}

func (*plain) Next([]byte) ([]byte, error) {
	return nil, exchangeError("PLAIN", "unexpected challenge")
}

func (*plain) Done() error { return nil }

// External returns the EXTERNAL mechanism (RFC 4422 appendix A), which relies
// on what the connection already proves, such as a TLS client certificate.
// authzid is the identity to act as, "" for the one proved.
func External(authzid string) Mechanism { return &external{authzid} }

type external struct{ authzid string }

func (*external) Info() Info { return Info{Name: "EXTERNAL"} }

func (m *external) Start() ([]byte, error) {
	if err := check("\x00", m.authzid); err != nil {
		return nil, err
	}
	return append([]byte{}, m.authzid...), nil
}

func (*external) Next([]byte) ([]byte, error) {
	return nil, exchangeError("EXTERNAL", "unexpected challenge")
}

func (*external) Done() error { return nil }
