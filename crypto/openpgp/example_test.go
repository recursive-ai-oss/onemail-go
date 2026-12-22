package openpgp_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

func Example() {
	alice, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: []string{"Alice <alice@example.org>"}})
	if err != nil {
		log.Fatal(err)
	}
	bob, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: []string{"Bob <bob@example.org>"}})
	if err != nil {
		log.Fatal(err)
	}
	draft, err := eml.Parse([]byte("From: alice@example.org\r\nTo: bob@example.org\r\nSubject: Plans\r\n\r\nTuesday.\r\n"))
	if err != nil {
		log.Fatal(err)
	}

	sealed, err := openpgp.Encrypt(draft, pgp.Keyring{bob, alice},
		openpgp.WithSigners(pgp.Signer{Certificate: alice}))
	if err != nil {
		log.Fatal(err)
	}

	r, err := openpgp.Open(sealed, openpgp.WithSecretKeys(pgp.Keyring{bob}, nil), openpgp.WithCertificates(alice))
	if err != nil {
		log.Fatal(err)
	}
	// Message is what to show; it is never nil for an OpenPGP message.
	subject, _ := r.Message().Subject()
	fmt.Println(subject, r.Encrypted(), r.Verify())
	// Output: Plans true <nil>
}

func ExampleSign() {
	alice, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: []string{"<alice@example.org>"}})
	if err != nil {
		log.Fatal(err)
	}
	draft, err := eml.Parse([]byte("From: alice@example.org\r\nSubject: Plans\r\n\r\nTuesday.\r\n"))
	if err != nil {
		log.Fatal(err)
	}
	// The subject is signed too.
	signed, err := openpgp.Sign(draft, []pgp.Signer{{Certificate: alice}},
		openpgp.WithProtectedHeaders(openpgp.HeadersToProtect(draft)...))
	if err != nil {
		log.Fatal(err)
	}
	r, err := openpgp.Open(signed, openpgp.WithCertificates(alice))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Verify(), r.HeadersProtected())
	// Output: <nil> true
}

func ExampleResolveRecipients() {
	bob, err := pgp.Generate(&pgp.GenerateOptions{UserIDs: []string{"<bob@example.org>"}})
	if err != nil {
		log.Fatal(err)
	}
	to, missing, err := openpgp.ResolveRecipients(context.Background(), openpgp.Keys(pgp.Keyring{bob}),
		[]string{"bob@example.org", "carol@example.org"}, time.Time{}, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(to), missing)
	// Output: 1 [carol@example.org]
}

func ExampleParseUntrustedCertificates() {
	// What a stranger sent is refused by size before it is read.
	answer := make([]byte, 200<<10)
	_, err := openpgp.ParseUntrustedCertificates(answer, openpgp.Limits{})
	fmt.Println(errors.Is(err, onecrypto.ErrLimit))
	// Output: true
}
