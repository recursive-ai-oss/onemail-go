package smime_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onecrypto/cms"
	"recursiveai.org/go/onemail/crypto/smime"
)

// A header value with a bare CR is not signed, where it could become a field of
// its own, and one added to a signed message never reaches the content.
func TestHeaderInjection(t *testing.T) {
	p := pki()
	const injected = "X-A: b\rFrom: ceo@victim.test\r\n"
	if _, err := smime.Sign(parse(t, injected+plain), []cms.Signer{p.alice.signer()}); err == nil {
		t.Error("signed a bare CR")
	}
	r := open(t, injected+sign(t, plain, p.alice))
	if err := r.Verify(); err != nil || strings.Contains(text(t, r.Content), "ceo@") {
		t.Error(err)
	}
}
