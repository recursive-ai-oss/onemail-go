package smtp

import (
	"fmt"
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/internal/wire"
)

// MailOptions are the parameters of MAIL FROM. Zero values are left out.
type MailOptions struct {
	// Size is the message's size in bytes (RFC 1870).
	Size int64
	// Body is "7BIT", "8BITMIME" or "BINARYMIME" (RFC 6152, RFC 3030).
	Body string
	// SMTPUTF8 announces internationalised addresses or headers (RFC 6531).
	SMTPUTF8 bool
	// RequireTLS asks every further hop to use TLS (RFC 8689).
	RequireTLS bool
	// Return is "FULL" or "HDRS": what a failure report returns (RFC 3461).
	Return string
	// EnvelopeID identifies the message in delivery reports (RFC 3461).
	EnvelopeID string
	// Auth is the identity that submitted the message (RFC 4954 section 5).
	Auth string
	// Extra holds further parameters, sent as written.
	Extra []string
}

// RcptOptions are the parameters of RCPT TO. Zero values are left out.
type RcptOptions struct {
	// Notify says when a delivery report is wanted: "NEVER", or any of
	// "SUCCESS", "FAILURE" and "DELAY" (RFC 3461).
	Notify []string
	// OriginalRecipient is the address first given, as "type;address", such as
	// "rfc822;bob@example.com".
	OriginalRecipient string
	// Extra holds further parameters, sent as written.
	Extra []string
}

func argumentError(what string) error { return fmt.Errorf("%w: %s", ErrArgument, what) }

// checkAddress refuses an address that would not stay between its angle
// brackets: control characters anywhere, and blanks or brackets outside a
// quoted local part.
func checkAddress(a string) error {
	quoted, escaped := false, false
	for i := 0; i < len(a); i++ {
		c := a[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return argumentError("control character in an address")
		case escaped:
			escaped = false
		case quoted && c == '\\':
			escaped = true
		case c == '"':
			quoted = !quoted
		case !quoted && (c == ' ' || c == '<' || c == '>'):
			return argumentError("blank or angle bracket in an address")
		}
	}
	if quoted {
		return argumentError("unterminated quotes in an address")
	}
	return nil
}

// xtext encodes a parameter value (RFC 3461 section 4).
func xtext(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c > ' ' && c < 0x7f && c != '+' && c != '=' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "+%02X", c)
		}
	}
	return b.String()
}

func extras(b *strings.Builder, extra []string) error {
	for _, e := range extra {
		if err := wire.CheckArgument(e); err != nil {
			return err
		}
		b.WriteString(" " + e)
	}
	return nil
}

// MailCommand returns the MAIL command for a sender, "" being the null
// reverse-path, without its CRLF.
func MailCommand(sender string, o MailOptions) (string, error) {
	if err := checkAddress(sender); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("MAIL FROM:<" + sender + ">")
	if o.Size > 0 {
		b.WriteString(" SIZE=" + strconv.FormatInt(o.Size, 10))
	}
	if o.Body != "" {
		body := upper(o.Body)
		if body != "7BIT" && body != "8BITMIME" && body != "BINARYMIME" {
			return "", argumentError("unknown body type")
		}
		b.WriteString(" BODY=" + body)
	}
	if o.SMTPUTF8 {
		b.WriteString(" SMTPUTF8")
	}
	if o.RequireTLS {
		b.WriteString(" REQUIRETLS")
	}
	if o.Return != "" {
		ret := upper(o.Return)
		if ret != "FULL" && ret != "HDRS" {
			return "", argumentError("RET must be FULL or HDRS")
		}
		b.WriteString(" RET=" + ret)
	}
	if o.EnvelopeID != "" {
		if err := wire.CheckArgument(o.EnvelopeID); err != nil {
			return "", err
		}
		b.WriteString(" ENVID=" + xtext(o.EnvelopeID))
	}
	if o.Auth != "" {
		if err := wire.CheckArgument(o.Auth); err != nil {
			return "", err
		}
		b.WriteString(" AUTH=" + xtext(o.Auth))
	}
	if err := extras(&b, o.Extra); err != nil {
		return "", err
	}
	return b.String(), nil
}

// RcptCommand returns the RCPT command for a recipient, without its CRLF.
func RcptCommand(recipient string, o RcptOptions) (string, error) {
	if err := checkAddress(recipient); err != nil {
		return "", err
	}
	if recipient == "" {
		return "", argumentError("empty recipient")
	}
	var b strings.Builder
	b.WriteString("RCPT TO:<" + recipient + ">")
	if len(o.Notify) > 0 {
		values := make([]string, len(o.Notify))
		for i, n := range o.Notify {
			switch v := upper(n); {
			case v == "NEVER" && len(o.Notify) == 1, v == "SUCCESS", v == "FAILURE", v == "DELAY":
				values[i] = v
			default:
				return "", argumentError("NOTIFY takes NEVER alone, or SUCCESS, FAILURE and DELAY")
			}
		}
		b.WriteString(" NOTIFY=" + strings.Join(values, ","))
	}
	if o.OriginalRecipient != "" {
		kind, addr, ok := strings.Cut(o.OriginalRecipient, ";")
		if !ok || kind == "" || strings.ContainsAny(kind, " \r\n\x00") || wire.CheckArgument(addr) != nil {
			return "", argumentError("the original recipient must be type;address")
		}
		b.WriteString(" ORCPT=" + kind + ";" + xtext(addr))
	}
	if err := extras(&b, o.Extra); err != nil {
		return "", err
	}
	return b.String(), nil
}
