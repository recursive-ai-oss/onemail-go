// Package pop3 reads a mailbox on a POP3 server (RFC 1939), with CAPA and
// response codes (RFC 2449, RFC 3206), STLS (RFC 2595), AUTH (RFC 5034) and
// UTF8 and LANG (RFC 6856).
//
// A [Client] is a session that has been greeted, secured and, when asked,
// authenticated:
//
//	c, err := pop3.Connect(ctx, "mail.example.com",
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
// By default STLS is used when the server announces it. Someone on the path can
// remove the announcement, after which mail is read in the clear: ask for
// [StartTLS] or [TLS] where that matters. Either way certificates are verified
// and no password, token or APOP digest is sent over an unencrypted connection
// without [WithAllowInsecureAuth]. Whatever a server sends ahead of the TLS
// handshake ends the connection. CR, LF and NUL are refused in every argument.
//
// # Errors
//
// A response of -ERR is a *[ResponseError] and leaves the session usable. A
// call that fails with an I/O error, a timeout, a cancellation or an exceeded
// limit does not: close the session and connect again.
package pop3
