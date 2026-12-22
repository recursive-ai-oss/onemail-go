package sasl_test

import (
	"crypto/tls"
	"errors"
	"testing"

	"recursiveai.org/go/onemail/sasl"
)

func TestSelectNeedsEncryption(t *testing.T) {
	cred := sasl.Credentials{Username: "u", Password: "p"}
	if _, err := sasl.Select([]string{"PLAIN"}, cred, sasl.Target{}); !errors.Is(err, sasl.ErrNoMechanism) {
		t.Fatalf("PLAIN chosen without TLS: %v", err)
	}
	got, err := sasl.Select([]string{"plain"}, cred, sasl.Target{TLS: &tls.ConnectionState{}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestPlainRefusesSeparator(t *testing.T) {
	for _, m := range []sasl.Mechanism{sasl.Plain("", "a\x00b", "p"), sasl.Plain("", "u", "p\x00"), sasl.External("\x00")} {
		if _, err := m.Start(); !errors.Is(err, sasl.ErrCredentials) {
			t.Errorf("%s: %v", m.Info().Name, err)
		}
	}
}
