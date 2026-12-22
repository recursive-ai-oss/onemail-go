package smtp_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/internal/tlstest"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

// A server that does not take tls-server-end-point refuses before it answers,
// and is then asked with tls-exporter.
func TestOtherChannelBinding(t *testing.T) {
	s := tlstest.Serve(t, "220 localhost ready", func(line string) string {
		if strings.HasPrefix(line, "EHLO") {
			return "250-localhost\r\n250 AUTH SCRAM-SHA-256-PLUS SCRAM-SHA-256"
		}
		return "535 5.7.8 Unsupported channel binding type"
	})
	c, err := smtp.Connect(context.Background(), s.Address, smtp.WithSecurity(smtp.TLS), smtp.WithTLSConfig(s.Client),
		smtp.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, smtp.ErrAuth) {
		t.Errorf("err = %v", err)
	}
	if got := s.Bindings(); !slices.Equal(got, []string{"tls-server-end-point", "tls-exporter"}) {
		t.Errorf("bindings asked for: %v", got)
	}
}
