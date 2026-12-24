// Package wkd finds recipients' certificates in the Web Key Directory of their
// mail domain (draft-koch-openpgp-webkey-service), as an [openpgp.KeySource].
// It is a package of its own so that package openpgp never touches the
// network.
//
//	src := wkd.Source(nil)
//	to, missing, err := openpgp.ResolveRecipients(ctx, src, addresses, time.Time{}, nil)
//	if err != nil {
//		return err
//	}
//	if len(missing) > 0 {
//		// Do not send: these recipients have no key.
//	}
package wkd

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onecrypto"
	"recursiveai.org/go/onecrypto/online"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/crypto/openpgp"
)

type config struct{ limits openpgp.Limits }

// Option configures [Source].
type Option func(*config)

// WithLimits sets the limits; only MaxCertificateBytes applies here.
func WithLimits(l openpgp.Limits) Option { return func(c *config) { c.limits = l } }

// Source returns a source that looks each address up in the directory of its
// domain, over HTTPS. d sets the fetcher and the lookup rules; nil is the zero
// [online.WKD], whose fetcher refuses private and loopback addresses.
//
// A lookup that fails for any reason, from no directory to an answer that
// cannot be read, gives no certificates and no error: the address has no key.
// [openpgp.ResolveRecipients] then lists it as missing, and the caller must not
// send to it unencrypted without being asked to. The errors are that of ctx,
// when it is done, one matching [onecrypto.ErrLimit] for an answer larger than
// [openpgp.Limits.MaxCertificateBytes] (100 KiB by default), which is not
// parsed, and one matching [onecrypto.ErrUnsupported] for an answer whose keys
// are all of a version or size that cannot be read.
//
// The certificates are what the directory chose to give, and are candidates
// only: [openpgp.ResolveRecipients] uses one only if its own key certified a
// user ID naming the address.
func Source(d *online.WKD, opts ...Option) openpgp.KeySource {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	most := cfg.limits.MaxCertificateBytes
	if most == 0 {
		most = openpgp.DefaultLimits().MaxCertificateBytes
	}
	if d == nil {
		d = &online.WKD{}
	}
	return openpgp.KeySourceFunc(func(ctx context.Context, address string) (pgp.Keyring, error) {
		found, err := d.Lookup(ctx, address)
		if stopped := ctx.Err(); stopped != nil {
			return nil, stopped
		}
		// A limit is not an answer of "no key".
		if errors.Is(err, onecrypto.ErrLimit) {
			return nil, err
		}
		if err != nil || found.Key == nil {
			return nil, nil
		}
		if most > 0 && len(found.Key.Data) > most {
			return nil, fmt.Errorf("wkd: the directory's answer is over the size limit: %w", onecrypto.ErrLimit)
		}
		ring, err := found.Key.Certificates(nil)
		// Nor is an answer whose only keys cannot be read.
		if errors.Is(err, onecrypto.ErrLimit) || errors.Is(err, onecrypto.ErrUnsupported) {
			return nil, err
		}
		if err != nil {
			return nil, nil
		}
		return ring, nil
	})
}
