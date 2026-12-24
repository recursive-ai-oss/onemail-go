package smime_test

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
)

func limitFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/limit/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A signer whose certificate chain is not searched to the end is neither
// trusted nor shown to be untrusted or wrong.
func TestChainOverLimit(t *testing.T) {
	block, _ := pem.Decode(limitFile(t, "root.pem"))
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"path-limit.p7m", "path-two-signers.p7m"} {
		m := "Content-Type: application/pkcs7-mime; smime-type=signed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64(limitFile(t, name))
		for _, opts := range [][]smime.OpenOption{
			{smime.WithRoots(root)},
			{smime.WithRoots(root), smime.AllowUntrustedSigner()},
		} {
			r := open(t, m, opts...)
			l := r.Layers[0]
			if l.Status != smime.StatusLimitExceeded || !errors.Is(l.Err, onecrypto.ErrLimit) || r.Content != nil {
				t.Fatal(name, l.Status, l.Err)
			}
			err := r.Verify()
			if !errors.Is(err, onecrypto.ErrLimit) || !errors.Is(err, smime.ErrNotOpened) || errors.Is(err, smime.ErrSignature) {
				t.Error(name, err)
			}
			limited := 0
			for _, s := range r.Signers {
				if s.Status == smime.StatusLimitExceeded {
					limited++
				}
			}
			if limited != 1 {
				t.Error(name, "signers over the limit:", limited)
			}
			if html := smime.StatusHTML(r); !strings.Contains(html, "was not judged") || strings.Contains(html, "not trusted") {
				t.Error(name, html)
			}
		}
	}
}

// The content of all layers is bounded by the size of the message.
func TestExpansionLimit(t *testing.T) {
	for _, tc := range []struct {
		size, ratio int
		ok          bool
	}{{8 << 20, 0, true}, {48 << 20, 0, false}, {48 << 20, -1, true}} {
		packed, err := cms.CompressBytes(append([]byte("\r\n"), strings.Repeat("0123456789 0123456789 0123456789\r\n", tc.size/34)...), nil)
		if err != nil {
			t.Fatal(err)
		}
		m := "Content-Type: application/pkcs7-mime; smime-type=compressed-data\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64(packed)
		r := open(t, m, smime.WithLimits(smime.Limits{MaxDecompressionRatio: tc.ratio}))
		if l := r.Layers[0]; (l.Status == smime.StatusDecompressed) != tc.ok || !tc.ok && !errors.Is(l.Err, onecrypto.ErrLimit) {
			t.Error(tc.size, tc.ratio, l.Status, l.Err)
		}
	}
}
