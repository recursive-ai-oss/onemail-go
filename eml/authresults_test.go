package eml

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func ExampleParseAuthenticationResults() {
	a := ParseAuthenticationResults([]byte(" mx.example.net;\r\n\tspf=pass (sender ok) smtp.mailfrom=alice@example.com"))
	r := a.Results[0]
	from, _ := r.Property("smtp", "mailfrom")
	fmt.Println(a.AuthServID, r.Method, r.Kind(), r.Comment, from.Value)
	// Output: mx.example.net spf pass sender ok alice@example.com
}

func ExampleParseReceivedSPF() {
	r := ParseReceivedSPF([]byte(" Pass (mx: ok) client-ip=192.0.2.1; envelope-from=\"alice@example.com\";"))
	fmt.Println(r.Result, r.ClientIP(), r.Get("envelope-from"))
	// Output: pass 192.0.2.1 alice@example.com
}

func TestAuthenticationResultsRoundTrip(t *testing.T) {
	want := AuthenticationResults{AuthServID: "a b; dmarc=pass", Version: 1, Results: []AuthResult{{
		Method: "dkim", MethodVersion: 1, Result: "fail", Comment: "a (b) \\c", Reason: `x; "y"`,
		Properties: []AuthProperty{{Type: "header", Name: "b", Value: "a/b=="}, {Type: "smtp", Name: "mailfrom", Value: "@example.com", Comment: "c"}},
	}}}
	s, err := want.Format()
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseAuthenticationResults([]byte(s)); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s\n%+v", s, got)
	}
}

func TestAuthenticationFieldsRefuseInjection(t *testing.T) {
	for _, a := range []AuthenticationResults{
		{AuthServID: "mx\r\nBcc: x@example.net"},
		{AuthServID: "mx", Results: []AuthResult{{Method: "spf; dkim", Result: "pass"}}},
		{AuthServID: "mx", Results: []AuthResult{{Method: "spf", Result: "pass", Comment: "\n"}}},
		{},
	} {
		if s, err := a.Format(); !errors.Is(err, ErrInvalidAuthenticationValue) {
			t.Errorf("wrote %q", s)
		}
	}
	if _, err := (ReceivedSPF{Result: SPFPass, Pairs: []SPFPair{{"a=b; c", "d"}}}).Format(); err == nil {
		t.Error("wrote a bad key")
	}
}

func TestAuthenticationResultsStrayWord(t *testing.T) {
	a := ParseAuthenticationResults([]byte("mx; spf=pass stray smtp.mailfrom=a@example.com"))
	if _, ok := a.Results[0].Property("smtp", "mailfrom"); !ok || len(a.Defects) != 1 {
		t.Fatalf("%+v", a)
	}
}

func TestIPAddress(t *testing.T) {
	for s, want := range map[string]bool{
		"192.0.2.1": true, "256.0.0.1": false, "1.2.3": false, "::": true, "::1": true, "2001:db8::1": true,
		"::ffff:192.0.2.1": true, "1:2:3:4:5:6:7:8": true, "1:2:3:4:5:6:192.0.2.1": true, "fe80::1%eth0": true,
		"1:2:3": false, "1::2::3": false, ":1:2": false, "nowhere": false, "12345::": false,
	} {
		if isIPAddress(s) != want {
			t.Errorf("%s: %v", s, !want)
		}
	}
}

func FuzzParseAuthenticationResults(f *testing.F) {
	f.Add([]byte(`"mx" 1; dkim/1=pass (a (b)) reason="x" header.b=a/b==; none; ??? ;`))
	f.Fuzz(func(t *testing.T, b []byte) {
		a := ParseAuthenticationResults(b)
		n := len(a.Results)
		for _, r := range a.Results {
			n += len(r.Properties)
		}
		if n > authMaxEntries {
			t.Fatalf("%d entries", n)
		}
		a.Format()
	})
}

func FuzzParseReceivedSPF(f *testing.F) {
	f.Add([]byte(`pass (c) client-ip=::ffff:1.2.3.4; envelope-from="a b"@c;`))
	f.Fuzz(func(t *testing.T, b []byte) {
		r := ParseReceivedSPF(b)
		r.ClientIP()
		r.Format()
	})
}
