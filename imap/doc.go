// Package imap is a client for IMAP4rev1 and IMAP4rev2 (RFC 3501, RFC 9051).
//
// Client is the session: Dial connects and upgrades with STARTTLS, then Login
// or Authenticate, Select, and typed commands. A command that needs an
// extension the server does not announce is refused before anything is sent.
// Messages are fetched one at a time and large content is streamed, so a
// mailbox or a message of any size costs the same memory.
//
// Under it the protocol layer is public: Conn sends commands built with Command,
// which quotes or sends as literals whatever its arguments need, and Reader
// turns a server's bytes into Response values.
//
// What a server sends is not trusted. Damaged responses are read as far as
// possible and carry defects; Limits bounds lines, literals, response size,
// nesting and item counts. STARTTLS is required unless [WithSecurity] says
// otherwise, also of a session without a password. Passwords are not sent
// without TLS, and anything a
// server sends after accepting STARTTLS and before the handshake ends the
// connection.
//
// The extensions with typed support are APPENDLIMIT, BINARY, COMPRESS=DEFLATE,
// CONDSTORE, ENABLE, ESEARCH, ID, IDLE, LIST-EXTENDED, LIST-STATUS, LITERAL+,
// LITERAL-, MOVE, MULTIAPPEND, NAMESPACE, OBJECTID, QRESYNC, SASL-IR, SORT,
// SPECIAL-USE, THREAD, UIDPLUS, UNSELECT and UTF8=ACCEPT. Others can be driven
// through Conn.
package imap
