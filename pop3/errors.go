package pop3

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemail/internal/wire"
)

// Errors matched by errors.Is. Limits give an *item.LimitError, time limits an
// error matching os.ErrDeadlineExceeded, and cancellation the context's error.
var (
	// ErrClosed reports that the server closed or reset the connection.
	ErrClosed = wire.ErrClosed
	// ErrViolation reports that the server broke the protocol.
	ErrViolation = wire.ErrViolation
	// ErrArgument reports an argument that cannot be sent safely, or a call
	// made while a reply is still being read. Nothing was written.
	ErrArgument = wire.ErrArgument
	// ErrTLSRequired reports that encryption was required and could not be
	// set up.
	ErrTLSRequired = wire.ErrTLSRequired
	// ErrTLS reports a failed handshake or certificate check.
	ErrTLS = wire.ErrTLS
	// ErrInsecureAuth reports that a secret would have been sent without TLS.
	// Nothing was written.
	ErrInsecureAuth = wire.ErrInsecureAuth
	// ErrGreeting reports a server that refused the session at once.
	ErrGreeting = errors.New("pop3: the server refused the session")
	// ErrAuth reports that authentication did not succeed.
	ErrAuth = errors.New("pop3: authentication failed")
	// ErrCommand is matched by every *[ResponseError]: the server answered
	// -ERR.
	ErrCommand = errors.New("pop3: the server refused a command")
	// ErrUnsupported is matched by every [FeatureError].
	ErrUnsupported = errors.New("pop3: the server lacks a required feature")
)

// TLSError reports a failed TLS handshake, certificate verification included.
type TLSError = wire.TLSError

// ResponseError is a refusal by the server.
type ResponseError struct {
	// Kind is ErrGreeting, ErrAuth, ErrCommand or ErrTLSRequired.
	Kind error
	// Response is what the server said. Its Code tells failures apart, as
	// "IN-USE" or "LOGIN-DELAY" (RFC 2449 section 8, RFC 3206).
	Response Response
}

// Error gives the kind and the response.
func (e *ResponseError) Error() string { return e.Kind.Error() + ": " + e.Response.String() }

// Unwrap returns the kind.
func (e *ResponseError) Unwrap() error { return e.Kind }

// Is matches ErrCommand whatever the kind.
func (e *ResponseError) Is(target error) bool { return target == ErrCommand }

// FeatureError reports something that is needed and that the server does not
// announce.
type FeatureError struct {
	// Feature is "STLS" or "APOP".
	Feature string
}

// Error names the feature; for STLS it names the option that allows an
// unencrypted session.
func (e *FeatureError) Error() string {
	if e.Feature == "STLS" {
		return "pop3: server offers no encryption (use WithSecurity(pop3.StartTLSIfOffered) to allow that)"
	}
	return "pop3: the server does not offer " + e.Feature
}

// Is matches ErrUnsupported, and ErrTLSRequired for STLS.
func (e *FeatureError) Is(target error) bool {
	return target == ErrUnsupported || target == ErrTLSRequired && e.Feature == "STLS"
}

func argumentError(what string) error { return fmt.Errorf("%w: %s", ErrArgument, what) }
