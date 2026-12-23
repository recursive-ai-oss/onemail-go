package sasl

import (
	"crypto/tls"
	"fmt"
	"slices"
	"strings"
)

// Credentials is what the caller holds. Which fields are set decides which
// mechanisms Select can use. Getting and refreshing tokens is the caller's job.
type Credentials struct {
	// Username is the name to authenticate as.
	Username string
	// Password is used by the password mechanisms.
	Password string
	// AuthzID is the identity to act as, "" for the user's own. When it names
	// someone else, [Select] keeps only the mechanisms that can say so: SCRAM,
	// OAUTHBEARER, GSSAPI and PLAIN.
	AuthzID string
	// Token is an OAuth 2.0 access token.
	Token string
	// GSS supplies security contexts for GSSAPI and GSS-SPNEGO, which are
	// used only when it is set.
	GSS GSSSource
	// NoLegacy leaves out mechanisms marked [Info.Legacy].
	NoLegacy bool
}

// Target describes the connection the exchange will run on.
type Target struct {
	// Service is the protocol's service name: "smtp", "imap" or "pop".
	Service string
	// Host and Port are the server's.
	Host string
	Port int
	// TLS is the state of the TLS session, nil when the connection is not
	// encrypted.
	TLS *tls.ConnectionState
	// AllowInsecure lets a secret go over an unencrypted connection.
	AllowInsecure bool
}

// Select returns the mechanisms to try, strongest first, from the names the
// server offers (compared without regard to ASCII case) and what the caller
// holds:
//
//  1. SCRAM-SHA-256-PLUS, SCRAM-SHA-1-PLUS (a password and a TLS session),
//     bound with tls-server-end-point; see [Rebind] for a server that wants
//     tls-exporter
//  2. OAUTHBEARER, XOAUTH2 (a user name and a token)
//  3. SCRAM-SHA-256, SCRAM-SHA-1
//  4. GSSAPI, GSS-SPNEGO (a GSS source)
//  5. NTLM, CRAM-MD5 (legacy)
//  6. PLAIN, LOGIN
//
// A mechanism that needs encryption is left out on an unencrypted connection
// unless the target allows it. When nothing is left the error matches
// [ErrNoMechanism] and names what was offered.
//
// With an AuthzID that is not the user name, XOAUTH2, GSS-SPNEGO, NTLM,
// CRAM-MD5 and LOGIN are left out, as they would sign the user in as himself;
// OAUTHBEARER sends the AuthzID.
//
// EXTERNAL is never selected; ask for it by name.
func Select(offered []string, cred Credentials, target Target) ([]Mechanism, error) {
	has := func(name string) bool {
		return slices.ContainsFunc(offered, func(o string) bool { return strings.EqualFold(o, name) })
	}
	var candidates []Mechanism
	add := func(m ...Mechanism) { candidates = append(candidates, m...) }
	user, pass := cred.Username, cred.Password
	password := user != "" && pass != ""

	binding, bound := TLSServerEndPoint(target.TLS)
	// "y" tells the server that no -PLUS mechanism was seen.
	var plain []SCRAMOption
	if bound && !slices.ContainsFunc(offered, func(o string) bool {
		return strings.HasPrefix(strings.ToUpper(o), "SCRAM-") && strings.HasSuffix(strings.ToUpper(o), "-PLUS")
	}) {
		plain = append(plain, WithBindingNotOffered())
	}
	if password && bound {
		bound := []SCRAMOption{WithChannelBinding(binding)}
		if exported, ok := TLSExporter(target.TLS); ok {
			bound = append(bound, withOtherBinding(exported))
		}
		add(SCRAMSHA256(cred.AuthzID, user, pass, bound...), SCRAMSHA1(cred.AuthzID, user, pass, bound...))
	}
	// The identity to act as, when it is not the user's own.
	other := cred.AuthzID != "" && cred.AuthzID != user
	if user != "" && cred.Token != "" {
		// The name in an OAUTHBEARER message is the authorization identity
		// (RFC 7628 section 3.1); who signs in is what the token says.
		as := user
		if other {
			as = cred.AuthzID
		}
		add(OAuthBearer(as, cred.Token, target.Host, target.Port), XOAuth2(user, cred.Token))
	}
	if password {
		add(SCRAMSHA256(cred.AuthzID, user, pass, plain...), SCRAMSHA1(cred.AuthzID, user, pass, plain...))
	}
	if cred.GSS != nil {
		add(GSSAPI(cred.GSS, target.Service, target.Host, cred.AuthzID),
			GSSSPNEGO(cred.GSS, target.Service, target.Host))
	}
	if password {
		add(NTLM("", user, pass), CRAMMD5(user, pass), Plain(cred.AuthzID, user, pass), Login(user, pass))
	}

	var out []Mechanism
	var unable bool // a mechanism was left out for the AuthzID
	for _, m := range candidates {
		info := m.Info()
		if !has(info.Name) || info.Legacy && cred.NoLegacy {
			continue
		}
		if !info.Cleartext && target.TLS == nil && !target.AllowInsecure {
			continue
		}
		if other && !actsAs(info.Name) {
			unable = true
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		names := strings.Join(offered, " ")
		if names == "" {
			names = "none"
		}
		if unable {
			return nil, fmt.Errorf("%w that can act as another identity (server offers: %s)", ErrNoMechanism, names)
		}
		return nil, fmt.Errorf("%w (server offers: %s)", ErrNoMechanism, names)
	}
	return out, nil
}

// actsAs reports that the mechanism Select builds under this name carries an
// authorization identity.
func actsAs(name string) bool {
	switch name {
	case "XOAUTH2", "GSS-SPNEGO", "NTLM", "CRAM-MD5", "LOGIN":
		return false
	}
	return true
}
