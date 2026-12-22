package openpgp

import (
	"testing"

	pgp "recursiveai.org/go/onecrypto/openpgp"
)

// Only a signature that is itself valid makes a layer signed, whatever the
// verification call returned beside it.
func TestOnlyValidSignaturesCount(t *testing.T) {
	for _, s := range []pgp.Status{pgp.StatusInvalid, pgp.StatusKeyNotValid, pgp.StatusRejected,
		pgp.StatusUnsupported, pgp.StatusNoKey} {
		l := &Layer{}
		o := newOpener(nil)
		o.judged(l, []*pgp.Signature{{Status: s}}, StatusValid)
		r := &Result{Layers: []*Layer{l}, Signers: l.Signers}
		if l.OK() || r.Verify() == nil || l.Signers[0].Valid() {
			t.Error(s, l.Status)
		}
	}
}
