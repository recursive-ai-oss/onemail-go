// Package wire is the connection the mail protocol clients share: dialing, TLS,
// buffered reading of lines and literals within limits, timeouts, cancellation,
// compression and a trace that hides secrets. The public packages wrap it and
// document the behaviour their users see.
package wire

import (
	"errors"
	"strings"
)

var (
	// ErrClosed reports that the peer closed or reset the connection.
	ErrClosed = errors.New("onemail: connection closed by the server")
	// ErrViolation reports that the peer broke the protocol in a way the
	// session cannot continue from.
	ErrViolation = errors.New("onemail: protocol violation")
	// ErrArgument reports an argument that cannot be sent safely, such as one
	// holding CR, LF or NUL. Nothing has been written.
	ErrArgument = errors.New("onemail: argument cannot be sent safely")
	// ErrTLSRequired reports that encryption was required and the connection
	// could not be encrypted.
	ErrTLSRequired = errors.New("onemail: TLS is required")
	// ErrTLS is matched by errors.Is for every [TLSError].
	ErrTLS = errors.New("onemail: TLS handshake failed")
	// ErrInsecureAuth reports that a secret would have been sent over an
	// unencrypted connection. Nothing has been written.
	ErrInsecureAuth = errors.New("onemail: refusing to send a secret without TLS")
)

// TLSError reports a failed TLS handshake, certificate verification included.
type TLSError struct {
	// Err is the error of the handshake.
	Err error
}

// Error describes the failure.
func (e *TLSError) Error() string { return "onemail: TLS handshake failed: " + e.Err.Error() }

// Unwrap returns the handshake's error.
func (e *TLSError) Unwrap() error { return e.Err }

// Is reports that target is ErrTLS.
func (e *TLSError) Is(target error) bool { return target == ErrTLS }

// CheckArgument returns ErrArgument when s holds CR, LF or NUL, which would
// end a command early or start another one.
func CheckArgument(s string) error {
	if strings.ContainsAny(s, "\r\n\x00") {
		return ErrArgument
	}
	return nil
}
