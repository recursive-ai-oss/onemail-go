package openpgp_test

import (
	"strings"
	"testing"
	"time"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

func FuzzOpen(f *testing.F) {
	p := cast(f)
	draft := parse(f, plain("alice@example.org", "hello\r\n"))
	signed := sign(f, p.alice, draft)
	f.Add([]byte(text(f, signed)))
	f.Add([]byte(text(f, encrypt(f, signed, pgp.Keyring{p.bob}))))
	f.Add([]byte(plain("alice@example.org", clearsign(f, p.alice, "- dash\ntext\n"))))
	f.Add([]byte(plain("alice@example.org", "> "+strings.ReplaceAll(armoredTo(f, p.bob, "x"), "\n", "\n> "))))
	f.Add([]byte("Content-Type: application/octet-stream; name=a.asc\r\n\r\n-----BEGIN PGP PUBLIC KEY BLOCK-----\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := eml.Parse(data)
		if err != nil {
			return
		}
		opts := []openpgp.OpenOption{openpgp.WithCertificates(p.alice), openpgp.WithSecretKeys(pgp.Keyring{p.bob}, nil),
			openpgp.WithLimits(openpgp.Limits{MaxContentBytes: 1 << 20})}
		r, err := openpgp.Open(m, opts...)
		if err != nil {
			return
		}
		openpgp.StatusHTML(r)
		if r.Verify() == nil && (r.Content == nil || !r.Authenticated()) {
			t.Error("verified without authenticated content")
		}
		if r.HeadersProtected() && !r.Authenticated() {
			t.Error("headers protected without authentication")
		}
		if r.IsOpenPGP() && r.Message() == nil {
			t.Error("nothing to show")
		}
		for _, a := range r.Attachments {
			if _, err := openpgp.OpenAttachment(a.Entity, opts...); err != nil {
				t.Skip()
			}
		}
		openpgp.ReadAutocrypt(m)
	})
}

func FuzzAutocrypt(f *testing.F) {
	alice := newKey(f, "<alice@example.org>")
	field, err := (pgp.AutocryptHeader{Address: "alice@example.org", Certificate: alice}).Format(time.Time{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte("From: alice@example.org\r\n" + strings.TrimRight(field, "\r\n") + "\r\n\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := eml.Parse(data)
		if err != nil {
			return
		}
		if a := openpgp.ReadAutocrypt(m); a.Selected != nil && (a.From == "" || a.Selected.Certificate == nil) {
			t.Error("a selected header without a sender or key")
		}
		openpgp.AutocryptMessage(m, time.Time{}, false)
	})
}

func FuzzSign(f *testing.F) {
	alice := newKey(f, "<alice@example.org>")
	f.Add([]byte(plain("alice@example.org", "From x  \r\n\xc3\xa9\n")))
	f.Add([]byte("Content-Type: multipart/mixed; boundary=b\r\nSubject: s\r\n \r\n\r\n--b\r\nContent-Type: message/rfc822\r\n\r\nX: y \r\n\r\nz \r\n--b--\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := eml.Parse(data)
		if err != nil || len(data) > 1<<16 {
			return
		}
		out, err := openpgp.Sign(m, []pgp.Signer{{Certificate: alice}})
		if err != nil {
			return
		}
		r, err := openpgp.Open(reread(t, out), openpgp.WithCertificates(alice))
		if err != nil || len(r.Layers) == 0 || !r.Layers[0].OK() {
			t.Errorf("what was signed does not verify: %v", err)
		}
	})
}
