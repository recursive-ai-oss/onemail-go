// Package krb5 is a Kerberos 5 client that signs in to a mail server through
// the GSSAPI and GSS-SPNEGO mechanisms of package sasl, without help from the
// operating system.
//
// A [Client] starts from a password ([NewWithPassword]), a keytab
// ([NewWithKeytab]) or a credential cache that another tool filled
// ([NewFromCCache]); [NewFromDefaultCache] is the current user's sign-in. It is a sasl.GSSSource, so it goes straight into
// sasl.Credentials:
//
//	client, err := krb5.NewWithPassword("alice@EXAMPLE.COM", password, krb5.WithConfig(config))
//	...
//	smtp.WithCredentials(sasl.Credentials{GSS: client})
//
// It implements the authentication service, ticket-granting service and
// application exchanges of RFC 4120 with encrypted-timestamp
// pre-authentication, referrals (RFC 6806), the GSS-API mechanism of RFC 4121
// and its negotiation through SPNEGO (RFC 4178).
//
// The encryption types are AES with SHA-1 (RFC 3962) and AES with SHA-2
// (RFC 8009). DES, triple DES and RC4 are refused with
// [ErrEncryptionType].
//
// # Network use
//
// The only hosts contacted are the key distribution centres of the
// configuration, or those found by DNS SRV records when, and only when, the
// caller supplies a [Resolver]. No file is read unless the caller names it, and
// no environment variable is consulted, except by [NewFromDefaultCache] and
// [LoadDefaultConfig], which look where the system's Kerberos tools do.
//
// Delegation of credentials to the server is not offered.
package krb5
