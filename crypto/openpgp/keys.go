package openpgp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/gnupg"
	"recursiveai.org/go/onecrypto/openpgp/packet"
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
//
// Copies of one certificate, as an old one beside the one that revokes it, are
// judged as one and returned as one. Copies are those the source returns for the
// addresses in list: a revoking copy that the source does not find by any of
// them is not seen. Where a candidate cannot be judged within
// the limit on signature checks, or has a newer subkey that may not have been,
// the error matches [onecrypto.ErrLimit]: an older key is not used in its
// place, and the address is not reported as missing. A certificate with more
// than 32 bound subkeys newer than the one chosen is refused in the same way,
// without judging them.
//
// An error of the source ends the lookup, with one exception. An error matching
// [onecrypto.ErrUnsupported], and not [onecrypto.ErrLimit], says that there was
// a key which cannot be read; a source that asks several places may return it
// together with the certificates the others gave, joined with [errors.Join] if
// there are several. It is returned only when none of those certificates serves
// the address.
func ResolveRecipients(ctx context.Context, src KeySource, list []string, at time.Time, p *policy.Policy) (to pgp.Keyring, missing []string, err error) {
	// A source may hold an old copy of a certificate beside the one that
	// revokes it, so the copies found for any address are judged as one.
	found := make([]pgp.Keyring, len(list))
	unread := make([]error, len(list))
	var all pgp.Keyring
	for i, address := range list {
		if found[i], err = src.Find(ctx, address); err != nil {
			if !errors.Is(err, onecrypto.ErrUnsupported) || errors.Is(err, onecrypto.ErrLimit) {
				return nil, nil, err
			}
			unread[i] = err
		}
		all = append(all, found[i]...)
	}
	_, joined, err := joinCopies(all)
	if err != nil {
		return nil, nil, err
	}
	// A certificate is judged once, however many addresses find it.
	judged := map[*pgp.Certificate]error{}
	serves := map[*pgp.Certificate]bool{}
	for i, address := range list {
		var chosen *pgp.Certificate
		for _, c := range found[i] {
			if c == nil {
				continue
			}
			c = joined[c]
			if !named(c, address) {
				continue
			}
			if _, done := judged[c]; !done {
				serves[c], judged[c] = canEncrypt(c, at, p)
			}
			ok, err := serves[c], judged[c]
			if ok {
				ok, err = certified(c, address, at, p)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("openpgp: recipient %s: %w", address, err)
			}
			if ok {
				chosen = c
				break
			}
		}
		if chosen == nil && unread[i] != nil {
			return nil, nil, fmt.Errorf("openpgp: recipient %s: %w", address, unread[i])
		}
		if chosen == nil {
			missing = append(missing, address)
		} else if !slices.Contains(to, chosen) {
			to = append(to, chosen)
		}
	}
	return to, missing, nil
}

// named reports a user ID of c that gives the address, certified or not.
func named(c *pgp.Certificate, address string) bool {
	return slices.ContainsFunc(c.UserIDs, func(u *pgp.UserID) bool { return lower(u.Email()) == lower(address) })
}

// canEncrypt reports a key of c to encrypt to.
func canEncrypt(c *pgp.Certificate, at time.Time, p *policy.Policy) (bool, error) {
	keys := c.EncryptionKeys(at, p)
	if passedOver(c, keys, encryption, at, p) {
		return false, errUnjudged
	}
	if len(keys) == 0 {
		if c.Primary.State(at, p).LimitReached {
			return false, errUnjudged
		}
		return false, nil
	}
	return true, nil
}

// certified reports that the key of c certified a user ID giving the address.
func certified(c *pgp.Certificate, address string, at time.Time, p *policy.Policy) (bool, error) {
	for _, u := range c.UserIDs {
		if lower(u.Email()) != lower(address) {
			continue
		}
		switch state := c.UserIDState(u, at, p); {
		case state.Signature != nil:
			return true, nil
		case state.LimitReached:
			return false, errUnjudged
		}
	}
	return false, nil
}

const encryption = pgp.UsageEncryptCommunications | pgp.UsageEncryptStorage

// errUnjudged is returned in place of using an older key when a key could not
// be judged within the limit on signature checks: it may be the newer one the
// owner means to be used, or the old one may be revoked.
var errUnjudged = fmt.Errorf("a key was not judged within the limit on signature checks: %w", onecrypto.ErrLimit)

// maxNewerSubkeys is the most subkeys judged one by one to find whether a newer
// one than the chosen was left unjudged. Judging one costs about as much as
// judging the certificate, and anyone can add subkeys to a public one.
const maxNewerSubkeys = 32

// passedOver reports a subkey that may have been left unjudged, and is newer
// than every subkey among chosen, which were chosen for usage. With more such
// subkeys than are judged, it reports that too.
func passedOver(c *pgp.Certificate, chosen []*pgp.Key, usage pgp.Usage, at time.Time, p *policy.Policy) bool {
	var newest uint32
	for _, k := range chosen {
		if k != c.Primary {
			newest = max(newest, k.Public.Created)
		}
	}
	var newer []*pgp.Key
	for _, k := range c.Subkeys {
		if slices.Contains(chosen, k) || newest > 0 && k.Public.Created <= newest {
			continue
		}
		// Without a binding signature a subkey is never valid (RFC 9580
		// section 10.1), judged or not.
		if !slices.ContainsFunc(k.Signatures, func(s *packet.Signature) bool { return s.Type == packet.SigSubkeyBinding }) {
			continue
		}
		if newer = append(newer, k); len(newer) > maxNewerSubkeys {
			return true
		}
	}
	return slices.ContainsFunc(newer, func(k *pgp.Key) bool {
		// Judged by itself a key has the whole limit to itself.
		s := k.State(at, p)
		return s.LimitReached || s.Valid && s.Usage&usage != 0
	})
}

// joinCopies returns ring with each certificate once, holding what all its
// copies hold, and what each certificate of ring became.
func joinCopies(ring pgp.Keyring) (pgp.Keyring, map[*pgp.Certificate]*pgp.Certificate, error) {
	var groups []pgp.Keyring
	at := map[string]int{}
	for _, c := range ring {
		if c == nil {
			continue
		}
		// A key of an unknown kind may have no fingerprint, and is then a
		// copy of nothing.
		id := string(c.Fingerprint())
		i, known := at[id]
		if !known || id == "" {
			i = len(groups)
			at[id], groups = i, append(groups, nil)
		}
		if !slices.Contains(groups[i], c) {
			groups[i] = append(groups[i], c)
		}
	}
	out := make(pgp.Keyring, 0, len(groups))
	of := map[*pgp.Certificate]*pgp.Certificate{}
	for _, copies := range groups {
		one := copies[0]
		if len(copies) > 1 {
			// The reader joins the copies it finds in one input.
			var b bytes.Buffer
			for _, c := range copies {
				if _, err := c.WriteWithLocalTo(&b); err != nil {
					return nil, nil, err
				}
			}
			joined, err := pgp.ParseCertificates(b.Bytes(), policy.Limits{})
			if err != nil {
				return nil, nil, err
			}
			if len(joined) != 1 {
				return nil, nil, errors.New("openpgp: copies of a certificate do not join")
			}
			one = joined[0]
		}
		out = append(out, one)
		for _, c := range copies {
			of[c] = one
		}
	}
	return out, of, nil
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
			if f == nil || len(k.Fingerprint()) == 0 {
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
