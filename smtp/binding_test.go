package smtp_test

import (
	"context"
	"encoding/base64"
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
	c, err := smtp.Dial(context.Background(), s.Address, smtp.WithSecurity(smtp.TLS), smtp.WithTLSConfig(s.Client),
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

// A server that reports success has to have proved that it knows the password:
// without a valid proof the client is not signed in and closes the connection.
func TestServerProof(t *testing.T) {
	for name, none := range map[string]bool{"wrong": false, "none": true} {
		var after []string
		done := false
		s := tlstest.Serve(t, "220 localhost ready", func(line string) string {
			if done {
				after = append(after, line)
			}
			if strings.HasPrefix(line, "EHLO") {
				return "250-localhost\r\n250 AUTH SCRAM-SHA-256 PLAIN"
			}
			if answer, ok := tlstest.Impostor(line, "334 ", none); ok {
				done = strings.Contains(answer, base64.StdEncoding.EncodeToString([]byte("v=c2FsdA==")))
				return answer
			}
			done = true
			return "235 in"
		})
		c, err := smtp.Dial(context.Background(), s.Address, smtp.WithSecurity(smtp.TLS), smtp.WithTLSConfig(s.Client),
			smtp.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
		if err == nil {
			c.Close()
		}
		if !errors.Is(err, sasl.ErrServerProof) || !errors.Is(err, sasl.ErrExchange) {
			t.Errorf("%s: err = %v", name, err)
		}
		s.Wait()
		if len(after) != 0 {
			t.Errorf("%s: sent after the failure: %q", name, after)
		}
	}
}
