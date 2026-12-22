package dkim_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"time"

	"recursiveai.org/go/onemail/dkim"
	"recursiveai.org/go/onemail/eml"
)

const message = "From: alice@example.com\r\nTo: bob@example.net\r\nSubject: Lunch\r\n\r\nSee you at noon.\r\n"

func clock() time.Time { return time.Unix(1_700_000_000, 0) }

// keys returns a signing key and a resolver that publishes it.
func keys() (ed25519.PrivateKey, *dkim.Table) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	record, err := dkim.NewKeyRecord(key.Public())
	if err != nil {
		panic(err)
	}
	table := dkim.NewTable()
	table.Add("sel._domainkey.example.com", record.String())
	return key, table
}

// Sign a message and verify it. Outside tests, leave out WithResolver to use
// the system's name servers.
func ExampleVerify() {
	key, table := keys()
	signer, err := dkim.NewSigner("example.com", "sel", key, dkim.WithSigningClock(clock))
	if err != nil {
		panic(err)
	}
	signed, err := signer.Sign([]byte(message))
	if err != nil {
		panic(err)
	}
	results, err := dkim.Verify(context.Background(), signed, dkim.WithResolver(table), dkim.WithClock(clock))
	if err != nil {
		panic(err)
	}
	for _, r := range results {
		fmt.Println(r.Status, r.Domain, r.Alignment("alice@example.com"))
	}
	field, err := eml.AuthenticationResults{AuthServID: "mx.example.net", Results: dkim.AuthResults(results)}.Format()
	if err != nil {
		panic(err)
	}
	fmt.Println(field[:42])
	// Output:
	// pass example.com exact
	// mx.example.net; dkim=pass header.d=example
}

func ExampleSealer_Seal() {
	key, table := keys()
	sealer, err := dkim.NewSealer("example.com", "sel", key, dkim.WithSigningClock(clock))
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	sealed, err := sealer.Seal(ctx, []byte(message), "mx.example.com; spf=pass", "", dkim.WithResolver(table))
	if err != nil {
		panic(err)
	}
	chain, err := dkim.VerifyARC(ctx, sealed.Message, dkim.WithResolver(table))
	if err != nil {
		panic(err)
	}
	fmt.Println(sealed.Instance, sealed.ChainStatus, chain)
	// Output: 1 none arc=pass header.d=example.com
}

func ExampleNewDNSClient() {
	client := dkim.NewDNSClient(dkim.WithServers("192.0.2.53"), dkim.WithTimeout(time.Second))
	cache := dkim.NewCache(client)
	fmt.Println(client.Servers(), cache.Len())
	// Output: [192.0.2.53:53] 0
}

func ExampleParseKeyRecord() {
	record, err := dkim.ParseKeyRecord("v=DKIM1; k=ed25519; t=y; p=11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo=")
	fmt.Println(record.Type, record.Bits, record.Testing, err)
	// Output: ed25519 256 true <nil>
}
