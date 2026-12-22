package krb5

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemail/internal/formaterr"
)

var (
	// ErrFormat reports a configuration, keytab, credential cache or principal
	// name that cannot be read.
	ErrFormat = formaterr.New("krb5: malformed input")
	// ErrPassword reports a password or key that the key distribution centre
	// does not accept, or a reply that it cannot open.
	ErrPassword = errors.New("krb5: wrong password or key")
	// ErrExpired reports a ticket whose lifetime is over.
	ErrExpired = errors.New("krb5: ticket expired")
	// ErrEncryptionType reports an encryption type that is not supported, such
	// as DES, triple DES or RC4.
	ErrEncryptionType = errors.New("krb5: unsupported encryption type")
	// ErrIntegrity reports data that fails its integrity check.
	ErrIntegrity = errors.New("krb5: integrity check failed")
	// ErrReply reports a reply from a key distribution centre that is
	// malformed or does not answer the request that was sent.
	ErrReply = errors.New("krb5: invalid reply from the key distribution centre")
	// ErrMutual reports a server that did not prove its identity, or a token
	// from it that is malformed, altered or replayed.
	ErrMutual = errors.New("krb5: the server failed to authenticate itself")
	// ErrNoKDC reports that no key distribution centre of a realm is known or
	// answers.
	ErrNoKDC = errors.New("krb5: no key distribution centre")
	// ErrNoCredential reports that no usable ticket or key is held.
	ErrNoCredential = errors.New("krb5: no usable credential")
)

// Error codes of RFC 4120 section 7.5.9 that the client acts on.
const (
	codeClientUnknown   = 6
	codeServerUnknown   = 7
	codeNoSuchEtype     = 14
	codePreauthFailed   = 24
	codePreauthRequired = 25
	codeServiceDown     = 29
	codeBadIntegrity    = 31
	codeTicketExpired   = 32
	codeSkew            = 37
	codeResponseTooBig  = 52
	codeWrongRealm      = 68
)

var codeNames = map[int32]string{
	codeClientUnknown: "client principal unknown", codeServerUnknown: "server principal unknown",
	12: "policy rejects the request", 18: "client credentials revoked", 23: "password expired",
	codeNoSuchEtype: "no common encryption type", codePreauthFailed: "pre-authentication failed",
	codePreauthRequired: "pre-authentication required", codeServiceDown: "service unavailable",
	codeBadIntegrity: "integrity check failed", codeTicketExpired: "ticket expired",
	33: "ticket not yet valid", 34: "request is a replay", codeSkew: "clock skew too great",
	41: "message altered", codeResponseTooBig: "response too big for UDP", 60: "generic error",
	codeWrongRealm: "wrong realm",
}

// KDCError is an error message (KRB-ERROR) from a key distribution centre or
// from a server. Such messages are not authenticated.
type KDCError struct {
	// Code is the error code of RFC 4120 section 7.5.9.
	Code int32
	// Text is the sender's own description, often empty.
	Text string
}

// Error implements error.
func (e *KDCError) Error() string {
	name := codeNames[e.Code]
	if name == "" {
		name = "error"
	}
	s := fmt.Sprintf("krb5: %s (code %d)", name, e.Code)
	if e.Text != "" {
		s += fmt.Sprintf(": %.200q", e.Text)
	}
	return s
}

// Is matches ErrPassword, ErrExpired and ErrEncryptionType by code.
func (e *KDCError) Is(target error) bool {
	switch target {
	case ErrPassword:
		return e.Code == codePreauthFailed || e.Code == codeBadIntegrity
	case ErrExpired:
		return e.Code == codeTicketExpired
	case ErrEncryptionType:
		return e.Code == codeNoSuchEtype
	}
	return false
}
