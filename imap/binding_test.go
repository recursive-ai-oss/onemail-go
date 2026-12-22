package imap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/internal/tlstest"
	"recursiveai.org/go/onemail/sasl"
)

// A server that does not take tls-server-end-point refuses before it answers,
// and is then asked with tls-exporter.
func TestOtherChannelBinding(t *testing.T) {
	s := tlstest.Serve(t, "* OK [CAPABILITY IMAP4rev1 SASL-IR AUTH=SCRAM-SHA-256-PLUS] ready", func(line string) string {
		tag, _, _ := strings.Cut(line, " ")
		return tag + " NO Unsupported channel binding type"
	})
	ctx := context.Background()
	c, err := imap.Dial(ctx, s.Address, imap.WithSecurity(imap.TLS), imap.WithTLSConfig(s.Client))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	state, _ := c.Conn().TLSState()
	mechanisms, err := sasl.Select(c.Mechanisms(), sasl.Credentials{Username: "me", Password: "secret"}, sasl.Target{Service: "imap", Host: "localhost", TLS: &state})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Authenticate(ctx, mechanisms...); err == nil {
		t.Error("signed in")
	}
	if got := s.Bindings(); !slices.Equal(got, []string{"tls-server-end-point", "tls-exporter"}) {
		t.Errorf("bindings asked for: %v", got)
	}
}
