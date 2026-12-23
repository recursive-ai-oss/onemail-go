package mapi

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
)

// PropertyFlags are the flags a container stores with a property
// (MS-OXMSG section 2.4.2). Containers without them leave them zero.
type PropertyFlags uint32

// The flags.
const (
	PropertyMandatory PropertyFlags = 1
	PropertyReadable  PropertyFlags = 2
	PropertyWritable  PropertyFlags = 4
)

// Property is one property: a tag and its value or values as stored bytes, in
// the form of MS-OXCDATA section 2.11.1 (numbers little-endian, a boolean one
// byte, strings without their terminator where the container counts it, a time
// as eight bytes of FILETIME). The bytes may be in memory or read when wanted.
//
// A Property is a small value to be copied. The slices it was built from and
// returns are not copied and must not be modified.
type Property struct {
	// Tag holds the ID and type. For a named property read from a file the ID
	// is the one that file assigned; for one built from a [PropertyName] it is
	// zero until a writer assigns one.
	Tag Tag
	// Name is the name of a named property, else nil.
	Name *PropertyName
	// Flags are the container's flags.
	Flags PropertyFlags

	data  []byte
	lazy  item.Content
	multi []item.Content
}

// NewProperty returns a property of a single value held in memory. For a
// multi-valued type it is a list of one value; see [NewMultiProperty].
func NewProperty(k Key, t PropType, raw []byte) Property {
	p := property(k, t)
	if t.Multi() {
		p.multi = []item.Content{memoryContent(raw)}
	} else {
		p.data = raw
	}
	return p
}

// NewMultiProperty returns a multi-valued property. t is the multi-valued type
// or that of its elements.
func NewMultiProperty(k Key, t PropType, values ...[]byte) Property {
	p := property(k, t|TypeMulti)
	p.multi = make([]item.Content, len(values))
	for i, v := range values {
		p.multi[i] = memoryContent(v)
	}
	return p
}

// NewLazyProperty returns a property whose value is read when wanted. A nil
// content is an empty value.
func NewLazyProperty(k Key, t PropType, content item.Content) Property {
	p := property(k, t)
	if t.Multi() {
		p.multi = []item.Content{content}
	} else {
		p.lazy = content
	}
	return p
}

// NewLazyMultiProperty returns a multi-valued property whose values are read
// when wanted. The contents must not be nil.
func NewLazyMultiProperty(k Key, t PropType, values ...item.Content) Property {
	p := property(k, t|TypeMulti)
	p.multi = values
	return p
}

func property(k Key, t PropType) Property {
	p := Property{Flags: PropertyReadable | PropertyWritable}
	switch k := k.(type) {
	case ID:
		p.Tag = MakeTag(k, t)
	case PropertyName:
		p.Tag, p.Name = MakeTag(0, t), &k
	}
	return p
}

// Int16 returns an int16 property.
func Int16(k Key, v int16) Property {
	return NewProperty(k, TypeInt16, binary.LittleEndian.AppendUint16(nil, uint16(v)))
}

// Int32 returns an int32 property.
func Int32(k Key, v int32) Property {
	return NewProperty(k, TypeInt32, binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

// Int64 returns an int64 property.
func Int64(k Key, v int64) Property {
	return NewProperty(k, TypeInt64, binary.LittleEndian.AppendUint64(nil, uint64(v)))
}

// Float64 returns a float64 property.
func Float64(k Key, v float64) Property {
	return NewProperty(k, TypeFloat64, binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)))
}

// Bool returns a boolean property.
func Bool(k Key, v bool) Property {
	b := []byte{0}
	if v {
		b[0] = 1
	}
	return NewProperty(k, TypeBoolean, b)
}

// Time returns a time property. Times before 1601 are stored as zero, and
// precision below 100 ns is dropped.
func Time(k Key, v time.Time) Property {
	return NewProperty(k, TypeTime, binary.LittleEndian.AppendUint64(nil, FileTime(v)))
}

// String returns a Unicode string property.
func String(k Key, v string) Property { return NewProperty(k, TypeUnicode, utf16Bytes(v)) }

// Strings returns a multi-valued Unicode string property.
func Strings(k Key, v ...string) Property {
	values := make([][]byte, len(v))
	for i, s := range v {
		values[i] = utf16Bytes(s)
	}
	return NewMultiProperty(k, TypeUnicode, values...)
}

// Binary returns a binary property.
func Binary(k Key, v []byte) Property { return NewProperty(k, TypeBinary, v) }

// GUIDValue returns a GUID property.
func GUIDValue(k Key, v GUID) Property { return NewProperty(k, TypeGUID, v[:]) }

// ID returns the property ID.
func (p Property) ID() ID { return p.Tag.ID() }

// Type returns the value type.
func (p Property) Type() PropType { return p.Tag.Type() }

// Key returns the name of a named property and the ID of any other.
func (p Property) Key() Key {
	if p.Name != nil {
		return *p.Name
	}
	return p.ID()
}

// Is reports whether the property is the one the key names.
func (p Property) Is(k Key) bool {
	switch k := k.(type) {
	case ID:
		// A named property without an assigned ID must not answer to ID 0.
		return p.ID() == k && (p.Name == nil || k != 0)
	case PropertyName:
		return p.Name != nil && *p.Name == k
	}
	return false
}

// Count returns the number of values: 1 unless the type is multi-valued.
func (p Property) Count() int {
	if p.Type().Multi() {
		return len(p.multi)
	}
	return 1
}

// Lazy reports whether the first value is read when wanted.
func (p Property) Lazy() bool {
	if p.Type().Multi() {
		if len(p.multi) == 0 {
			return false
		}
		_, memory := p.memory(0)
		return !memory
	}
	return p.lazy != nil
}

// Value returns value i as content, to be streamed. It returns nil when there
// is no such value.
func (p Property) Value(i int) item.Content {
	if i < 0 || i >= p.Count() {
		return nil
	}
	if p.Type().Multi() {
		return p.multi[i]
	}
	if p.lazy != nil {
		return p.lazy
	}
	return item.Bytes(p.data)
}

// memory returns value i without any I/O when it is held in memory.
func (p Property) memory(i int) ([]byte, bool) {
	if !p.Type().Multi() {
		return p.data, p.lazy == nil && i == 0
	}
	if i < 0 || i >= len(p.multi) {
		return nil, false
	}
	m, ok := p.multi[i].(memoryContent)
	return m, ok
}

// memoryContent is a value of a multi-valued property held in memory.
// sized is a reader that tells its length, so that it is read into one buffer.
type sized struct{ *bytes.Reader }

func (sized) Close() error { return nil }

type memoryContent []byte

func (m memoryContent) Open() (io.ReadCloser, error) { return sized{bytes.NewReader(m)}, nil }
func (m memoryContent) Size() (int64, error)         { return int64(len(m)), nil }

// ValueSize returns the number of bytes of value i.
func (p Property) ValueSize(i int) (int64, error) {
	c := p.Value(i)
	if c == nil {
		return 0, nil
	}
	return c.Size()
}

// Bytes returns the first value as stored, reading it if need be. It returns
// nil for a multi-valued property with no values.
func (p Property) Bytes() ([]byte, error) { return p.BytesAt(0) }

// BytesAt returns value i as stored, reading it if need be.
func (p Property) BytesAt(i int) ([]byte, error) {
	if b, ok := p.memory(i); ok {
		return b, nil
	}
	c := p.Value(i)
	if c == nil {
		return nil, nil
	}
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var buf bytes.Buffer
	// The size a container declares is not trusted with an allocation.
	if n, err := c.Size(); err == nil && n > 0 {
		buf.Grow(int(min(n, 1<<20)) + bytes.MinRead)
	}
	if _, err := io.Copy(&buf, r); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fixed returns the first value when the type is one of those given and the
// value has at least n bytes.
func (p Property) fixed(n int, types ...PropType) ([]byte, bool) {
	for _, t := range types {
		if p.Type() == t {
			b, err := p.Bytes()
			return b, err == nil && len(b) >= n
		}
	}
	return nil, false
}

// Int16 returns the value of an int16 property.
func (p Property) Int16() (int16, bool) {
	if b, ok := p.fixed(2, TypeInt16); ok {
		return int16(binary.LittleEndian.Uint16(b)), true
	}
	return 0, false
}

// Int32 returns the value of an int32, int16 or error property.
func (p Property) Int32() (int32, bool) {
	if v, ok := p.Int16(); ok {
		return int32(v), true
	}
	if b, ok := p.fixed(4, TypeInt32, TypeError); ok {
		return int32(binary.LittleEndian.Uint32(b)), true
	}
	return 0, false
}

// Int64 returns the value of an int64, int32 or int16 property.
func (p Property) Int64() (int64, bool) {
	if v, ok := p.Int32(); ok {
		return int64(v), true
	}
	if b, ok := p.fixed(8, TypeInt64); ok {
		return int64(binary.LittleEndian.Uint64(b)), true
	}
	return 0, false
}

// Currency returns the count of ten thousandths of a currency property.
func (p Property) Currency() (int64, bool) {
	if b, ok := p.fixed(8, TypeCurrency); ok {
		return int64(binary.LittleEndian.Uint64(b)), true
	}
	return 0, false
}

// Float32 returns the value of a float32 property.
func (p Property) Float32() (float32, bool) {
	if b, ok := p.fixed(4, TypeFloat32); ok {
		return math.Float32frombits(binary.LittleEndian.Uint32(b)), true
	}
	return 0, false
}

// Float64 returns the value of a float64, float32 or floating-time property.
func (p Property) Float64() (float64, bool) {
	if v, ok := p.Float32(); ok {
		return float64(v), true
	}
	if b, ok := p.fixed(8, TypeFloat64, TypeAppTime); ok {
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), true
	}
	return 0, false
}

// Bool returns the value of a boolean property.
func (p Property) Bool() (value, ok bool) {
	b, ok := p.fixed(1, TypeBoolean)
	return ok && b[0] != 0, ok
}

// FileTime returns the ticks of a time property.
func (p Property) FileTime() (uint64, bool) {
	if b, ok := p.fixed(8, TypeTime); ok {
		return binary.LittleEndian.Uint64(b), true
	}
	return 0, false
}

// Time returns the value of a time property in UTC. It reports false for a
// stored zero, which means no time, and for a time after the year 9999.
func (p Property) Time() (time.Time, bool) {
	v, ok := p.FileTime()
	if !ok || v == 0 {
		return time.Time{}, false
	}
	return FromFileTime(v)
}

// GUID returns the value of a GUID property.
func (p Property) GUID() (GUID, bool) {
	if b, ok := p.fixed(16, TypeGUID); ok {
		return GUID(b[:16]), true
	}
	return GUID{}, false
}

// Binary returns the value of a binary property.
func (p Property) Binary() ([]byte, bool) {
	if p.Type() != TypeBinary {
		return nil, false
	}
	b, err := p.Bytes()
	return b, err == nil
}

// Text decodes value i of a string property: UTF-16LE for [TypeUnicode], and
// enc for [TypeString8]. The text ends at its first NUL, which some writers
// store as a terminator.
func (p Property) Text(i int, enc charset.Encoding) (string, bool) {
	if !p.Type().IsString() || i < 0 || i >= p.Count() {
		return "", false
	}
	b, err := p.BytesAt(i)
	if err != nil {
		return "", false
	}
	if p.Type().Element() == TypeUnicode {
		return utf16String(b), true
	}
	return narrowString(b, enc), true
}

// Equal reports whether two properties have the same type, the same identity
// and the same value bytes. It reads lazy values, and is false when one cannot
// be read. Flags are not compared.
func (p Property) Equal(q Property) bool {
	if p.Type() != q.Type() || !p.Is(q.Key()) && p.Tag != q.Tag || p.Count() != q.Count() {
		return false
	}
	for i := range p.Count() {
		a, err := p.BytesAt(i)
		if err != nil {
			return false
		}
		b, err := q.BytesAt(i)
		if err != nil || !bytes.Equal(a, b) {
			return false
		}
	}
	return true
}

// epoch is the number of seconds from 1601 to 1970.
const epoch = 11644473600

// FileTime returns t as a FILETIME: 100 ns ticks since 1601 in UTC. It is 0
// for a time before that.
func FileTime(t time.Time) uint64 {
	s := t.Unix() + epoch
	if s < 0 || s > math.MaxInt64/10_000_000 {
		return 0
	}
	return uint64(s)*10_000_000 + uint64(t.Nanosecond())/100
}

// FromFileTime returns a FILETIME as a time in UTC. It reports false for a
// time after the year 9999.
func FromFileTime(v uint64) (time.Time, bool) {
	t := time.Unix(int64(v/10_000_000)-epoch, int64(v%10_000_000)*100).UTC()
	if t.Year() > 9999 {
		return time.Time{}, false
	}
	return t, true
}

func utf16Bytes(s string) []byte {
	// No code unit takes less than a byte of s, and most take just one.
	b := make([]byte, 2*len(s))
	n := 0
	for i := 0; i < len(s); {
		// Eight ASCII bytes at a time: each is its own code unit.
		if len(s)-i >= 8 {
			c := s[i : i+8]
			x := uint64(c[0]) | uint64(c[1])<<8 | uint64(c[2])<<16 | uint64(c[3])<<24 |
				uint64(c[4])<<32 | uint64(c[5])<<40 | uint64(c[6])<<48 | uint64(c[7])<<56
			if x&0x8080808080808080 == 0 {
				binary.LittleEndian.PutUint64(b[n:], spread(uint32(x)))
				binary.LittleEndian.PutUint64(b[n+8:], spread(uint32(x>>32)))
				i, n = i+8, n+16
				continue
			}
		}
		// ASCII leaves every other byte as it is, at zero.
		if c := s[i]; c < utf8.RuneSelf {
			b[n] = c
			i, n = i+1, n+2
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r >= 0x10000 {
			r -= 0x10000
			binary.LittleEndian.PutUint16(b[n:], uint16(0xD800+r>>10))
			binary.LittleEndian.PutUint16(b[n+2:], uint16(0xDC00+r&0x3FF))
			n += 4
			continue
		}
		binary.LittleEndian.PutUint16(b[n:], uint16(r))
		n += 2
	}
	return b[:n]
}

// spread puts a zero byte after each of four bytes.
func spread(v uint32) uint64 {
	x := uint64(v)
	x = (x | x<<16) & 0x0000ffff0000ffff
	return (x | x<<8) & 0x00ff00ff00ff00ff
}

// narrowString decodes code page text up to its first NUL.
func narrowString(b []byte, enc charset.Encoding) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	s, _ := enc.Decode(b)
	return s
}

// utf16String decodes UTF-16LE up to its first NUL. A last byte without its
// pair is dropped, and unpaired surrogates become U+FFFD.
func utf16String(b []byte) string {
	b = b[:len(b)&^1]
	var out strings.Builder
	out.Grow(len(b) / 2)
	// Characters gather in chunk on their way to out, four at a time while
	// they are ASCII.
	var chunk [128]byte
	n := 0
	for i := 0; i < len(b); {
		if n > len(chunk)-utf8.UTFMax {
			out.Write(chunk[:n])
			n = 0
		}
		if i+8 <= len(b) && n <= len(chunk)-4 {
			v := binary.LittleEndian.Uint64(b[i:])
			// All four are below 0x80 and none is the NUL that ends the text.
			if v&0xFF80FF80FF80FF80 == 0 && (v-0x0001000100010001)&0x8000800080008000 == 0 {
				chunk[n], chunk[n+1], chunk[n+2], chunk[n+3] = byte(v), byte(v>>16), byte(v>>32), byte(v>>48)
				n, i = n+4, i+8
				continue
			}
		}
		r := rune(binary.LittleEndian.Uint16(b[i:]))
		i += 2
		if r == 0 {
			break
		}
		if utf16.IsSurrogate(r) {
			pair := utf8.RuneError
			if i+1 < len(b) {
				pair = utf16.DecodeRune(r, rune(binary.LittleEndian.Uint16(b[i:])))
			}
			if pair != utf8.RuneError {
				i += 2
			}
			r = pair
		}
		n += utf8.EncodeRune(chunk[n:], r)
	}
	out.Write(chunk[:n])
	return out.String()
}

// AppTime returns the value of a floating-time property as a time: days since
// 30 December 1899, with no time zone of its own. It reports false for values
// outside the years 100 to 9999.
func (p Property) AppTime() (time.Time, bool) {
	b, ok := p.fixed(8, TypeAppTime)
	if !ok {
		return time.Time{}, false
	}
	return fromAppTime(math.Float64frombits(binary.LittleEndian.Uint64(b)))
}

func fromAppTime(v float64) (time.Time, bool) {
	// The negation also refuses NaN.
	if !(v > -657435 && v < 2958466) {
		return time.Time{}, false
	}
	// The fraction is the time of day, whatever the sign of the day.
	day, fraction := math.Modf(v)
	ms := int64(math.Round(math.Abs(fraction) * 86_400_000))
	return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(day)).Add(time.Duration(ms) * time.Millisecond), true
}
