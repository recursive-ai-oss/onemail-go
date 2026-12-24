package openpgp_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/openpgp"
)

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Signed content of many short parts, or of many header fields, is opened and
// shown in proportion to its size.
func TestShownMessageCost(t *testing.T) {
	for name, inner := range map[string]string{
		"parts":  "Content-Type: multipart/mixed; boundary=b\r\n\r\n" + strings.Repeat("--b\n\n", 9000) + "--b--\r\n",
		"fields": "Content-Type: text/plain\r\n" + strings.Repeat("X: y\r\n", 9000) + "\r\nbody\r\n",
	} {
		m := parse(t, "From: a@example.org\r\nContent-Type: multipart/signed; boundary=s; protocol=\"application/pgp-signature\"; micalg=pgp-sha256\r\n\r\n"+
			"--s\r\n"+inner+"\r\n--s\r\nContent-Type: application/pgp-signature\r\n\r\njunk\r\n--s--\r\n")
		var r *openpgp.Result
		var err error
		opened := allocated(func() { r, err = openpgp.Open(m) })
		if err != nil || r.Message() == nil {
			t.Fatal(name, err)
		}
		if got := written(t, r.Message()); name == "parts" && got < len(inner) {
			t.Fatal(name, "shown", got)
		}
		shown := allocated(func() { _, err = r.Message().WriteTo(discard{}) })
		// Before, the parts took 1.7 GB to open and the fields 2 GB.
		if err != nil || opened > 256<<20 || shown > 32<<20 {
			t.Error(name, "allocated", opened, "to open and", shown, "to write", err)
		}
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// withSubkeys is a certificate with one good encryption subkey and n newer ones
// whose binding signatures do not check, as anyone can add to a public one.
func withSubkeys(t *testing.T, n int, bound bool, ids ...string) pgp.Keyring {
	t.Helper()
	alice, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: ids, Time: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	list := packets(t, binaryKey(t, alice))
	// The encryption subkey is the last one, with its binding after it.
	at := -1
	for i, f := range list {
		if k, ok := f.Packet.(*packet.PublicKey); ok && k.Subkey {
			at = i
		}
	}
	key, sig := list[at].Packet.(*packet.PublicKey), list[at+1].Packet.(*packet.Signature)
	data := octets(t, list)
	for i := range n {
		other := &packet.PublicKey{Subkey: true, Version: key.Version, Created: key.Created + 1 + uint32(i), Algorithm: key.Algorithm, Curve: key.Curve, MPIs: key.MPIs, KDF: key.KDF, Raw: key.Raw}
		added := []*packet.Framed{{Packet: other}}
		if bound {
			added = append(added, &packet.Framed{Packet: sig})
		}
		data = append(data, octets(t, added)...)
	}
	ring, err := pgp.ParseCertificates(data, policy.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ring[0].Subkeys) < n {
		t.Fatal("subkeys", len(ring[0].Subkeys))
	}
	return ring
}

// Newer subkeys are judged one by one to a bound, past which the certificate is
// at a limit. Those with no binding signature cost and count nothing.
func TestNewerSubkeysBound(t *testing.T) {
	const address = "alice@example.org"
	for _, tc := range []struct {
		n            int
		bound, limit bool
	}{{32, true, false}, {33, true, true}, {200, false, false}} {
		ring := withSubkeys(t, tc.n, tc.bound, "Alice <"+address+">")
		to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(ring), []string{address}, time.Time{}, nil)
		if errors.Is(err, onecrypto.ErrLimit) != tc.limit || len(missing) != 0 || (len(to) == 1) == tc.limit {
			t.Error(tc.n, tc.bound, "resolve:", len(to), missing, err)
		}
		_, err = openpgp.Encrypt(parse(t, plain("a@example.org", "Hi.\r\n")), ring)
		if errors.Is(err, onecrypto.ErrLimit) != tc.limit || (err == nil) == tc.limit {
			t.Error(tc.n, tc.bound, "encrypt:", err)
		}
	}
}

// One certificate found by many addresses is judged once.
func TestCertificateJudgedOnce(t *testing.T) {
	var ids, list []string
	for i := range 40 {
		list = append(list, fmt.Sprintf("u%d@example.org", i))
		ids = append(ids, "U <"+list[i]+">")
	}
	ring := withSubkeys(t, 30, true, ids...)
	resolve := func(addresses []string) uint64 {
		return allocated(func() {
			to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(ring), addresses, time.Time{}, nil)
			if err != nil || len(to) != 1 || len(missing) != 0 {
				t.Fatal(len(to), missing, err)
			}
		})
	}
	resolve(list[:1])
	if one, all := resolve(list[:1]), resolve(list); all > 8*one {
		t.Error("one address allocates", one, "and forty", all)
	}
}

// A key that cannot be read in one place does not hide a good one from another;
// with no good one it is an error, and not "no key".
func TestUnreadableBesideGoodKey(t *testing.T) {
	alice := newKey(t, "Alice <alice@example.org>")
	public, err := alice.WithoutSecrets()
	if err != nil {
		t.Fatal(err)
	}
	_, unsupported := openpgp.ParseUntrustedCertificates(slices.Concat(tooLong(6), []byte{0xC0 | 13, 1, 'x'}), openpgp.Limits{})
	resolve := func(ring pgp.Keyring, sourceErr error) (int, []string, error) {
		src := openpgp.KeySourceFunc(func(context.Context, string) (pgp.Keyring, error) { return ring, sourceErr })
		to, missing, err := openpgp.ResolveRecipients(context.Background(), src, []string{"alice@example.org"}, time.Time{}, nil)
		return len(to), missing, err
	}
	if n, missing, err := resolve(pgp.Keyring{public}, errors.Join(unsupported)); err != nil || n != 1 {
		t.Error("good key beside:", n, missing, err)
	}
	other := newKey(t, "Bob <bob@example.org>")
	for name, ring := range map[string]pgp.Keyring{"none": nil, "another's": {other}} {
		if n, missing, err := resolve(ring, unsupported); !errors.Is(err, onecrypto.ErrUnsupported) || n != 0 || len(missing) != 0 {
			t.Error(name, n, missing, err)
		}
	}
	// Any other failure ends the lookup, whatever came with it.
	for _, e := range []error{errors.New("down"), errors.Join(unsupported, fmt.Errorf("big: %w", onecrypto.ErrLimit))} {
		if n, _, err := resolve(pgp.Keyring{public}, e); !errors.Is(err, e) || n != 0 {
			t.Error(n, err)
		}
	}
}

// A header too large to read beside a small one leaves neither to be used.
func TestAutocryptOversizedBesideSmall(t *testing.T) {
	alice := newKey(t, "Alice <alice@example.org>")
	small := "Autocrypt: addr=alice@example.org; keydata=" + encode(binaryKey(t, alice)) + "\r\n"
	large := "Autocrypt: addr=alice@example.org; keydata=" + strings.Repeat("AAAA", 40<<10) + "\r\n"
	read := func(headers string) (*openpgp.Autocrypt, pgp.AutocryptMessage) {
		m := parse(t, "From: alice@example.org\r\n"+headers+"\r\nHi.\r\n")
		return openpgp.ReadAutocrypt(m), openpgp.AutocryptMessage(m, time.Now(), false)
	}
	if a, m := read(small); a.Selected == nil || len(m.Headers) != 1 {
		t.Fatal("the small one alone:", a.Headers, len(m.Headers))
	}
	for _, headers := range []string{small + large, large + small} {
		if a, m := read(headers); a.Selected != nil || len(m.Headers) != 0 {
			t.Error("beside a large one:", a.Selected != nil, len(m.Headers))
		}
	}
}
