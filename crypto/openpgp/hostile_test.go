package openpgp_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/item"
)

// Of many version 6 signatures only some are checked. The others are said to
// be unchecked and the message does not pass.
func TestUncheckedSignatures(t *testing.T) {
	var signers []pgp.Signer
	var certs []*pgp.Certificate
	for range 18 {
		c, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: []string{"Alice <alice@example.org>"}, Version: 6})
		if err != nil {
			t.Fatal(err)
		}
		signers, certs = append(signers, pgp.Signer{Certificate: c}), append(certs, c)
	}
	m, err := openpgp.Sign(parse(t, plain("alice@example.org", "Pay.\r\n")), signers)
	if err != nil {
		t.Fatal(err)
	}
	r, err := openpgp.Open(reread(t, m), openpgp.WithCertificates(certs...))
	if err != nil {
		t.Fatal(err)
	}
	valid, unchecked := 0, 0
	for _, s := range r.Signers {
		if s.Valid() {
			valid++
		}
		if s.Unchecked() {
			unchecked++
		}
	}
	if len(r.Signers) != 18 || valid != 16 || unchecked != 2 {
		t.Fatalf("%d signers, %d valid, %d unchecked", len(r.Signers), valid, unchecked)
	}
	if r.Layers[0].Status != openpgp.StatusLimitExceeded || r.Verify() == nil || r.Content != nil {
		t.Error(r.Layers[0].Status, r.Verify())
	}
	if h := openpgp.StatusHTML(r); !strings.Contains(h, "was not checked") || !strings.Contains(h, `data-level="warning"`) {
		t.Error(h)
	}
}

// A post-quantum key that cannot be used does not give way to the classical
// one unless the caller says so.
func TestClassicalOnly(t *testing.T) {
	bob := newKey(t, "Bob <bob@example.org>")
	if _, err := bob.AddSubkey(pgp.MLKEM768X25519, pgp.UsageEncryptStorage|pgp.UsageEncryptCommunications, nil); err != nil {
		t.Fatal(err)
	}
	p := policy.Standard()
	p.Rules = map[policy.Algorithm]policy.Rule{}
	for a, r := range policy.Standard().Rules {
		p.Rules[a] = r
	}
	p.Rules[policy.MLKEM768] = policy.Rule{Existing: policy.Accepted, Reason: "refused here"}
	m := parse(t, plain("alice@example.org", "Pay.\r\n"))
	to := pgp.Keyring{bob}
	if _, err := openpgp.Encrypt(m, to, openpgp.WithWritePolicy(p)); !errors.Is(err, onecrypto.ErrPolicy) {
		t.Fatal(err)
	}
	if _, err := openpgp.Encrypt(m, to, openpgp.WithWritePolicy(p), openpgp.WithClassicalOnly(bob)); err != nil {
		t.Fatal(err)
	}
}

func TestUntrustedCertificateSize(t *testing.T) {
	bob := newKey(t, "Bob <bob@example.org>")
	public, err := bob.Public()
	if err != nil {
		t.Fatal(err)
	}
	key, err := public.Armored()
	if err != nil {
		t.Fatal(err)
	}
	// Text around a key block is allowed, so the padding changes only the size.
	big := append([]byte(strings.Repeat("padding\n", 13<<10)), key...)
	if _, err := openpgp.ParseUntrustedCertificates(big, openpgp.Limits{}); !errors.Is(err, onecrypto.ErrLimit) {
		t.Error(err)
	}
	if c, err := openpgp.ParseUntrustedCertificates(big, openpgp.Limits{MaxCertificateBytes: -1}); err != nil || len(c) != 1 {
		t.Error(len(c), err)
	}
	message := parse(t, "Content-Type: application/pgp-keys\r\n\r\n"+string(big))
	for limit, want := range map[int]int{0: 0, 200 << 10: 1} {
		r, err := openpgp.Open(message, openpgp.WithLimits(openpgp.Limits{MaxCertificateBytes: limit}))
		if err != nil {
			t.Fatal(err)
		}
		reported := slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == openpgp.DefectAttachmentLimit })
		if len(r.Keys) != want || reported != (want == 0) {
			t.Error(limit, len(r.Keys), reported)
		}
	}
}
