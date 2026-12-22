// Package dkim signs and verifies DomainKeys Identified Mail signatures
// (RFC 6376, with the algorithms of RFC 8301 and RFC 8463) and Authenticated
// Received Chain sets (RFC 8617), and looks up their key records.
//
// Messages are taken as the bytes received and are never re-serialised before
// hashing. Verify and VerifyARC give a Result for each signature; Signer and
// Sealer add new ones. Results render as Authentication-Results method results
// through the types of package eml.
//
// Key records come from a Resolver: by default a DNS client of the system's name
// servers, which a Cache can wrap, or a Table in memory.
//
// The defaults are stricter than the standards require where a pass would
// otherwise cover less than a reader sees: see AllowBodyLengthLimit,
// AllowUnsignedFrom and AllowRSASHA1.
package dkim
