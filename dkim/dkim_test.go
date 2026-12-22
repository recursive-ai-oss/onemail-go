package dkim

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

var testSeed = bytes.Repeat([]byte{7}, ed25519.SeedSize)

func testKey() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(testSeed) }

func testClock() time.Time { return time.Unix(1_700_000_000, 0) }

func testTable(t testing.TB, key crypto.Signer, names ...string) *Table {
	k, err := NewKeyRecord(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	table := NewTable()
	for _, n := range names {
		table.Add(n, k.String())
	}
	return table
}

const testMessage = "From: Alice <alice@example.com>\r\nTo: bob@example.net\r\nSubject: Lunch\r\n\r\nSee  you at noon.\r\n\r\n\r\n"

func verifyOne(t *testing.T, msg []byte, table Resolver, opts ...Option) Result {
	t.Helper()
	r, err := Verify(context.Background(), msg, append([]Option{WithResolver(table), WithClock(testClock)}, opts...)...)
	if err != nil || len(r) != 1 {
		t.Fatalf("Verify: %v, %v", r, err)
	}
	return r[0]
}

func sign(t *testing.T, msg string, key crypto.Signer, opts ...SignOption) []byte {
	t.Helper()
	s, err := NewSigner("example.com", "sel", key, append([]SignOption{WithSigningClock(testClock)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := s.Sign([]byte(msg))
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// RFC 6376 section 3.4.5 gives these canonical forms.
func TestCanonicalizationExample(t *testing.T) {
	a, b := []byte("A: X\r\n"), []byte("B : Y\t\r\n\tZ  \r\n")
	body := []byte(" C \r\nD \t E\r\n\r\n\r\n")
	for _, c := range []struct {
		got  []byte
		want string
	}{
		{CanonicalHeader(a, Relaxed), "a:X\r\n"},
		{CanonicalHeader(b, Relaxed), "b:Y Z\r\n"},
		{CanonicalHeader(b, Simple), string(b)},
		{CanonicalBody(body, Relaxed), " C\r\nD E\r\n"},
		{CanonicalBody(body, Simple), " C \r\nD \t E\r\n"},
		{CanonicalBody(nil, Simple), "\r\n"},
		{CanonicalBody([]byte("\n \n"), Relaxed), ""},
		{CanonicalBody([]byte("a\n\nb"), Simple), "a\r\n\r\nb\r\n"},
	} {
		if string(c.got) != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestSignAndVerify(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	long := testMessage + strings.Repeat("x", 100_000) + "  y \r\n"
	for _, key := range []crypto.Signer{testKey(), rsaKey} {
		table := testTable(t, key, "sel._domainkey.example.com")
		for _, header := range []Canonicalization{Simple, Relaxed} {
			for _, body := range []Canonicalization{Simple, Relaxed} {
				for _, msg := range []string{testMessage, long, strings.ReplaceAll(testMessage, "\r\n", "\n"), "From: a@example.com"} {
					signed := sign(t, msg, key, WithCanonicalization(header, body), WithOverSigning())
					if r := verifyOne(t, signed, table); !r.Pass() {
						t.Errorf("%T %s/%s: %s %s", key, header, body, r.Reason, r.Detail)
					}
				}
			}
		}
	}
}

func TestWhatAPassCovers(t *testing.T) {
	table := testTable(t, testKey(), "sel._domainkey.example.com")
	limited := append(sign(t, testMessage, testKey(), WithBodyLength()), "appended\r\n"...)
	if r := verifyOne(t, limited, table); r.Reason != ReasonBodyLengthLimited {
		t.Errorf("appended content: %s", r.Reason)
	}
	if r := verifyOne(t, limited, table, AllowBodyLengthLimit()); !r.Pass() || !r.UnsignedContent {
		t.Errorf("appended content, allowed: %s", r.Reason)
	}
	added := append([]byte("From: mallory@example.org\r\n"), sign(t, testMessage, testKey())...)
	if r := verifyOne(t, added, table); r.Reason != ReasonUnsignedFromHeader {
		t.Errorf("added From: %s", r.Reason)
	}
	signed := sign(t, testMessage, testKey())
	for old, want := range map[string]Reason{"noon": ReasonBodyHashMismatch, "Lunch": ReasonSignatureMismatch} {
		if r := verifyOne(t, bytes.Replace(signed, []byte(old), []byte("other"), 1), table); r.Reason != want {
			t.Errorf("changed %s: %s", old, r.Reason)
		}
	}
	if r := verifyOne(t, signed, NewTable()); r.Status != StatusPermError || r.Reason != ReasonKeyNotFound {
		t.Errorf("no key: %s", r.Reason)
	}
}

func TestSigningRefusals(t *testing.T) {
	for _, c := range [][2]string{{"example.com\r\nBcc: x@example.net", "sel"}, {"example.com", "sel; l=0"}, {"", "sel"}} {
		if _, err := NewSigner(c[0], c[1], testKey()); err == nil {
			t.Errorf("NewSigner accepted %q", c)
		}
	}
	for _, o := range []SignOption{
		WithHeaders("From", "X; l=0"), WithHeaders("X\r\nY"), WithIdentity("a\r\n@example.com"),
		WithIdentity("a@example.net"), WithAlgorithm(RSASHA1),
	} {
		if _, err := NewSigner("example.com", "sel", testKey(), o); err == nil {
			t.Error("NewSigner accepted a bad option")
		}
	}
	der, _ := x509.MarshalPKIXPublicKey(testKey().Public())
	if _, err := ParsePrivateKey(append([]byte("-----BEGIN PUBLIC KEY-----\n"+base64.StdEncoding.EncodeToString(der)), "\n-----END PUBLIC KEY-----\n"...)); err == nil {
		t.Error("ParsePrivateKey accepted a public key")
	}
}

func TestLimits(t *testing.T) {
	table := testTable(t, testKey(), "sel._domainkey.example.com")
	signed := sign(t, testMessage, testKey())
	many := append([]byte(strings.Repeat("X: y\r\n", 10_000)), signed...)
	if r := verifyOne(t, many, table); r.Reason != ReasonTooManyHeaders {
		t.Errorf("header fields: %s", r.Reason)
	}
	field := signed[:bytes.Index(signed, []byte("From: "))]
	eleven := append(bytes.Repeat(field, 10), signed...)
	r, _ := Verify(context.Background(), eleven, WithResolver(table), WithClock(testClock))
	if len(r) != 11 || !r[9].Pass() || r[10].Reason != ReasonTooManySignatures || table.Lookups() != 10 {
		t.Errorf("signatures: %d results, %d lookups", len(r), table.Lookups())
	}
	names := "DKIM-Signature: v=1; a=rsa-sha256; d=a.example; s=s; b=AA==; bh=AA==; h=from" + strings.Repeat(":x", 100) + "\r\n\r\n"
	if r := verifyOne(t, []byte(names), table); r.Reason != ReasonInvalidTagValue {
		t.Errorf("h= names: %s", r.Reason)
	}
	if _, err := ParseTags([]byte(strings.Repeat("a=1;", 100_000))); err == nil {
		t.Error("ParseTags accepted 100,000 tags")
	}
	chain := strings.Repeat("ARC-Seal: i=1\r\n", 51) + "\r\n"
	if c, _ := VerifyARC(context.Background(), []byte(chain)); c.Failure != FailureTooManySets {
		t.Errorf("sets: %s", c.Failure)
	}
}

func TestArcChain(t *testing.T) {
	ctx := context.Background()
	table := testTable(t, testKey(), "arc._domainkey.a.example", "arc._domainkey.b.example")
	opts := []Option{WithResolver(table), WithClock(testClock)}
	msg := []byte(testMessage)
	for i, domain := range []string{"a.example", "b.example", "a.example"} {
		s, err := NewSealer(domain, "arc", testKey(), WithSigningClock(testClock))
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := s.Seal(ctx, msg, domain+"; spf=pass smtp.mailfrom=example.com", "", opts...)
		if err != nil || !sealed.Sealed || sealed.Instance != i+1 {
			t.Fatalf("hop %d: %+v %v", i+1, sealed, err)
		}
		msg = sealed.Message
		c, err := VerifyARC(ctx, msg, opts...)
		if err != nil || c.Status != ChainPass || c.InstanceCount != i+1 || c.OldestPass != 0 {
			t.Fatalf("hop %d: %s %s %s", i+1, c.Status, c.Failure, c.Detail)
		}
	}
	c, _ := VerifyARC(ctx, bytes.Replace(msg, []byte("noon"), []byte("one"), 1), opts...)
	if c.Failure != FailureMessageSignature || c.FailedInstance != 3 {
		t.Errorf("changed body: %s %d", c.Failure, c.FailedInstance)
	}
	c, _ = VerifyARC(ctx, bytes.Replace(msg, []byte("i=2; b.example"), []byte("i=2; x.example"), 1), opts...)
	if c.Failure != FailureSeal {
		t.Errorf("changed results: %s", c.Failure)
	}
	s, _ := NewSealer("a.example", "arc", testKey())
	if _, err := s.Seal(ctx, msg, "a; spf=pass\r\nBcc: x@example.net", "", opts...); err == nil {
		t.Error("Seal wrote a line break")
	}
	if _, err := s.Seal(ctx, msg, "a; spf=pass", "", WithoutValidation()); err == nil {
		t.Error("Seal made up a chain status")
	}
}

func TestParseKeyRecord(t *testing.T) {
	for record, want := range map[string]error{
		"v=DKIM2; p=":                        KeyUnsupportedVersion,
		"v=DKIM1":                            KeyMissingPublicKey,
		"v=DKIM1; p=!!":                      KeyInvalidBase64,
		"k=dsa; p=AAAA":                      KeyUnsupportedType,
		"p=AAAA":                             KeyInvalidPublicKey,
		"p=a; p=b":                           KeyDuplicateTag,
		"p=;;":                               KeyMalformedTagList,
		"p=" + strings.Repeat("A", 8192):     KeyTooLargeRecord,
		"p=" + strings.Repeat("A", 4000):     KeyTooLargeRecord,
		"v=DKIM1; k=ed25519; t=y:s; p=     ": nil,
	} {
		if _, err := ParseKeyRecord(record); err != want {
			t.Errorf("%.40q: %v, want %v", record, err, want)
		}
	}
}

func FuzzParseTags(f *testing.F) {
	f.Add([]byte("v=1; a=rsa-sha256;\r\n\th=from : to; b=AA==;"))
	f.Fuzz(func(t *testing.T, b []byte) {
		tags, err := ParseTags(b)
		if err == nil && (len(tags) == 0 || len(tags) > maxTags) {
			t.Fatalf("%d tags", len(tags))
		}
	})
}

func FuzzParseKeyRecord(f *testing.F) {
	k, _ := NewKeyRecord(testKey().Public())
	f.Add(k.String())
	f.Add("v=DKIM1; k=rsa; h=sha256; s=email; t=y; n=note; p=MFwwDQYJKoZIhvcNAQEBBQADSwAwSAJBAL")
	f.Fuzz(func(t *testing.T, s string) {
		if k, err := ParseKeyRecord(s); err == nil && !k.Revoked && k.Key() == nil {
			t.Fatal("a usable record without a key")
		}
	})
}

func FuzzVerify(f *testing.F) {
	s, _ := NewSigner("example.com", "sel", testKey())
	signed, _ := s.Sign([]byte(testMessage))
	sealer, _ := NewSealer("example.com", "sel", testKey())
	table := testTable(f, testKey(), "sel._domainkey.example.com")
	sealed, err := sealer.Seal(context.Background(), signed, "a; spf=pass", "", WithResolver(table))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(sealed.Message)
	f.Add([]byte("DKIM-Signature: l=1;h=from:from;c=relaxed\nFrom:\n\n \n\n"))
	f.Fuzz(func(t *testing.T, msg []byte) {
		ctx := context.Background()
		if _, err := Verify(ctx, msg, WithResolver(table), AllowBodyLengthLimit()); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyARC(ctx, msg, WithResolver(table)); err != nil {
			t.Fatal(err)
		}
		sealer.Seal(ctx, msg, "a; spf=pass", "", WithResolver(table))
	})
}
