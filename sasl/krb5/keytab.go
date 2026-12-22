package krb5

import (
	"encoding/binary"
	"fmt"
	"time"
)

// Keytab holds the long-term keys of principals, as a keytab file does.
type Keytab struct {
	Entries []KeytabEntry
}

// KeytabEntry is one key.
type KeytabEntry struct {
	Principal Principal
	Time      time.Time
	Version   uint32 // the key version number (kvno)
	Key       Key
}

// LoadKeytab reads a keytab file; a "FILE:" prefix is accepted.
func LoadKeytab(path string, opts ...Option) (*Keytab, error) {
	o := newOptions(opts)
	b, err := readFile(path, o.limits.MaxFileSize)
	if err != nil {
		return nil, err
	}
	return ParseKeytab(b, opts...)
}

// ParseKeytab reads the keytab format of version 2, the one in use. Entries of
// encryption types that are not supported are kept and never used.
func ParseKeytab(data []byte, opts ...Option) (*Keytab, error) {
	limits := newOptions(opts).limits
	if len(data) > limits.MaxFileSize || len(data) < 2 || data[0] != 5 || data[1] != 2 {
		return nil, fmt.Errorf("%w: not a version 2 keytab", ErrFormat)
	}
	kt := &Keytab{}
	for r := (&reader{b: data[2:]}); len(r.b) > 0; {
		size := int32(r.u32())
		if size == 0 && r.err == nil {
			break
		}
		if size < 0 {
			r.take(int(-int64(size))) // a hole left by a removed entry
		}
		if size > 0 {
			e := &reader{b: r.take(int(size))}
			entry := e.keytabEntry(limits.MaxEntries)
			if e.err != nil {
				return nil, e.err
			}
			if len(kt.Entries) >= limits.MaxEntries {
				return nil, fmt.Errorf("%w: more than %d keys", ErrFormat, limits.MaxEntries)
			}
			kt.Entries = append(kt.Entries, entry)
		}
		if r.err != nil {
			return nil, r.err
		}
	}
	return kt, nil
}

func (e *reader) keytabEntry(max int) KeytabEntry {
	var out KeytabEntry
	n := int(e.u16())
	out.Principal.Realm = string(e.take(int(e.u16())))
	for i := 0; i < n && e.err == nil && i < max; i++ {
		out.Principal.Components = append(out.Principal.Components, string(e.take(int(e.u16()))))
	}
	out.Principal.NameType = int32(e.u32())
	out.Time = time.Unix(int64(e.u32()), 0).UTC()
	out.Version = uint32(e.u8())
	out.Key.Type = EncryptionType(e.u16())
	out.Key.Value = append([]byte(nil), e.take(int(e.u16()))...)
	// A 32-bit version follows in newer files and overrides the short one.
	if len(e.b) >= 4 {
		if v := e.u32(); v != 0 {
			out.Version = v
		}
	}
	return out
}

// find returns the key of a principal for one type: the given version, or the
// newest when version is zero.
func (kt *Keytab) find(p Principal, t EncryptionType, version uint32) (Key, bool) {
	var best *KeytabEntry
	for i := range kt.Entries {
		e := &kt.Entries[i]
		if e.Key.Type != t || !e.Principal.same(p) || version != 0 && e.Version != version {
			continue
		}
		if best == nil || e.Version > best.Version {
			best = e
		}
	}
	if best == nil {
		return Key{}, false
	}
	return best.Key, true
}

// reader takes big-endian fields off a buffer; the first that does not fit
// sets err and everything after reads as zero.
type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		if r.err == nil {
			r.err = fmt.Errorf("%w: truncated", ErrFormat)
		}
		r.b = nil
		return nil
	}
	out := r.b[:n:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

// data takes a field with a 32-bit length.
func (r *reader) data() []byte {
	n := r.u32()
	if uint64(n) > uint64(len(r.b)) {
		n = 1<<31 - 1
	}
	return r.take(int(n))
}
