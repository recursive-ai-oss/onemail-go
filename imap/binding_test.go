package imap_test

import (
	"context"
	"encoding/base64"
	"errors"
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

// A server that reports success has to have proved that it knows the password:
// without a valid proof the client is not signed in and closes the connection.
func TestServerProof(t *testing.T) {
	for name, none := range map[string]bool{"wrong": false, "none": true} {
		var after []string
		done, tag := false, ""
		s := tlstest.Serve(t, "* OK [CAPABILITY IMAP4rev1 AUTH=SCRAM-SHA-256 AUTH=PLAIN SASL-IR] ready", func(line string) string {
			if done {
				after = append(after, line)
			}
			if t, rest, _ := strings.Cut(line, " "); strings.HasPrefix(rest, "AUTHENTICATE") {
				tag = t
			}
			if answer, ok := tlstest.Impostor(line, "+ ", none); ok {
				done = strings.Contains(answer, base64.StdEncoding.EncodeToString([]byte("v=c2FsdA==")))
				return answer
			}
			done = true
			return tag + " OK in"
		})
		c, err := imap.Dial(context.Background(), s.Address, imap.WithSecurity(imap.TLS), imap.WithTLSConfig(s.Client),
			imap.WithCredentials(sasl.Credentials{Username: "me", Password: "secret"}))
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
