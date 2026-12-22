package openpgp

import (
	"context"
	"errors"
	"slices"
	"time"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/gnupg"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/eml"
)

// KeySource finds certificates for a mail address: a keyring, a GnuPG home, or
// a directory such as a Web Key Directory. What it returns are candidates;
// [ResolveRecipients] decides which may be used.
type KeySource interface {
	Find(ctx context.Context, address string) (pgp.Keyring, error)
}

// KeySourceFunc makes a function a [KeySource], such as one over the Web Key
// Directory client of recursiveai.org/go/onecrypto/online.
type KeySourceFunc func(ctx context.Context, address string) (pgp.Keyring, error)

// Find calls f.
func (f KeySourceFunc) Find(ctx context.Context, address string) (pgp.Keyring, error) {
	return f(ctx, address)
}

// Keys is the source of the certificates of a keyring that carry the address
// in a user ID.
func Keys(ring pgp.Keyring) KeySource {
	return KeySourceFunc(func(_ context.Context, address string) (pgp.Keyring, error) {
		return ring.ByEmail(address), nil
	})
}

// Recipients returns the addresses of To, Cc and Bcc, each once.
func Recipients(m *eml.Message) []string {
	var out []string
	seen := map[string]bool{}
	if m == nil || m.Root == nil {
		return nil
	}
	for _, name := range []string{"to", "cc", "bcc"} {
		for f := range m.Root.Header.All() {
			if lower(f.Name()) != name {
				continue
			}
			for _, a := range addresses(f) {
				if a != "" && !seen[lower(a)] {
					seen[lower(a)] = true
					out = append(out, a)
				}
			}
		}
	}
	return out
}

// ResolveRecipients returns for each address the first certificate of the
// source that can encrypt at the time and whose own key certified a user ID
// naming the address; anyone can add a user ID to a public certificate, so
// others do not count. missing lists the addresses with none. A zero time means
// now, a nil policy [policy.Standard].
func ResolveRecipients(ctx context.Context, src KeySource, list []string, at time.Time, p *policy.Policy) (to pgp.Keyring, missing []string, err error) {
	for _, address := range list {
		found, err := src.Find(ctx, address)
		if err != nil {
			return nil, nil, err
		}
		i := slices.IndexFunc(found, func(c *pgp.Certificate) bool { return usable(c, address, at, p) })
		if i < 0 {
			missing = append(missing, address)
			continue
		}
		if c := found[i]; !slices.Contains(to, c) {
			to = append(to, c)
		}
	}
	return to, missing, nil
}

func usable(c *pgp.Certificate, address string, at time.Time, p *policy.Policy) bool {
	if len(c.EncryptionKeys(at, p)) == 0 {
		return false
	}
	return slices.ContainsFunc(c.UserIDs, func(u *pgp.UserID) bool {
		return lower(u.Email()) == lower(address) && c.UserIDState(u, at, p).Signature != nil
	})
}

// SecretKeys returns the certificates of a GnuPG home that have a secret key in
// it, with those keys attached, for [WithSecretKeys] or signing. unlock is
// asked for the passphrase of a protected key and may be nil; a key that does
// not open is left out. The returned certificates hold the secrets unprotected.
func SecretKeys(home *gnupg.Home, unlock pgp.PassphraseFunc) (pgp.Keyring, error) {
	if home == nil {
		return nil, errors.New("openpgp: no GnuPG home")
	}
	files := home.SecretKeys()
	var out pgp.Keyring
	for _, c := range home.Certificates {
		whole, attached := c, false
		for _, k := range c.Keys() {
			f := files[string(k.Fingerprint())]
			if f == nil {
				continue
			}
			var pass []byte
			if f.Protection != 0 && unlock != nil {
				var err error
				if pass, err = unlock(k); err != nil {
					continue
				}
			}
			secret, err := f.Unlock(pass)
			if err != nil {
				continue
			}
			next, err := f.Attach(whole, secret)
			if err != nil {
				continue
			}
			whole, attached = next, true
		}
		if attached {
			out = append(out, whole)
		}
	}
	return out, nil
}
