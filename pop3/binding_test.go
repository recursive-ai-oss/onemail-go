package pop3_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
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
	c, err := pop3.Dial(context.Background(), s.Address, pop3.WithSecurity(pop3.TLS), pop3.WithTLSConfig(s.Client),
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

// A server that reports success has to have proved that it knows the password:
// without a valid proof the client is not signed in and closes the connection.
func TestServerProof(t *testing.T) {
	for name, none := range map[string]bool{"wrong": false, "none": true} {
		var after []string
		done := false
		s := tlstest.Serve(t, "+OK ready", func(line string) string {
			if done {
				after = append(after, line)
			}
			if line == "CAPA" {
				return "+OK\r\nSASL SCRAM-SHA-256 PLAIN\r\n."
			}
			if answer, ok := tlstest.Impostor(line, "+ ", none); ok {
				done = strings.Contains(answer, base64.StdEncoding.EncodeToString([]byte("v=c2FsdA==")))
				return answer
			}
			done = true
			return "+OK in"
		})
		c, err := pop3.Dial(context.Background(), s.Address, pop3.WithSecurity(pop3.TLS), pop3.WithTLSConfig(s.Client),
			pop3.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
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
