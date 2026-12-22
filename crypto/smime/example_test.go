package smime_test

import (
	"crypto/x509"
	"fmt"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
	"recursiveai.org/go/onemail/eml"
)

func Example() {
	// A test authority with certificates for two people.
	alice, bob, root := pki().alice, pki().bob, pki().ca.cert

	m, _ := eml.Parse([]byte("From: alice@example.org\r\nSubject: Lunch\r\n\r\nNoon?\r\n"))
	signed, err := smime.Sign(m, []cms.Signer{{Certificate: alice.cert, Key: alice.key}})
	if err != nil {
		fmt.Println(err)
		return
	}
	// Alice is a recipient too, so that her copy stays readable.
	sealed, err := smime.Encrypt(signed, []*x509.Certificate{bob.cert, alice.cert})
	if err != nil {
		fmt.Println(err)
		return
	}

	r, err := smime.Open(sealed,
		smime.WithRoots(root),
		smime.WithDecryptionKeys(cms.RecipientKey{Certificate: bob.cert, Key: bob.key}))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, l := range r.Layers {
		fmt.Println(l.Kind, l.Status)
	}
	if err := r.Verify(); err != nil {
		fmt.Println(err)
		return
	}
	body, _ := r.Content.TextBody()
	text, _ := body.Text()
	fmt.Printf("%q from %v\n", text, r.Signers[0].Addresses)
	// Output:
	// enveloped decrypted
	// signed-detached valid
	// "Noon?\r\n" from [alice@example.org]
}
