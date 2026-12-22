package smtp

import (
	"errors"
	"strconv"

	"recursiveai.org/go/onemail/internal/wire"
)

// Errors matched by errors.Is. Limits give an *item.LimitError, time limits an
// error matching os.ErrDeadlineExceeded, and cancellation the context's error.
var (
	// ErrClosed reports that the server closed or reset the connection.
	ErrClosed = wire.ErrClosed
	// ErrViolation reports that the server broke the protocol.
	ErrViolation = wire.ErrViolation
	// ErrArgument reports an argument that cannot be sent safely. Nothing was
	// written.
	ErrArgument = wire.ErrArgument
	// ErrTLSRequired reports that encryption was required and could not be
	// set up.
	ErrTLSRequired = wire.ErrTLSRequired
	// ErrTLS reports a failed handshake or certificate check.
	ErrTLS = wire.ErrTLS
	// ErrInsecureAuth reports that a secret would have been sent without TLS.
	ErrInsecureAuth = wire.ErrInsecureAuth
	// ErrGreeting reports a server that refused the session at once.
	ErrGreeting = errors.New("smtp: the server refused the session")
	// ErrAuth reports that authentication did not succeed.
	ErrAuth = errors.New("smtp: authentication failed")
	// ErrCommand reports a command the server refused.
	ErrCommand = errors.New("smtp: the server refused a command")
	// ErrNotDelivered reports a message the server did not take for anyone.
	ErrNotDelivered = errors.New("smtp: message not delivered")
	// ErrUnsupported is matched by every [FeatureError].
	ErrUnsupported = errors.New("smtp: the server lacks a required extension")
	// ErrTooLarge is matched by every [SizeError].
	ErrTooLarge = errors.New("smtp: message too large for the server")
	// ErrDowngradeRefused reports 8-bit or binary content that the server
	// cannot take and that was not re-encoded, because the caller forbade it,
	// the message is signed, or its structure does not allow it.
	ErrDowngradeRefused = errors.New("smtp: message cannot be re-encoded for this server")
)

// TLSError reports a failed TLS handshake, certificate verification included.
type TLSError = wire.TLSError

// ReplyError is a refusal by the server.
type ReplyError struct {
	// Kind is ErrGreeting, ErrAuth, ErrCommand, ErrTLSRequired or
	// ErrNotDelivered.
	Kind error
	// Reply is what the server said.
	Reply Reply
}

// Error gives the kind and the reply.
func (e *ReplyError) Error() string { return e.Kind.Error() + ": " + e.Reply.String() }

// Unwrap returns the kind.
func (e *ReplyError) Unwrap() error { return e.Kind }

// FeatureError reports an extension that is needed and that the server does not
// announce. Nothing of the message was sent and the session stays usable.
type FeatureError struct {
	// Feature is the extension's keyword, such as "SMTPUTF8".
	Feature string
}

// Error names the extension; for STARTTLS it names the option that allows an
// unencrypted session.
func (e *FeatureError) Error() string {
	if e.Feature == "STARTTLS" {
		return "smtp: server offers no encryption (use WithSecurity(smtp.StartTLSIfOffered) to allow that)"
	}
	return "smtp: the server does not offer " + e.Feature
}

// Is matches ErrUnsupported, and ErrTLSRequired for STARTTLS.
func (e *FeatureError) Is(target error) bool {
	return target == ErrUnsupported || target == ErrTLSRequired && e.Feature == "STARTTLS"
}

// SizeError reports a message larger than the server says it takes. Nothing was
// sent and the session stays usable.
type SizeError struct{ Size, Limit int64 }

// Error gives both sizes.
func (e *SizeError) Error() string {
	return "smtp: message of " + strconv.FormatInt(e.Size, 10) + " bytes is over the server's limit of " + strconv.FormatInt(e.Limit, 10)
}

// Unwrap returns ErrTooLarge.
func (e *SizeError) Unwrap() error { return ErrTooLarge }
