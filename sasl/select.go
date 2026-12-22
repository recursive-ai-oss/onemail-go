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
	// AuthzID is the identity to act as, "" for the user's own.
	AuthzID string
	// Token is an OAuth 2.0 access token.
	Token string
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
// holds. A mechanism that needs encryption is left out on an unencrypted
// connection unless the target allows it. When nothing is left the error
// matches [ErrNoMechanism] and names what was offered.
//
// EXTERNAL is never selected; ask for it by name.
func Select(offered []string, cred Credentials, target Target) ([]Mechanism, error) {
	has := func(name string) bool {
		return slices.ContainsFunc(offered, func(o string) bool { return strings.EqualFold(o, name) })
	}
	var candidates []Mechanism
	if cred.Username != "" && cred.Password != "" {
		candidates = append(candidates, Plain(cred.AuthzID, cred.Username, cred.Password))
	}
	var out []Mechanism
	for _, m := range candidates {
		info := m.Info()
		if !has(info.Name) || info.Legacy && cred.NoLegacy {
			continue
		}
		if !info.Cleartext && target.TLS == nil && !target.AllowInsecure {
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		names := strings.Join(offered, " ")
		if names == "" {
			names = "none"
		}
		return nil, fmt.Errorf("%w (server offers: %s)", ErrNoMechanism, names)
	}
	return out, nil
}
