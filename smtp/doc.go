// Package smtp submits mail to a server (RFC 5321, RFC 6409).
//
// [SendMail] does it in one call, and a [Client] sends several messages over one
// session:
//
//	c, err := smtp.Connect(ctx, "mail.example.com",
//		smtp.WithCredentials(sasl.Credentials{Username: "me", Password: password}))
//	...
//	result, err := c.Send(ctx, smtp.FromMessage(msg))
//
// [Conn] is the protocol underneath: commands, replies, capabilities, DATA and
// BDAT, with nothing done unasked. Everything an extension adds can be driven
// through it.
//
// # Security
//
// STARTTLS is required unless [WithSecurity] says otherwise, certificates are
// verified, and a password or token is not sent over an unencrypted connection
// without [WithAllowInsecureAuth]. CR, LF and NUL are refused in addresses and
// arguments. Bcc and Resent-Bcc fields are removed from every message a Client
// sends.
//
// # Line endings and signatures
//
// A Client turns bare CR and bare LF into CRLF as it sends, because a server
// that reads them as line ends can be made to see a second message inside the
// first (RFC 5321 section 2.3.8 forbids them). A signature such as DKIM covers
// the bytes, so sign after normalising: pass the message through [Normalize],
// sign the result and send that. [WithoutLineEndingNormalization] switches the
// rewriting off. Content sent as BINARYMIME and whatever goes through a Conn is
// never altered.
//
// A call that fails with an I/O error, a timeout, a cancellation or a broken
// reply leaves the session unusable: close it and connect again.
package smtp
