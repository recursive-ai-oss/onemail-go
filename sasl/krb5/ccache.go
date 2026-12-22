package krb5

import (
	"fmt"
	"time"
)

// Credential is a ticket and what the client knows about it.
type Credential struct {
	Client, Server Principal
	// Key is the session key shared with the server.
	Key Key
	// The times are those of the key distribution centre's clock. StartTime
	// equals AuthTime when none was given, and RenewTill is zero for a ticket
	// that cannot be renewed.
	AuthTime, StartTime, EndTime, RenewTill time.Time
	// Flags are the ticket flags of RFC 4120; bit 0 is the most significant.
	Flags uint32
	// Ticket is the encoded ticket, which only the server can read.
	Ticket []byte
}

// CCache is the content of a credential cache file.
type CCache struct {
	// Principal is whom the cache belongs to.
	Principal Principal
	// Credentials are the tickets, without the cache's configuration
	// entries.
	Credentials []Credential
	// KDCOffset is how far the key distribution centre's clock was ahead of
	// this machine's when the cache was filled.
	KDCOffset time.Duration
}

// LoadCCache reads a credential cache file; a "FILE:" prefix is accepted.
// Other kinds of cache (KEYRING, KCM, DIR, API) are not files and are not
// read.
func LoadCCache(path string, opts ...Option) (*CCache, error) {
	o := newOptions(opts)
	b, err := readFile(path, o.limits.MaxFileSize)
	if err != nil {
		return nil, err
	}
	return ParseCCache(b, opts...)
}

// ParseCCache reads the credential cache file format, versions 3 and 4.
// Versions 1 and 2, written in the byte order of the machine that made them,
// are refused.
func ParseCCache(data []byte, opts ...Option) (*CCache, error) {
	limits := newOptions(opts).limits
	if len(data) > limits.MaxFileSize || len(data) < 2 || data[0] != 5 || data[1] != 3 && data[1] != 4 {
		return nil, fmt.Errorf("%w: not a version 3 or 4 credential cache", ErrFormat)
	}
	cc := &CCache{}
	version := data[1]
	r := &reader{b: data[2:]}
	if version == 4 {
		h := &reader{b: r.take(int(r.u16()))}
		for len(h.b) > 0 {
			tag, value := h.u16(), &reader{b: h.take(int(h.u16()))}
			if tag == 1 {
				sec, usec := int32(value.u32()), int32(value.u32())
				cc.KDCOffset = time.Duration(sec)*time.Second + time.Duration(usec)*time.Microsecond
				if value.err != nil {
					return nil, value.err
				}
			}
		}
		if h.err != nil {
			return nil, h.err
		}
	}
	cc.Principal = r.cachedPrincipal(limits.MaxEntries)
	entries := 0
	for len(r.b) > 0 && r.err == nil {
		if entries++; entries > limits.MaxEntries {
			return nil, fmt.Errorf("%w: more than %d tickets", ErrFormat, limits.MaxEntries)
		}
		c := Credential{Client: r.cachedPrincipal(limits.MaxEntries), Server: r.cachedPrincipal(limits.MaxEntries)}
		c.Key.Type = EncryptionType(r.u16())
		if version == 3 {
			c.Key.Type = EncryptionType(r.u16())
		}
		c.Key.Value = append([]byte(nil), r.data()...)
		stamp := func() time.Time {
			if v := r.u32(); v != 0 {
				return time.Unix(int64(v), 0).UTC()
			}
			return time.Time{}
		}
		c.AuthTime, c.StartTime, c.EndTime, c.RenewTill = stamp(), stamp(), stamp(), stamp()
		if c.StartTime.IsZero() {
			c.StartTime = c.AuthTime
		}
		r.u8() // whether the ticket is encrypted in another ticket's key
		c.Flags = r.u32()
		for range 2 { // addresses, then authorization data
			for n := r.u32(); n > 0 && r.err == nil; n-- {
				r.u16()
				r.data()
			}
		}
		c.Ticket = append([]byte(nil), r.data()...)
		r.data() // second ticket
		// Settings are stored as tickets for a pretend realm.
		if c.Server.Realm != "X-CACHECONF:" {
			cc.Credentials = append(cc.Credentials, c)
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	return cc, nil
}

func (r *reader) cachedPrincipal(max int) Principal {
	p := Principal{NameType: int32(r.u32())}
	n := r.u32()
	p.Realm = string(r.data())
	for i := uint32(0); i < n && r.err == nil; i++ {
		if int(i) >= max {
			r.err = fmt.Errorf("%w: principal with too many parts", ErrFormat)
			break
		}
		p.Components = append(p.Components, string(r.data()))
	}
	return p
}
