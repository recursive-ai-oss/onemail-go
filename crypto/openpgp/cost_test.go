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

// A header over 10 KiB is invalid, so it never stands in the way of a single
// valid one. The size counts the name and the folding, a line break as two.
func TestAutocryptHeaderSize(t *testing.T) {
	alice := newKey(t, "Alice <alice@example.org>")
	key := encode(binaryKey(t, alice))
	for _, name := range []string{"Autocrypt", "Autocrypt-Gossip"} {
		// sized is a valid field of the given size as sent, stored with the
		// given line break and padded by a non-critical attribute.
		sized := func(size int, nl string) string {
			head := name + ": addr=alice@example.org; _pad="
			tail := ";\r\n keydata=" + key
			field := head + strings.Repeat("x", size-len(head)-len(tail)) + tail
			return strings.ReplaceAll(field, "\r\n", nl) + nl
		}
		small := name + ": addr=alice@example.org; keydata=" + key + "\r\n"
		read := func(headers, nl string) ([]openpgp.AutocryptEntry, *openpgp.AutocryptEntry, int) {
			m := parse(t, "From: alice@example.org"+nl+headers+nl+"Hi."+nl)
			a := openpgp.ReadAutocrypt(m)
			passed := len(openpgp.AutocryptMessage(m, time.Now(), false).Headers)
			if name == "Autocrypt" {
				return a.Headers, a.Selected, passed
			}
			return a.Gossip, nil, passed
		}
		gossip := name != "Autocrypt"
		for _, nl := range []string{"\r\n", "\n"} {
			list, selected, passed := read(sized(10<<10, nl), nl)
			if len(list) != 1 || list[0].Err != nil || (selected == nil) != gossip || (passed == 0) != gossip {
				t.Errorf("%s %q at the limit: %v, %d passed on", name, nl, list[0].Err, passed)
			}
			list, selected, passed = read(sized(10<<10+1, nl), nl)
			if len(list) != 1 || !errors.Is(list[0].Err, onecrypto.ErrLimit) || list[0].Certificate != nil || selected != nil || passed != 0 {
				t.Errorf("%s %q over the limit: %v, %d passed on", name, nl, list[0].Err, passed)
			}
		}
		if gossip {
			continue
		}
		large := sized(10<<10+1, "\r\n")
		for _, headers := range []string{small + large, large + small, strings.Repeat(large, 70) + small} {
			list, selected, passed := read(headers, "\r\n")
			if selected == nil || selected.Certificate == nil || passed != 1 || len(list) > 65 {
				t.Error("beside a large one:", selected != nil, passed, len(list))
			}
		}
		if _, selected, passed := read(small+small+large, "\r\n"); selected != nil || passed != 2 {
			t.Error("two valid ones:", selected != nil, passed)
		}
	}
}
