package openpgp_test

import (
	"context"
	"encoding/binary"
	"errors"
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

// tooLong is a version 4 key of an unknown algorithm with more material than a
// fingerprint covers (RFC 9580 section 5.5.4: its length takes two octets).
// tag is 6 for a primary key and 14 for a subkey.
func tooLong(tag byte) []byte {
	body := append([]byte{4, 0, 0, 0, 1, 100}, make([]byte, 70000)...)
	return append(binary.BigEndian.AppendUint32([]byte{0xC0 | tag, 0xFF}, uint32(len(body))), body...)
}

func packets(t *testing.T, data []byte) []*packet.Framed {
	t.Helper()
	list, err := packet.Parse(data, policy.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func octets(t *testing.T, list []*packet.Framed) []byte {
	t.Helper()
	var b []byte
	var err error
	for _, f := range list {
		if b, err = packet.Append(b, f); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func armored(t *testing.T, c *pgp.Certificate) []byte {
	t.Helper()
	public, err := c.WithoutSecrets()
	if err != nil {
		t.Fatal(err)
	}
	a, err := public.Armored()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func binaryKey(t *testing.T, c *pgp.Certificate) []byte {
	t.Helper()
	a, err := packet.DecodeArmor(armored(t, c), nil)
	if err != nil {
		t.Fatal(err)
	}
	return a.Data
}

// A key that is there and cannot be read is reported, not taken for no key.
func TestKeyTooLargeForFingerprint(t *testing.T) {
	key := slices.Concat(tooLong(6), []byte{0xC0 | 13, 1, 'x'})
	if _, err := openpgp.ParseUntrustedCertificates(key, openpgp.Limits{}); !errors.Is(err, onecrypto.ErrUnsupported) {
		t.Error("parse:", err)
	}
	var armoredKey strings.Builder
	a, err := packet.NewArmorWriter(&armoredKey, "PGP PUBLIC KEY BLOCK", nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Write(key)
	a.Close()
	m := parse(t, "From: a@example.org\r\nContent-Type: application/pgp-keys\r\n\r\n"+armoredKey.String())
	r, err := openpgp.Open(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Keys) != 0 || len(r.Defects) != 1 || r.Defects[0].Code != openpgp.DefectAttachmentUnsupported {
		t.Error("attached:", r.Keys, r.Defects)
	}
}

// A signer's certificate that names a designated revoker, carries its
// revocation and has a subkey without a fingerprint is judged: the revocation
// is by a key that was not given, and the subkey is left out.
func TestSignerWithKeyTooLarge(t *testing.T) {
	ring, err := pgp.ParseCertificates(append(limitFile(t, "revoker-cert.pgp"), tooLong(14)...), policy.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	var message strings.Builder
	a, err := packet.NewArmorWriter(&message, "PGP MESSAGE", nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Write(limitFile(t, "revoker-message.pgp"))
	a.Close()
	r, err := openpgp.Open(parse(t, plain("a@example.org", message.String())), openpgp.WithCertificates(ring...))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Signers) != 1 || !r.Signers[0].Valid() || !r.Signers[0].Signature.UncheckedRevocation {
		t.Error(r.Layers[0].Status, r.Layers[0].Err)
	}
}

// Junk past what is looked for may leave the user ID that describes a key
// unjudged. An older one does not stand in for it, and the key is at a limit:
// not valid, not missing, not revoked and not a bad signature.
func TestUnjudgedUserID(t *testing.T) {
	made := time.Now().Add(-time.Hour)
	alice, err := pgp.Generate(&pgp.GenerateOptions{Version: 4, Type: pgp.Curve25519Legacy, UserIDs: []string{"Old <alice@example.org>"}, Time: made})
	if err != nil {
		t.Fatal(err)
	}
	const current = "New <alice@example.org>"
	if err := alice.AddUserID(current, &pgp.EditOptions{Time: made.Add(time.Minute), Primary: true}); err != nil {
		t.Fatal(err)
	}
	signed, err := openpgp.Sign(parse(t, plain("alice@example.org", "Pay.\r\n")), []pgp.Signer{{Certificate: alice}})
	if err != nil {
		t.Fatal(err)
	}

	// stuffed is data with revocations that do not check after the newer user ID.
	stuffed := func(data []byte, n int) pgp.Keyring {
		list := packets(t, data)
		at := slices.IndexFunc(list, func(f *packet.Framed) bool {
			u, ok := f.Packet.(*packet.UserID)
			return ok && string(u.ID) == current
		})
		s := list[at+1].Packet.(*packet.Signature)
		var junk []*packet.Framed
		for i := range n {
			// Built anew: a copy would be written with the bytes it was read from.
			forged := &packet.Signature{Version: s.Version, Type: packet.SigCertificationRevocation, Algorithm: s.Algorithm,
				Hash: s.Hash, Salt: s.Salt, Hashed: s.Hashed, Unhashed: s.Unhashed, MPIs: s.MPIs, Raw: s.Raw}
			if forged.HashPrefix = [2]byte{byte(i), byte(i >> 8)}; forged.HashPrefix == s.HashPrefix {
				forged.HashPrefix = [2]byte{0xFF, 0xFF}
			}
			junk = append(junk, &packet.Framed{Packet: forged})
		}
		ring, err := pgp.ParseCertificates(octets(t, slices.Insert(list, at+1, junk...)), policy.Limits{})
		if err != nil {
			t.Fatal(err)
		}
		return ring
	}
	// More than the checks spent on one key.
	const n = 8192 + 33
	ring := stuffed(binaryKey(t, alice), n)

	r, err := openpgp.Open(signed, openpgp.WithCertificates(ring...))
	if err != nil {
		t.Fatal(err)
	}
	err = r.Verify()
	if r.Layers[0].Status != openpgp.StatusLimitExceeded || !errors.Is(err, onecrypto.ErrLimit) || errors.Is(err, openpgp.ErrSignature) || r.Content != nil {
		t.Error("open:", r.Layers[0].Status, err)
	}
	to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(ring), []string{"alice@example.org"}, time.Time{}, nil)
	if !errors.Is(err, onecrypto.ErrLimit) || len(to) != 0 || len(missing) != 0 {
		t.Error("resolve:", len(to), missing, err)
	}
	if _, err := openpgp.Encrypt(parse(t, plain("a@example.org", "Hi.\r\n")), ring); !errors.Is(err, onecrypto.ErrLimit) {
		t.Error("encrypt:", err)
	}

	secret, err := alice.ArmoredSecret()
	if err != nil {
		t.Fatal(err)
	}
	a, err := packet.DecodeArmor(secret, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openpgp.Sign(parse(t, plain("alice@example.org", "Hi.\r\n")), []pgp.Signer{{Certificate: stuffed(a.Data, n)[0]}}); !errors.Is(err, onecrypto.ErrLimit) {
		t.Error("sign:", err)
	}
}
