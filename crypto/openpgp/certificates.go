package openpgp

import (
	"fmt"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
)

// ParseUntrustedCertificates reads certificates that a stranger chose: the
// answer of a key server, a download, a file that came by mail. Data larger
// than [Limits.MaxCertificateBytes] (100 KiB by default) is refused before it
// is parsed, with an error matching [onecrypto.ErrLimit]; the zero Limits means
// the defaults. The data is binary or armored, as for
// [pgp.ReadLookupResponse], and secret keys are refused. A key of an unknown
// version, or too long to have a fingerprint, is left out; when the data holds
// nothing else, the error matches [onecrypto.ErrUnsupported]. Nothing shows
// that a certificate belongs to who it names.
//
// A [KeySource] over a key server should read its answers with this.
func ParseUntrustedCertificates(data []byte, l Limits) (pgp.Keyring, error) {
	if len(data) > l.certificate() {
		return nil, fmt.Errorf("openpgp: certificate data over the size limit: %w", onecrypto.ErrLimit)
	}
	return pgp.ReadLookupResponse(data, nil)
}
