package openpgp_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

// RFC 3156 section 5: the second part of a signed message holds the signature.
// Another kind of block in it would pass for something that was checked.
func TestSignaturePartHoldsOnlySignatures(t *testing.T) {
	p := cast(t)
	signed := text(t, sign(t, p.alice, parse(t, plain("alice@example.org", "x\r\n"))))
	start := strings.Index(signed, "-----BEGIN PGP SIGNATURE-----")
	const last = "-----END PGP SIGNATURE-----"
	end := strings.Index(signed, last) + len(last)
	if start < 0 || end < start {
		t.Fatal(signed)
	}
	block := signed[start:end]
	public, err := p.mallory.Armored()
	if err != nil {
		t.Fatal(err)
	}
	key := strings.ReplaceAll(strings.TrimSpace(string(public)), "\n", "\r\n")
	var message bytes.Buffer
	w, err := packet.NewArmorWriter(&message, packet.ArmorMessage, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(dearmor(t, block)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		part  string
		holds bool
	}{
		"as signed":       {block, true},
		"text around it":  {"a note\r\n" + block + "\r\nanother", true},
		"a key after it":  {block + "\r\n" + key, true},
		"a key before it": {key + "\r\n" + block, false},
		"two blocks":      {block + "\r\n" + block, true},
		// RFC 9580 section 6.2: a header line starts its line, so this is text.
		"an indented second":       {block + "\r\n  " + block, true},
		"not a key in a key block": {block + "\r\n" + armorAs(t, packet.ArmorPublicKey, dearmor(t, block)), false},
		"message armor":            {strings.TrimSpace(message.String()), false},
		"key packets inside":       {armorSignature(t, append(dearmor(t, block), dearmor(t, string(public))...)), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := p.open(t, parse(t, signed[:start]+c.part+signed[end:]))
			if c.holds {
				if err := r.Verify(); err != nil {
					t.Fatal(err)
				}
				return
			}
			l := r.Layers[0]
			if !errors.Is(r.Verify(), openpgp.ErrNotOpened) || r.Authenticated() || !r.IsOpenPGP() ||
				l.Status != openpgp.StatusMalformed || len(r.Signers) != 0 {
				t.Errorf("Verify %v, status %s, %d signers", r.Verify(), l.Status, len(r.Signers))
			}
			if s := openpgp.StatusHTML(r); !strings.Contains(s, "the signature could not be read") || strings.Contains(s, `"ok"`) {
				t.Error(s)
			}
		})
	}
}

func armorSignature(t testing.TB, data []byte) string {
	t.Helper()
	return armorAs(t, packet.ArmorSignature, data)
}

func armorAs(t testing.TB, label string, data []byte) string {
	t.Helper()
	var b bytes.Buffer
	w, err := packet.NewArmorWriter(&b, label, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(b.String())
}

// Several signatures mean the same in one armored block or in several (RFC 9580
// section 10.4), and one that fails is never hidden by one that holds.
func TestSignatureBlocks(t *testing.T) {
	p := cast(t)
	signed := func(by *pgp.Certificate, body string) (string, string) {
		s := text(t, sign(t, by, parse(t, plain("alice@example.org", body))))
		const last = "-----END PGP SIGNATURE-----"
		return s, s[strings.Index(s, "-----BEGIN PGP SIGNATURE-----") : strings.Index(s, last)+len(last)]
	}
	message, good := signed(p.alice, "x\r\n")
	_, other := signed(p.mallory, "x\r\n")
	_, bad := signed(p.mallory, "other\r\n")
	both := func(a, b string) []string {
		return []string{a + "\r\n" + b, armorSignature(t, append(dearmor(t, a), dearmor(t, b)...))}
	}
	open := func(part string, opts ...openpgp.OpenOption) *openpgp.Result {
		return p.open(t, parse(t, strings.Replace(message, good, part, 1)), opts...)
	}

	for _, part := range both(good, other) {
		if r := open(part); r.Verify() != nil || !r.Authenticated() || len(r.Signers) != 2 {
			t.Errorf("two good: %v, %d signers", r.Verify(), len(r.Signers))
		}
	}
	for _, part := range append(both(good, bad), both(bad, good)...) {
		r := open(part)
		if !errors.Is(r.Verify(), openpgp.ErrSignature) || r.Authenticated() || len(r.Signers) != 2 {
			t.Errorf("one bad: %v, %d signers", r.Verify(), len(r.Signers))
		}
		s := openpgp.StatusHTML(r)
		if !strings.Contains(s, "Not verified: signature invalid.") || !strings.Contains(s, "does not hold") ||
			strings.Contains(s, "not supplied") || strings.Contains(s, `"ok"`) {
			t.Error(s)
		}
	}
	for name, second := range map[string]string{
		"cut off": other[:len(other)-60],
		"empty":   "-----BEGIN PGP SIGNATURE-----\r\n\r\n-----END PGP SIGNATURE-----",
	} {
		r := open(good + "\r\n" + second)
		if !errors.Is(r.Verify(), openpgp.ErrNotOpened) || r.Authenticated() || r.Layers[0].Status != openpgp.StatusMalformed {
			t.Errorf("%s: %v, %s", name, r.Verify(), r.Layers[0].Status)
		}
	}
	// The limit is for each block, the later ones too.
	limits := openpgp.WithLimits(openpgp.Limits{MaxArmoredBytes: int64(len(dearmor(t, good))) + 8})
	if r := open(both(good, other)[0], limits); r.Verify() != nil {
		t.Errorf("within the limit: %v", r.Verify())
	}
	if r := open(good+"\r\n"+both(good, other)[1], limits); r.Layers[0].Status != openpgp.StatusLimitExceeded {
		t.Errorf("over the limit: %s", r.Layers[0].Status)
	}
}

// A public key that comes with a signature (RFC 9580 section 10.4 puts only
// signatures there) is passed over: it proves nothing about who signed.
func TestKeyBesideSignature(t *testing.T) {
	p := cast(t)
	stranger := newKey(t, "Alice <alice@example.org>")
	withKey := func(by *pgp.Certificate) (*eml.Message, string) {
		s := text(t, sign(t, by, parse(t, plain("alice@example.org", "x\r\n"))))
		public, err := by.Armored()
		if err != nil {
			t.Fatal(err)
		}
		key := strings.ReplaceAll(strings.TrimSpace(string(public)), "\n", "\r\n")
		const last = "-----END PGP SIGNATURE-----"
		return parse(t, strings.Replace(s, last, last+"\r\n"+key, 1)), key
	}
	const note = "A public key came along with the signature and was not used."

	m, _ := withKey(p.alice)
	r := p.open(t, m)
	if s := openpgp.StatusHTML(r); r.Verify() != nil || !r.Authenticated() || !strings.Contains(s, `"ok"`) || !strings.Contains(s, note) {
		t.Errorf("known signer: %v %s", r.Verify(), s)
	}

	m, key := withKey(stranger)
	r = p.open(t, m)
	s := openpgp.StatusHTML(r)
	if r.Verify() == nil || r.Authenticated() || len(r.Signers) != 1 || r.Signers[0].Certificate != nil ||
		r.Signers[0].Status != pgp.StatusNoKey || r.Layers[0].Status != openpgp.StatusSignerUnknown {
		t.Errorf("stranger: %v, %d signers, %s", r.Verify(), len(r.Signers), r.Layers[0].Status)
	}
	if !strings.Contains(s, "which you have not supplied") || !strings.Contains(s, note) || strings.Contains(s, `"ok"`) {
		t.Error(s)
	}

	// The limit on armored data is for the key block too.
	limits := openpgp.WithLimits(openpgp.Limits{MaxArmoredBytes: int64(len(dearmor(t, key))) - 1})
	if r := p.open(t, m, limits); r.Layers[0].Status != openpgp.StatusLimitExceeded {
		t.Errorf("over the limit: %s", r.Layers[0].Status)
	}
}
