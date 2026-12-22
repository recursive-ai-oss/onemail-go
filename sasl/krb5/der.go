package krb5

import (
	"fmt"
	"time"
)

// The subset of DER that RFC 4120 and RFC 4178 use. Decoding follows the fixed
// structure of each message, so nothing recurses on the depth of the input.

const (
	tagBitString   = 0x03
	tagOctetString = 0x04
	tagOID         = 0x06
	tagInteger     = 0x02
	tagEnumerated  = 0x0a
	tagTime        = 0x18
	tagString      = 0x1b // GeneralString
	tagSequence    = 0x30
	tagApplication = 0x60
	tagContext     = 0xa0
)

const timeLayout = "20060102150405Z"

func derEncode(tag byte, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := []byte{tag}
	if n < 0x80 {
		out = append(out, byte(n))
	} else {
		var l []byte
		for v := n; v > 0; v >>= 8 {
			l = append([]byte{byte(v)}, l...)
		}
		out = append(append(out, 0x80|byte(len(l))), l...)
	}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// field is an explicitly tagged member; a nil value leaves it out.
func field(n int, value []byte) []byte {
	if value == nil {
		return nil
	}
	return derEncode(tagContext|byte(n), value)
}

func sequence(parts ...[]byte) []byte { return derEncode(tagSequence, parts...) }

func application(n int, value []byte) []byte { return derEncode(tagApplication|byte(n), value) }

func integer(v int64) []byte {
	var b []byte
	for {
		b = append([]byte{byte(v)}, b...)
		if v >= -128 && v <= 127 {
			return derEncode(tagInteger, b)
		}
		v >>= 8
	}
}

func octets(b []byte) []byte        { return derEncode(tagOctetString, b) }
func generalString(s string) []byte { return derEncode(tagString, []byte(s)) }

func kerberosTime(t time.Time) []byte {
	return derEncode(tagTime, []byte(t.UTC().Format(timeLayout)))
}

// flagBits encodes KerberosFlags; bit 0 of RFC 4120 is the most significant.
func flagBits(f uint32) []byte {
	return derEncode(tagBitString, []byte{0, byte(f >> 24), byte(f >> 16), byte(f >> 8), byte(f)})
}

var errDER = fmt.Errorf("%w: bad DER encoding", ErrFormat)

// next splits the first element off b.
func next(b []byte) (tag byte, body, rest []byte, err error) {
	if len(b) < 2 || b[0]&0x1f == 0x1f {
		return 0, nil, nil, errDER
	}
	tag, n, b := b[0], int(b[1]), b[2:]
	if n >= 0x80 {
		k := n & 0x7f
		if k == 0 || k > 4 || k > len(b) {
			return 0, nil, nil, errDER
		}
		n = 0
		for _, c := range b[:k] {
			if n > len(b) {
				return 0, nil, nil, errDER
			}
			n = n<<8 | int(c)
		}
		b = b[k:]
	}
	if n < 0 || n > len(b) {
		return 0, nil, nil, errDER
	}
	return tag, b[:n], b[n:], nil
}

// expect returns the content of b, which must be one element with this tag.
func expect(b []byte, tag byte) ([]byte, error) {
	t, body, rest, err := next(b)
	if err != nil || t != tag || len(rest) != 0 {
		return nil, errDER
	}
	return body, nil
}

// elements splits a SEQUENCE OF.
func elements(b []byte) ([][]byte, error) {
	body, err := expect(b, tagSequence)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for len(body) > 0 {
		_, _, rest, err := next(body)
		if err != nil || len(out) == 256 {
			return nil, errDER
		}
		out = append(out, body[:len(body)-len(rest)])
		body = rest
	}
	return out, nil
}

// record reads a SEQUENCE of explicitly tagged members. The first member that
// is missing or wrong sets err, which callers check once at the end.
type record struct {
	f   [31][]byte
	err error
}

func parseRecord(b []byte) *record {
	r := &record{}
	body, err := expect(b, tagSequence)
	if err != nil {
		r.err = err
		return r
	}
	last := -1
	for len(body) > 0 {
		tag, value, rest, err := next(body)
		n := int(tag & 0x1f)
		if err != nil || tag&0xe0 != tagContext || n <= last {
			r.err = errDER
			return r
		}
		r.f[n], last, body = value, n, rest
	}
	return r
}

// applicationRecord reads [APPLICATION n] SEQUENCE.
func applicationRecord(b []byte, n int) *record {
	body, err := expect(b, tagApplication|byte(n))
	if err != nil {
		return &record{err: err}
	}
	return parseRecord(body)
}

func (r *record) has(n int) bool { return r.f[n] != nil }

func (r *record) value(n int, tag byte) []byte {
	body, err := expect(r.f[n], tag)
	if err != nil && r.err == nil {
		r.err = err
	}
	return body
}

func (r *record) number(n int, tag byte) int64 {
	b := r.value(n, tag)
	if len(b) == 0 || len(b) > 8 {
		if r.err == nil {
			r.err = errDER
		}
		return 0
	}
	v := int64(int8(b[0]))
	for _, c := range b[1:] {
		v = v<<8 | int64(c)
	}
	return v
}

func (r *record) int(n int) int64     { return r.number(n, tagInteger) }
func (r *record) octets(n int) []byte { return r.value(n, tagOctetString) }
func (r *record) str(n int) string    { return string(r.value(n, tagString)) }

func (r *record) time(n int) time.Time {
	b := r.value(n, tagTime)
	t, err := time.Parse(timeLayout, string(b))
	if err != nil && r.err == nil {
		r.err = errDER
	}
	return t
}

func (r *record) flags(n int) uint32 {
	b := r.value(n, tagBitString)
	if len(b) == 0 {
		if r.err == nil {
			r.err = errDER
		}
		return 0
	}
	var v [4]byte
	copy(v[:], b[1:])
	return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
}
