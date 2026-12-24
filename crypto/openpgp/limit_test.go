package openpgp_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

func limitFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/limit/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func limitKeys(t *testing.T, name string) pgp.Keyring {
	t.Helper()
	ring, err := pgp.ParseCertificates(limitFile(t, name), policy.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return ring
}

func signedMIME(t *testing.T, signature string) string {
	return "From: g <g@example.org>\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=b\r\n\r\n--b\r\n" +
		string(limitFile(t, "content.txt")) + "\r\n--b\r\nContent-Type: application/pgp-signature\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		encode(limitFile(t, signature)) + "\r\n--b--\r\n"
}

func TestSignerOverLimit(t *testing.T) {
	hostile := limitKeys(t, "verify-cert.pgp")
	certs := append(limitKeys(t, "good-cert.pgp"), hostile...)
	encrypted := "Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--b\r\nContent-Type: application/octet-stream\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + encode(limitFile(t, "signed-encrypted.pgp")) + "\r\n--b--\r\n"
	for name, tc := range map[string]struct {
		message string
		signers int
	}{
		"signed":          {signedMIME(t, "detached.sig"), 1},
		"two signers":     {signedMIME(t, "two-signers.sig"), 2},
		"encrypted, then": {encrypted, 1},
	} {
		r, err := openpgp.Open(parse(t, tc.message), openpgp.WithCertificates(certs...),
			openpgp.WithSecretKeys(limitKeys(t, "recipient-secret.pgp"), nil))
		if err != nil {
			t.Fatal(err)
		}
		l := r.Layers[0]
		if l.Status != openpgp.StatusLimitExceeded || !errors.Is(l.Err, onecrypto.ErrLimit) || r.Content != nil || r.Unverified == nil {
			t.Fatal(name, l.Status, l.Err)
		}
		err = r.Verify()
		if !errors.Is(err, onecrypto.ErrLimit) || !errors.Is(err, openpgp.ErrNotOpened) || errors.Is(err, openpgp.ErrSignature) {
			t.Error(name, err)
		}
		unchecked, valid := 0, 0
		for _, s := range r.Signers {
			switch {
			case s.Unchecked():
				unchecked++
			case s.Valid():
				valid++
			}
		}
		if unchecked != 1 || valid != tc.signers-1 {
			t.Error(name, "unchecked", unchecked, "valid", valid)
		}
		if block := openpgp.StatusHTML(r); !strings.Contains(block, "was not checked") || strings.Contains(block, "does not hold") {
			t.Error(name, block)
		}
	}
}

// A key that cannot be judged is neither missing nor replaced by an older one.
func TestRecipientOverLimit(t *testing.T) {
	for _, name := range []string{"choose-cert.pgp", "choose-fallback-cert.pgp"} {
		ring := limitKeys(t, name)
		to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(ring), []string{"choose@example.org"}, time.Time{}, nil)
		if !errors.Is(err, onecrypto.ErrLimit) || len(to) != 0 || len(missing) != 0 {
			t.Error(name, len(to), missing, err)
		}
		if _, err := openpgp.Encrypt(parse(t, plain("a@example.org", "Hi.\r\n")), ring); !errors.Is(err, onecrypto.ErrLimit) {
			t.Error(name, err)
		}
	}
}

// An old copy of a key beside the revoked one does not hide the revocation.
func TestOldCopyDoesNotHideRevocation(t *testing.T) {
	alice := newKey(t, "Alice <alice@example.org>")
	old, err := alice.WithoutSecrets()
	if err != nil {
		t.Fatal(err)
	}
	signed, err := openpgp.Sign(parse(t, plain("alice@example.org", "Pay.\r\n")), []pgp.Signer{{Certificate: alice}})
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.Revoke(alice.Primary, pgp.RevocationReason{Code: 2}, nil); err != nil {
		t.Fatal(err)
	}
	revoked, err := alice.WithoutSecrets()
	if err != nil {
		t.Fatal(err)
	}
	for name, ring := range map[string]pgp.Keyring{"old first": {old, revoked}, "revoked first": {revoked, old}} {
		to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(ring), []string{"alice@example.org"}, time.Time{}, nil)
		if err != nil || len(to) != 0 || len(missing) != 1 {
			t.Error(name, len(to), missing, err)
		}
		if _, err := openpgp.Encrypt(parse(t, plain("a@example.org", "Hi.\r\n")), ring); err == nil {
			t.Error(name, "encrypted to a revoked key")
		}
		r, err := openpgp.Open(signed, openpgp.WithCertificates(ring...))
		if err != nil {
			t.Fatal(err)
		}
		if r.Authenticated() || r.Verify() == nil {
			t.Error(name, "a signature of a revoked key holds")
		}
	}
}

func TestAutocryptKeyDataLimit(t *testing.T) {
	m := parse(t, "From: a@example.org\r\nAutocrypt: addr=a@example.org; keydata="+strings.Repeat("AAAA", 40<<10)+"\r\n\r\nHi.\r\n")
	a := openpgp.ReadAutocrypt(m)
	if len(a.Headers) != 1 || !errors.Is(a.Headers[0].Err, onecrypto.ErrLimit) {
		t.Fatal(a.Headers)
	}
	if got := openpgp.AutocryptMessage(m, time.Now(), false); len(got.Headers) != 0 {
		t.Error("an oversized header is passed on")
	}
}

// compressed is an inline message whose text is one line, repeated to size
// bytes and compressed.
func compressed(t *testing.T, size int) string {
	t.Helper()
	frame := func(tag byte, body []byte) []byte {
		n := len(body)
		return append([]byte{0xC0 | tag, 0xFF, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}
	line := "0123456789 0123456789 0123456789\r\n"
	literal := frame(11, append([]byte{'b', 0, 0, 0, 0, 0}, strings.Repeat(line, size/len(line))...))
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write(literal)
	w.Close()
	var armored bytes.Buffer
	a, err := packet.NewArmorWriter(&armored, "PGP MESSAGE", nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Write(frame(8, append([]byte{2}, z.Bytes()...)))
	a.Close()
	return plain("a@example.org", armored.String())
}

func TestExpansionLimit(t *testing.T) {
	open := func(size int, l openpgp.Limits) *openpgp.Layer {
		r, err := openpgp.Open(parse(t, compressed(t, size)), openpgp.WithLimits(l))
		if err != nil {
			t.Fatal(err)
		}
		if r.Layers[0].Status != openpgp.StatusLimitExceeded {
			if r.Content == nil && r.Unverified == nil {
				t.Fatal("no content", r.Layers[0].Status)
			}
			if m := r.Message(); m == nil || size > 1<<20 && written(t, m) < size {
				t.Fatal("the content is not shown whole")
			}
		}
		return r.Layers[0]
	}
	// Short mail is not cut, however well it compresses.
	if l := open(8<<20, openpgp.Limits{}); l.Status == openpgp.StatusLimitExceeded {
		t.Error(l.Status, l.Err)
	}
	if l := open(48<<20, openpgp.Limits{}); l.Status != openpgp.StatusLimitExceeded || !errors.Is(l.Err, onecrypto.ErrLimit) {
		t.Error(l.Status, l.Err)
	}
	if l := open(48<<20, openpgp.Limits{MaxDecompressionRatio: -1}); l.Status == openpgp.StatusLimitExceeded {
		t.Error(l.Status, l.Err)
	}
}

func encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func written(t *testing.T, m *eml.Message) int {
	t.Helper()
	var b bytes.Buffer
	if _, err := m.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Len()
}
