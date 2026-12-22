package openpgp_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"os"
	"testing"

	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onecrypto/openpgp/packet"
	"recursiveai.org/go/onecrypto/policy"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

// opened takes apart version 1 encrypted data (RFC 9580 section 5.13.1) of one
// recipient: the session key packet, the session key and the packets inside.
func opened(t *testing.T, content []byte, to *pgp.Certificate, signer *pgp.Certificate) (esk []byte, key pgp.SessionKey, inside []byte) {
	t.Helper()
	o := &pgp.EncryptOptions{Format: pgp.FormatSEIPD1, Compression: packet.Uncompressed,
		OnSessionKey: func(k pgp.SessionKey) { key = pgp.SessionKey{Cipher: k.Cipher, Key: bytes.Clone(k.Key)} }}
	if signer != nil {
		o.Signers = []pgp.Signer{{Certificate: signer}}
	}
	data, err := pgp.EncryptBytes(content, pgp.Keyring{to}, o)
	if err != nil {
		t.Fatal(err)
	}
	list, err := packet.Parse(data, policy.Limits{})
	if err != nil || len(list) != 2 {
		t.Fatal(len(list), err)
	}
	if esk, err = packet.Append(nil, list[0]); err != nil {
		t.Fatal(err)
	}
	plain := bytes.Clone(list[1].Packet.(*packet.Encrypted).Data)
	block, err := aes.NewCipher(key.Key)
	if err != nil {
		t.Fatal(err)
	}
	//lint:ignore SA1019 OpenPGP version 1 data is in CFB mode
	cipher.NewCFBDecrypter(block, make([]byte, aes.BlockSize)).XORKeyStream(plain, plain)
	return esk, key, plain[aes.BlockSize+2 : len(plain)-22]
}

// sealed encrypts packets as they are to the holder of a certificate.
func sealed(t *testing.T, inside []byte, to *pgp.Certificate) []byte {
	t.Helper()
	esk, key, _ := opened(t, []byte("x"), to, nil)
	block, err := aes.NewCipher(key.Key)
	if err != nil {
		t.Fatal(err)
	}
	plain := append(make([]byte, aes.BlockSize+2), inside...)
	plain = append(plain, 0xd3, 0x14)
	sum := sha1.Sum(plain)
	plain = append(plain, sum[:]...)
	//lint:ignore SA1019 OpenPGP version 1 data is in CFB mode
	cipher.NewCFBEncrypter(block, make([]byte, aes.BlockSize)).XORKeyStream(plain, plain)
	// A new-format integrity protected data packet with a five-octet length.
	out := binary.BigEndian.AppendUint32(append(esk, 0xd2, 0xff), uint32(1+len(plain)))
	return append(append(out, 1), plain...)
}

func pgpMIME(t *testing.T, data []byte) *eml.Message {
	t.Helper()
	var b bytes.Buffer
	w, err := packet.NewArmorWriter(&b, packet.ArmorMessage, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	w.Close()
	return parse(t, "From: alice@example.org\r\nMIME-Version: 1.0\r\nContent-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=e\r\n\r\n"+
		"--e\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--e\r\nContent-Type: application/octet-stream\r\n\r\n"+
		b.String()+"\r\n--e--\r\n")
}

// A signature that names Bob authenticates for Bob only, whether it is inside
// the OpenPGP message or a layer of its own in the decrypted content.
func TestForwardedSignature(t *testing.T) {
	p := cast(t)
	entity := []byte("Content-Type: text/plain\r\n\r\nPay the invoice.\r\n")
	_, _, onePass := opened(t, entity, p.bob, p.alice)

	// The same signature as a multipart/signed: it is the last packet.
	list, err := packet.Parse(onePass, policy.Limits{})
	if err != nil || list[len(list)-1].Packet.Tag() != packet.TagSignature {
		t.Fatal(err)
	}
	sig, err := packet.Append(nil, list[len(list)-1])
	if err != nil {
		t.Fatal(err)
	}
	var armored bytes.Buffer
	w, _ := packet.NewArmorWriter(&armored, packet.ArmorSignature, nil)
	w.Write(sig)
	w.Close()
	detached := "From: alice@example.org\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; micalg=pgp-sha512; boundary=s\r\n\r\n" +
		"--s\r\n" + string(entity) + "\r\n--s\r\nContent-Type: application/pgp-signature\r\n\r\n" + armored.String() + "\r\n--s--\r\n"

	for _, c := range []struct {
		name string
		to   func(to *pgp.Certificate) *eml.Message
	}{
		{"one message", func(to *pgp.Certificate) *eml.Message { return pgpMIME(t, sealed(t, onePass, to)) }},
		{"two layers", func(to *pgp.Certificate) *eml.Message {
			return encrypt(t, parse(t, detached), pgp.Keyring{to})
		}},
	} {
		for _, who := range []*pgp.Certificate{p.bob, p.mallory} {
			r, err := openpgp.Open(c.to(who), openpgp.WithCertificates(p.alice), openpgp.WithSecretKeys(pgp.Keyring{who}, nil))
			if err != nil {
				t.Fatal(err)
			}
			// Mallory decrypts it, and the signature is refused.
			var want error
			if who != p.bob {
				want = openpgp.ErrSignature
			}
			if got := r.Verify(); !errors.Is(got, want) || r.Authenticated() != (want == nil) {
				t.Errorf("%s, read by %s: authenticated %v, Verify %v", c.name, who.UserIDs[0].Email(), r.Authenticated(), got)
			}
		}
	}
	// Outside encryption nothing says whom it was for.
	if r := p.open(t, parse(t, detached)); r.Authenticated() {
		t.Error("a signature naming recipients verified in the clear")
	}
}

// named returns the recipients the signature inside a message names.
func named(t *testing.T, m *eml.Message, who *pgp.Certificate) (out [][]byte) {
	t.Helper()
	r, err := openpgp.Open(m, openpgp.WithSecretKeys(pgp.Keyring{who}, nil))
	if err != nil || len(r.Layers) != 1 || len(r.Layers[0].Signers) != 1 {
		t.Fatal(err)
	}
	for _, s := range r.Layers[0].Signers[0].Signature.Packet.Hashed {
		if s.Type == packet.SubIntendedRecipient {
			out = append(out, s.Data[1:])
		}
	}
	return out
}

func TestIntendedRecipients(t *testing.T) {
	p := cast(t)
	signed := openpgp.WithSigners(pgp.Signer{Certificate: p.alice})
	both := pgp.Keyring{p.bob, p.mallory}
	draft := parse(t, "From: alice@example.org\r\nTo: bob@example.org, mallory@example.org\r\n\r\nx\r\n")
	m := encrypt(t, draft, both, signed)
	for _, who := range both {
		r, err := openpgp.Open(m, openpgp.WithCertificates(p.alice), openpgp.WithSecretKeys(pgp.Keyring{who}, nil))
		if err != nil || r.Verify() != nil {
			t.Fatal(who.UserIDs[0].Email(), err, r.Verify())
		}
	}
	if n := len(named(t, m, p.bob)); n != 2 {
		t.Errorf("%d recipients named, want 2", n)
	}
	if n := len(named(t, encrypt(t, draft, both, signed, openpgp.WithoutIntendedRecipients()), p.bob)); n != 0 {
		t.Errorf("%d recipients named when turned off", n)
	}

	blind := parse(t, "From: alice@example.org\r\nTo: bob@example.org\r\nBcc: mallory@example.org\r\n\r\nx\r\n")
	m = encrypt(t, blind, both, signed)
	if n := len(named(t, m, p.bob)); n != 0 {
		t.Errorf("%d recipients named beside a hidden one", n)
	}
	r := p.open(t, m)
	if r.Verify() != nil || bytes.Contains([]byte(text(t, r.Message())), []byte("mallory")) {
		t.Error("Verify", r.Verify())
	}
}

// The testdata is a signature GnuPG made in 2016 with SHA-1, by a test key of
// that time, over the entity below.
func TestOldSHA1(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	certs, err := pgp.ParseCertificates([]byte(read("sha1-2016.pub.asc")), policy.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	m := parse(t, "From: oscar@example.org\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; micalg=pgp-sha1; boundary=s\r\n\r\n"+
		"--s\r\nContent-Type: text/plain; charset=us-ascii\r\n\r\nPlease pay invoice 1001 to account 12345.\r\n\r\n"+
		"--s\r\nContent-Type: application/pgp-signature\r\n\r\n"+read("sha1-2016.sig.asc")+"\r\n--s--\r\n")
	for _, c := range []struct {
		opts []openpgp.OpenOption
		want error
	}{
		{nil, openpgp.ErrSignature},
		{[]openpgp.OpenOption{openpgp.WithPolicy(policy.Permissive())}, nil},
	} {
		r, err := openpgp.Open(m, append(c.opts, openpgp.WithCertificates(certs...))...)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Verify(); !errors.Is(got, c.want) {
			t.Errorf("%d options: Verify = %v, want %v", len(c.opts), got, c.want)
		}
	}
}
