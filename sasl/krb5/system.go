package krb5

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// systemConfig is where krb5.conf is unless KRB5_CONFIG says otherwise.
const systemConfig = "/etc/krb5.conf"

// LoadDefaultConfig reads the configuration that the system's Kerberos tools
// use: the files KRB5_CONFIG names, or else /etc/krb5.conf.
//
// Of several files in KRB5_CONFIG, those that do not exist are skipped, and an
// earlier file's setting wins over a later one's; it is an error if none
// exists. A missing /etc/krb5.conf gives an empty configuration, with which
// centres can still be found through [WithResolver].
func LoadDefaultConfig(opts ...Option) (*Config, error) {
	list := os.Getenv("KRB5_CONFIG")
	if list == "" {
		c, err := LoadConfig(systemConfig, opts...)
		if errors.Is(err, fs.ErrNotExist) {
			return ParseConfig(nil, opts...)
		}
		return c, err
	}
	var merged *Config
	var missing error
	for i, name := range filepath.SplitList(list) {
		if i == 16 {
			return nil, fmt.Errorf("%w: KRB5_CONFIG names more than 16 files", ErrFormat)
		}
		if name == "" {
			continue
		}
		c, err := LoadConfig(name, opts...)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = err
		case err != nil:
			return nil, err
		case merged == nil:
			merged = c
		default:
			merged.fill(c)
		}
	}
	if merged == nil {
		if missing == nil {
			missing = fmt.Errorf("%w: KRB5_CONFIG names no file", ErrFormat)
		}
		return nil, missing
	}
	return merged, nil
}

// fill takes from a later file what c does not already say.
func (c *Config) fill(later *Config) {
	if c.DefaultRealm == "" {
		c.DefaultRealm = later.DefaultRealm
	}
	if c.DefaultCCacheName == "" {
		c.DefaultCCacheName = later.DefaultCCacheName
	}
	for realm, kdcs := range later.Realms {
		if len(c.Realms[realm]) == 0 {
			c.Realms[realm] = kdcs
		}
	}
	for host, realm := range later.DomainRealm {
		if c.DomainRealm[host] == "" {
			c.DomainRealm[host] = realm
		}
	}
	if c.ClockSkew == 0 {
		c.ClockSkew = later.ClockSkew
	}
	if c.UDPLimit == 0 {
		c.UDPLimit = later.UDPLimit
	}
	if len(c.EncryptionTypes) == 0 {
		c.EncryptionTypes = later.EncryptionTypes
	}
	c.NoDNSLookupKDC = c.NoDNSLookupKDC || later.NoDNSLookupKDC
	c.Canonicalize = c.Canonicalize || later.Canonicalize
}

// NewFromDefaultCache returns a client for the current user's sign-in: the
// ticket cache that kinit, or signing in to the machine, has filled.
//
//	client, err := krb5.NewFromDefaultCache()
//	...
//	smtp.WithCredentials(sasl.Credentials{GSS: client})
//
// The configuration is that of [LoadDefaultConfig], unless [WithConfig] gives
// one. The cache is the file KRB5CCNAME names, or else the configuration's
// default_ccache_name, or else /tmp/krb5cc_ followed by the user's number. DNS
// is asked for key distribution centres only with [WithResolver], which a
// realm that lists none in its configuration needs.
//
// When nobody is signed in, because there is no cache or every ticket in it
// has expired, the error matches [ErrNoCredential]; the expired case matches
// [ErrExpired] too. A program can then leave [sasl.Credentials.GSS] unset and
// sign in another way.
//
// Only caches that are files can be read: the KEYRING, KCM, DIR, API and
// MSLSA kinds give an error that matches ErrNoCredential. That includes the
// default sign-in of Windows and of macOS; for those, supply a
// [sasl.GSSSource] over the operating system's own interface.
func NewFromDefaultCache(opts ...Option) (*Client, error) {
	o := newOptions(opts)
	config := o.config
	if config == nil {
		c, err := LoadDefaultConfig(opts...)
		if err != nil {
			return nil, err
		}
		config = c
		opts = append([]Option{WithConfig(c)}, opts...)
	}
	name, err := defaultCacheName(os.Getenv("KRB5CCNAME"), config.DefaultCCacheName, os.Getuid())
	if err != nil {
		return nil, err
	}
	cache, err := LoadCCache(name, opts...)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w", ErrNoCredential, err)
	}
	if err != nil {
		return nil, err
	}
	now := o.now().Add(cache.KDCOffset)
	expired := len(cache.Credentials) > 0
	for _, c := range cache.Credentials {
		expired = expired && !c.EndTime.After(now)
	}
	if expired {
		return nil, fmt.Errorf("%w: %w: every ticket in the cache", ErrNoCredential, ErrExpired)
	}
	return NewFromCCache(cache, opts...)
}

// defaultCacheName resolves the cache to read from the environment's name, the
// configuration's and the user's number, which is negative where there is
// none.
func defaultCacheName(env, configured string, uid int) (string, error) {
	name := env
	if name == "" && configured != "" {
		id := strconv.Itoa(uid)
		name = strings.NewReplacer("%{uid}", id, "%{euid}", id, "%{null}", "",
			"%{TEMP}", os.TempDir()).Replace(configured)
		if strings.Contains(name, "%{") {
			return "", fmt.Errorf("%w: default_ccache_name %q holds an unknown parameter", ErrNoCredential, configured)
		}
	}
	if name == "" {
		if uid < 0 {
			return "", fmt.Errorf("%w: KRB5CCNAME is not set and this system has no default cache file", ErrNoCredential)
		}
		return "/tmp/krb5cc_" + strconv.Itoa(uid), nil
	}
	// A type is a word before the first colon; a single letter is a drive.
	if kind, rest, ok := strings.Cut(name, ":"); ok && len(kind) > 1 && !strings.ContainsAny(kind, `/\`) {
		if kind != "FILE" {
			return "", fmt.Errorf("%w: the ticket cache %q is not a file", ErrNoCredential, name)
		}
		name = rest
	}
	return name, nil
}
