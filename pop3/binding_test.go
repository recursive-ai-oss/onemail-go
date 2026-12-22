package pop3_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/internal/tlstest"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/sasl"
)

// A server that does not take tls-server-end-point refuses before it answers,
// and is then asked with tls-exporter.
func TestOtherChannelBinding(t *testing.T) {
	s := tlstest.Serve(t, "+OK ready", func(line string) string {
		if line == "CAPA" {
			return "+OK\r\nSASL SCRAM-SHA-256-PLUS SCRAM-SHA-256\r\n."
		}
		return "-ERR [AUTH] Unsupported channel binding type"
	})
	c, err := pop3.Connect(context.Background(), s.Address, pop3.WithSecurity(pop3.TLS), pop3.WithTLSConfig(s.Client),
		pop3.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, pop3.ErrAuth) {
		t.Errorf("err = %v", err)
	}
	if got := s.Bindings(); !slices.Equal(got, []string{"tls-server-end-point", "tls-exporter"}) {
		t.Errorf("bindings asked for: %v", got)
	}
}
