package wkd_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/online"
	"recursiveai.org/go/onemail/crypto/openpgp"
	"recursiveai.org/go/onemail/crypto/openpgp/wkd"
)

// answers stands in for the network: every request gets the same answer.
type answers struct {
	status int
	body   string
}

func (answers) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	if a.status == 0 {
		return nil, &net.OpError{Op: "dial", Err: errors.New("refused")}
	}
	return &http.Response{StatusCode: a.status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(a.body)), ContentLength: int64(len(a.body)), Request: r}, nil
}

func source(a answers) openpgp.KeySource {
	return wkd.Source(&online.WKD{Fetcher: online.New(&online.Options{Transport: a, Resolver: a, TransportChecksAddresses: true})})
}

func TestFailedLookupIsNoKey(t *testing.T) {
	for name, a := range map[string]answers{
		"unreachable": {}, "not found": {status: 404}, "server error": {status: 500}, "junk": {status: 200, body: "<html>"},
	} {
		to, missing, err := openpgp.ResolveRecipients(context.Background(), source(a), []string{"bob@example.org"}, time.Time{}, nil)
		if err != nil || len(to) != 0 || fmt.Sprint(missing) != "[bob@example.org]" {
			t.Errorf("%s: to %d, missing %v, err %v", name, len(to), missing, err)
		}
	}
}

func TestCancelledLookupIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := source(answers{status: 404}).Find(ctx, "bob@example.org"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func ExampleSource() {
	// A program passes nil, or its own online.WKD; here no directory answers.
	src := source(answers{status: 404})
	_, missing, err := openpgp.ResolveRecipients(context.Background(), src, []string{"bob@example.org"}, time.Time{}, nil)
	fmt.Println(missing, err)
	// Output: [bob@example.org] <nil>
}

// A directory is a stranger: an answer over the certificate limit is refused
// before it is parsed, and said to be.
func TestOversizedAnswer(t *testing.T) {
	a := answers{status: 200, body: strings.Repeat("x", openpgp.DefaultLimits().MaxCertificateBytes+1)}
	if _, err := source(a).Find(context.Background(), "bob@example.org"); !errors.Is(err, onecrypto.ErrLimit) {
		t.Fatal(err)
	}
}

// An answer whose only key is too large to have a fingerprint is not "no key".
func TestUnreadableKeyIsAnError(t *testing.T) {
	body := append([]byte{4, 0, 0, 0, 1, 100}, make([]byte, 70000)...)
	key := append(binary.BigEndian.AppendUint32([]byte{0xC6, 0xFF}, uint32(len(body))), body...)
	_, err := source(answers{status: 200, body: string(key)}).Find(context.Background(), "bob@example.org")
	if !errors.Is(err, onecrypto.ErrUnsupported) {
		t.Fatal(err)
	}
}
