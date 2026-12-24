package openpgp_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onemail/crypto/openpgp"
)

// RFC 3156 section 5: the second part of a signed message holds the signature.
// Anything else in it would pass for something that was checked.
func TestSignaturePartHoldsOneSignature(t *testing.T) {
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
		"as signed":          {block, true},
		"text around it":     {"a note\r\n" + block + "\r\nanother", true},
		"a key after it":     {block + "\r\n" + key, false},
		"a key before it":    {key + "\r\n" + block, false},
		"two blocks":         {block + "\r\n" + block, false},
		"an indented second": {block + "\r\n  " + block, false},
		"message armor":      {strings.TrimSpace(message.String()), false},
		"key packets inside": {armorSignature(t, append(dearmor(t, block), dearmor(t, string(public))...)), false},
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
	var b bytes.Buffer
	w, err := packet.NewArmorWriter(&b, packet.ArmorSignature, nil)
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
