package krb5

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config is what the client takes from krb5.conf. The zero value is usable:
// it has no realms.
type Config struct {
	// DefaultRealm is assumed for a principal written without one.
	DefaultRealm string
	// Realms holds each realm's key distribution centres, as "host" or
	// "host:port", optionally prefixed with "tcp/" or "udp/".
	Realms map[string][]string
	// DefaultCCacheName is default_ccache_name, as written: where
	// [NewFromDefaultCache] looks when KRB5CCNAME is not set.
	DefaultCCacheName string
	// DomainRealm maps a host name, or a domain written with a leading dot,
	// to its realm.
	DomainRealm map[string]string
	// NoDNSLookupKDC is dns_lookup_kdc = false.
	NoDNSLookupKDC bool
	// Canonicalize asks the key distribution centre to resolve the client's
	// name, which may move it to another realm (RFC 6806).
	Canonicalize bool
	// ClockSkew is the disagreement between clocks that is tolerated. Zero
	// means five minutes.
	ClockSkew time.Duration
	// UDPLimit is the largest request sent over UDP, in bytes. Zero means
	// 1465, and 1 means TCP always.
	UDPLimit int
	// EncryptionTypes restricts the types asked for, most preferred first.
	// Empty means every supported type.
	EncryptionTypes []EncryptionType
}

// ParseConfig reads the krb5.conf format. It understands [libdefaults],
// [realms] and [domain_realm] and ignores everything else, including include
// directives, which only LoadConfig follows. Encryption types that are not
// supported may be listed and are never used; a list of only such types makes
// sign-in fail with ErrEncryptionType.
func ParseConfig(data []byte, opts ...Option) (*Config, error) {
	p := newConfigParser(opts)
	if err := p.parse(data, nil); err != nil {
		return nil, err
	}
	return p.finish()
}

// LoadConfig reads krb5.conf from a file, following its include and
// includedir directives.
func LoadConfig(path string, opts ...Option) (*Config, error) {
	p := newConfigParser(opts)
	// Files still to read, the next one last.
	pending := []string{path}
	seen := map[string]bool{}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[name] {
			continue
		}
		if seen[name] = true; len(seen) > 256 {
			return nil, fmt.Errorf("%w: more than 256 included files", ErrFormat)
		}
		data, err := readFile(name, p.limits.MaxFileSize)
		if err != nil {
			return nil, err
		}
		var includes []string
		if err := p.parse(data, &includes); err != nil {
			return nil, err
		}
		slices.Reverse(includes)
		pending = append(pending, includes...)
	}
	return p.finish()
}

type configParser struct {
	c                   *Config
	limits              Limits
	lines               int
	tgtTypes, permitted []EncryptionType
}

func newConfigParser(opts []Option) *configParser {
	return &configParser{c: &Config{Realms: map[string][]string{}, DomainRealm: map[string]string{}},
		limits: newOptions(opts).limits}
}

func (p *configParser) finish() (*Config, error) {
	p.c.EncryptionTypes = p.permitted
	if len(p.tgtTypes) > 0 {
		p.c.EncryptionTypes = p.tgtTypes
	}
	return p.c, nil
}

// parse reads one file. Sections and braces do not carry over between files.
func (p *configParser) parse(data []byte, includes *[]string) error {
	if len(data) > p.limits.MaxFileSize {
		return fmt.Errorf("%w: configuration larger than %d bytes", ErrFormat, p.limits.MaxFileSize)
	}
	section, realm, depth := "", "", 0
	for len(data) > 0 {
		raw, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		if p.lines++; p.lines > p.limits.MaxEntries {
			return fmt.Errorf("%w: more than %d lines", ErrFormat, p.limits.MaxEntries)
		}
		line := strings.TrimSpace(string(raw))
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
			continue
		case depth == 0 && line[0] == '[':
			section, _, _ = strings.Cut(line[1:], "]")
			continue
		case line[0] == '}':
			if depth == 0 {
				return fmt.Errorf("%w: unmatched closing brace", ErrFormat)
			}
			depth--
			continue
		}
		if section == "" {
			word, arg, _ := strings.Cut(line, " ")
			if includes != nil && (word == "include" || word == "includedir") {
				if err := addInclude(includes, word, strings.TrimSpace(arg)); err != nil {
					return err
				}
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		// A trailing "*" marks an entry as final.
		key = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(key), "*"))
		value = strings.TrimSpace(value)
		if value == "{" {
			if depth == 0 {
				realm = key
			}
			depth++
			continue
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		switch {
		case section == "realms" && depth == 1 && key == "kdc":
			p.c.Realms[realm] = append(p.c.Realms[realm], value)
		case section == "domain_realm" && depth == 0:
			if k := strings.ToLower(key); p.c.DomainRealm[k] == "" {
				p.c.DomainRealm[k] = value
			}
		case section == "libdefaults" && depth == 0:
			p.libdefault(key, value)
		}
	}
	return nil
}

func addInclude(includes *[]string, word, name string) error {
	if word == "include" {
		*includes = append(*includes, name)
		return nil
	}
	entries, err := os.ReadDir(name)
	if err != nil {
		return fmt.Errorf("krb5: %w", err)
	}
	// The documented rule: names of letters, digits, dashes and underscores,
	// or ending in ".conf", and not starting with a dot.
	for _, e := range entries {
		n := e.Name()
		plain := strings.Trim(n, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") == ""
		if !e.IsDir() && n[0] != '.' && (plain || strings.HasSuffix(n, ".conf")) {
			*includes = append(*includes, filepath.Join(name, n))
		}
	}
	return nil
}

func (p *configParser) libdefault(key, value string) {
	yes := func() bool {
		switch strings.ToLower(value) {
		case "true", "yes", "y", "t", "1", "on":
			return true
		}
		return false
	}
	switch strings.ToLower(key) {
	case "default_realm":
		p.c.DefaultRealm = value
	case "default_ccache_name":
		p.c.DefaultCCacheName = value
	case "dns_lookup_kdc":
		p.c.NoDNSLookupKDC = !yes()
	case "canonicalize":
		p.c.Canonicalize = yes()
	case "clockskew":
		if n, err := strconv.Atoi(value); err == nil && n > 0 && n < 1<<30 {
			p.c.ClockSkew = time.Duration(n) * time.Second
		}
	case "udp_preference_limit":
		if n, err := strconv.Atoi(value); err == nil && n > 0 {
			p.c.UDPLimit = n
		}
	case "default_tkt_enctypes":
		p.tgtTypes = parseTypes(value)
	case "permitted_enctypes":
		p.permitted = parseTypes(value)
	}
}

// parseTypes reads a list of encryption type names, including the family name
// "aes" and the usual short forms.
func parseTypes(list string) []EncryptionType {
	var out []EncryptionType
	for _, name := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		var add []EncryptionType
		switch name {
		case "default", "aes":
			add = defaultTypes
		case "aes256-cts", "aes256-sha1":
			add = []EncryptionType{AES256SHA1}
		case "aes128-cts", "aes128-sha1":
			add = []EncryptionType{AES128SHA1}
		case "aes256-sha2":
			add = []EncryptionType{AES256SHA384}
		case "aes128-sha2":
			add = []EncryptionType{AES128SHA256}
		case "des":
			add = []EncryptionType{1}
		case "des3", "des3-hmac-sha1", "des3-cbc-sha1-kd":
			add = []EncryptionType{16}
		case "rc4", "arcfour-hmac", "arcfour-hmac-md5":
			add = []EncryptionType{23}
		default:
			for t, known := range refusedNames {
				if known == name {
					add = []EncryptionType{t}
				}
			}
			for _, t := range defaultTypes {
				if profiles[t].name == name {
					add = []EncryptionType{t}
				}
			}
		}
		for _, t := range add {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// realmFor maps a host name through domain_realm; "" when nothing matches.
func (c *Config) realmFor(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if r := c.DomainRealm[host]; r != "" {
		return r
	}
	for i := 0; i < len(host); i++ {
		if host[i] == '.' {
			if r := c.DomainRealm[host[i:]]; r != "" {
				return r
			}
		}
	}
	return ""
}
