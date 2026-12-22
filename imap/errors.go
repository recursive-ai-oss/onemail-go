package imap

import (
	"errors"
	"fmt"

	"recursiveai.org/go/onemail/internal/wire"
)

// Errors matched with errors.Is. A limit that was reached matches
// item.ErrLimit, a cancelled call the context's error, a timeout
// os.ErrDeadlineExceeded and a failed SASL exchange sasl.ErrExchange.
var (
	// ErrClosed reports that the server closed or reset the connection.
	ErrClosed = wire.ErrClosed
	// ErrViolation reports that the server broke the protocol in a way the
	// session cannot continue from.
	ErrViolation = wire.ErrViolation
	// ErrArgument reports an argument that cannot be sent as the grammar
	// requires, such as one holding CR, LF or NUL. Nothing has been written.
	ErrArgument = wire.ErrArgument
	// ErrTLSRequired reports that encryption was required and the connection
	// could not be encrypted.
	ErrTLSRequired = wire.ErrTLSRequired
	// ErrTLS reports a failed handshake or certificate check.
	ErrTLS = wire.ErrTLS
	// ErrInsecureAuth reports that a secret would have been sent over an
	// unencrypted connection. Nothing has been written.
	ErrInsecureAuth = wire.ErrInsecureAuth
	// ErrLoginDisabled reports that the server forbids LOGIN and offers no
	// AUTHENTICATE PLAIN. Nothing has been written.
	ErrLoginDisabled = errors.New("imap: the server does not accept a password")
	// ErrBusy reports a command started while a Fetch or Idle enumeration of
	// the same client is open.
	ErrBusy = errors.New("imap: another command is in progress")
	// ErrNoContent reports that the server sent nothing for the content asked
	// for: the message or the section is not there.
	ErrNoContent = errors.New("imap: the server sent no content")
)

// TLSError reports a failed TLS handshake, certificate verification included.
type TLSError = wire.TLSError

// CommandError reports that the server answered NO or BAD, or refused the
// connection with BYE.
type CommandError struct {
	// Command is the command's name, or "" for the greeting.
	Command string
	// Response is the server's answer.
	Response *Response
}

// Status is NO, BAD or BYE.
func (e *CommandError) Status() string { return e.Response.Status }

// Code is the name of the response code, such as TRYCREATE, or "".
func (e *CommandError) Code() string {
	if e.Response.Code == nil {
		return ""
	}
	return e.Response.Code.Name
}

// Error describes the failure.
func (e *CommandError) Error() string {
	name := e.Command
	if name == "" {
		name = "connecting"
	}
	return fmt.Sprintf("imap: %s: %s %s", name, e.Response.Status, e.Response.Text)
}

// CapabilityError reports a command that needs a capability the server does
// not announce. Nothing has been written. It matches errors.ErrUnsupported.
type CapabilityError struct{ Capability string }

// Error names the capability.
func (e *CapabilityError) Error() string {
	return "imap: the server does not offer " + e.Capability
}

// Unwrap returns errors.ErrUnsupported.
func (e *CapabilityError) Unwrap() error { return errors.ErrUnsupported }

func argumentError(why string) error { return fmt.Errorf("%w: %s", ErrArgument, why) }

// clearError refuses a session that would stay unencrypted; it names the option
// that allows one.
type clearError string

func (e clearError) Error() string {
	return "imap: " + string(e) + " (use WithSecurity(imap.StartTLSIfOffered) to allow that)"
}

func (e clearError) Unwrap() error { return ErrTLSRequired }
