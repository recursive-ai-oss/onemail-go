package krb5_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/sasl/krb5"
	"recursiveai.org/go/onemail/smtp"
)

func ExampleNewWithPassword() {
	config, err := krb5.ParseConfig([]byte(`
[libdefaults]
 default_realm = EXAMPLE.COM
[realms]
 EXAMPLE.COM = {
  kdc = kdc.example.com
 }
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	client, err := krb5.NewWithPassword("alice", "secret", krb5.WithConfig(config))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The client is a source of security contexts for sasl, and so for the
	// protocol clients. Nothing is sent until one signs in.
	credentials := sasl.Credentials{GSS: client}
	fmt.Println(client.Principal(), credentials.GSS != nil)
	// Output: alice@EXAMPLE.COM true
}

// After kinit, or signing in to a machine in a Kerberos realm, this is all it
// takes to sign in to a mail server.
func ExampleNewFromDefaultCache() {
	// For this example only: make sure nobody is signed in.
	defer os.Setenv("KRB5CCNAME", os.Getenv("KRB5CCNAME"))
	os.Setenv("KRB5CCNAME", "FILE:no-such-cache")

	kerberos, err := krb5.NewFromDefaultCache(krb5.WithResolver(net.DefaultResolver))
	if errors.Is(err, krb5.ErrNoCredential) {
		fmt.Println("not signed in: run kinit")
		return
	} else if err != nil {
		fmt.Println(err)
		return
	}
	client, err := smtp.Connect(context.Background(), "mail.example.com",
		smtp.WithCredentials(sasl.Credentials{GSS: kerberos}))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer client.Close()
	// Output: not signed in: run kinit
}

func ExampleParsePrincipal() {
	p, err := krb5.ParsePrincipal("smtp/mail.example.com@EXAMPLE.COM")
	fmt.Printf("%q %s %v\n", p.Components, p.Realm, err)
	// Output: ["smtp" "mail.example.com"] EXAMPLE.COM <nil>
}

func ExampleStringToKey() {
	// The first test vector of RFC 3962.
	key, err := krb5.StringToKey(krb5.AES128SHA1, "password", "ATHENA.MIT.EDUraeburn", 1)
	fmt.Printf("%x %v\n", key.Value, err)
	// Output: 42263c6e89f4fc28b8df68ee09799f15 <nil>
}

func ExampleLoadCCache() {
	// The cache a sign-in tool filled; the path is the caller's to choose.
	cache, err := krb5.LoadCCache("no-such-cache")
	if err != nil {
		fmt.Println("no cache")
		return
	}
	client, err := krb5.NewFromCCache(cache)
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := client.Ticket(context.Background(), krb5.Principal{Components: []string{"imap", "mail.example.com"}}); err != nil {
		fmt.Println(err)
	}
	// Output: no cache
}

func ExampleKey_Encrypt() {
	key, _ := krb5.StringToKey(krb5.AES256SHA384, "password", "EXAMPLE.COMalice", 0)
	sealed, _ := key.Encrypt(1024, []byte("hello"))
	plain, err := key.Decrypt(1024, sealed)
	fmt.Printf("%s %v\n", plain, err)
	// Output: hello <nil>
}
