package sasl_test

import (
	"fmt"

	"recursiveai.org/go/onemail/sasl"
)

func ExampleSelect() {
	mechanisms, err := sasl.Select(
		[]string{"LOGIN", "PLAIN"},
		sasl.Credentials{Username: "alice", Password: "secret"},
		sasl.Target{Service: "smtp", Host: "mail.example.com", Port: 587, AllowInsecure: true},
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	first, err := mechanisms[0].Start()
	fmt.Printf("%s %q %v\n", mechanisms[0].Info().Name, first, err)
	// Output: PLAIN "\x00alice\x00secret" <nil>
}

func ExampleSCRAMSHA256() {
	// The nonce is fixed here only to make the output repeatable.
	m := sasl.SCRAMSHA256("", "user", "pencil", sasl.WithNonce("rOprNGfwEbeRWgbNEkqO"))
	first, err := m.Start()
	fmt.Printf("%s %s %v\n", m.Info().Name, first, err)
	// Output: SCRAM-SHA-256 n,,n=user,r=rOprNGfwEbeRWgbNEkqO <nil>
}
