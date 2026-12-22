// Package pop3 reads a mailbox on a POP3 server (RFC 1939), with CAPA and
// response codes (RFC 2449, RFC 3206), STLS (RFC 2595), AUTH (RFC 5034) and
// UTF8 and LANG (RFC 6856).
//
// A [Client] is a session that has been greeted, secured and, when asked,
// authenticated:
//
//	c, err := pop3.Dial(ctx, "mail.example.com",
//		pop3.WithSecurity(pop3.TLS),
//		pop3.WithCredentials(sasl.Credentials{Username: "me", Password: password}))
//	...
//	entries, err := c.UIDL(ctx)
//	msg, err := c.Message(ctx, entries[0].Number)
//
// [Conn] is the protocol underneath: commands, responses, multi-line bodies and
// capabilities, with nothing done unasked.
//
// # Security
//
// STLS is required unless [WithSecurity] says otherwise: a server that offers no
// encryption gives an error, also to a session without a password.
// [StartTLSIfOffered] must be asked for, since whoever controls the network can
// then switch encryption off. Certificates are verified, and no password, token
// or APOP digest is sent over an unencrypted connection without
// [AllowInsecureAuth]. Whatever a server sends ahead of the TLS
// handshake ends the connection. CR, LF and NUL are refused in every argument.
//
// # Errors
//
// A response of -ERR is a *[ResponseError] and leaves the session usable. A
// call that fails with an I/O error, a timeout, a cancellation or an exceeded
// limit does not: close the session and connect again.
package pop3
