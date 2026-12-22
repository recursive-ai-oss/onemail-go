package dbx

import (
	"time"

	"recursiveai.org/go/onemail/item"
)

// Record is what a file holds about one message or folder: numbered fields.
// [Message] and [FolderRecord] name the fields whose meaning is known; a Record
// gives access to all of them. A Record does not change and is safe for
// concurrent use.
type Record struct {
	// Offset is the record's position in its file.
	Offset int64
	// Defects says what was wrong with the record.
	Defects []item.Defect

	entries []byte // four bytes a field: number and flag, then the value
	data    []byte // where the values of fields not held in their entry are
}

// ParseRecord reads a record found anywhere, such as in space a file has freed.
// data starts at the record and offset is the file position data was found at,
// which the record must state about itself. ok is false when data holds no such
// record or its body is over Limits.MaxRecordBytes. The Record refers to data.
func ParseRecord(data []byte, offset int64, opts ...Option) (r *Record, ok bool) {
	limits := newConfig(opts).limits
	if len(data) < recordHeader || !marked(data, offset) {
		return nil, false
	}
	length := int64(le.Uint32(data[4:]))
	if length > int64(limits.MaxRecordBytes) {
		return nil, false
	}
	return newRecord(data[:recordHeader], data[recordHeader:], length, offset), true
}

// marked reports whether the object at b starts with offset, as every object in
// a file starts with its own position.
func marked(b []byte, offset int64) bool {
	return offset >= 0 && offset <= 0xffffffff && le.Uint32(b) == uint32(offset)
}

// newRecord builds a record from its header and as much of its stated body as
// there is.
func newRecord(head, body []byte, length, offset int64) *Record {
	r := &Record{Offset: offset}
	cut := int64(len(body)) < length
	if !cut {
		body = body[:length]
	}
	fields := int(head[10])
	if fields*4 > len(body) {
		fields, cut = len(body)/4, true
	}
	r.entries, r.data = body[:fields*4], body[fields*4:]
	if cut {
		r.Defects = []item.Defect{defect(DefectBadIndexedInfo, offset)}
	}
	return r
}

// Fields returns the numbers of the fields present, in the record's order.
func (r *Record) Fields() []int {
	out := make([]int, 0, len(r.entries)/4)
	for i := 0; i < len(r.entries); i += 4 {
		out = append(out, int(r.entries[i]&0x7f))
	}
	return out
}

// field finds a field. A field held in its entry gives a value and no bytes;
// any other gives the bytes from its offset to the next field's.
func (r *Record) field(number int) (value uint32, raw []byte, ok bool) {
	for i := 0; i < len(r.entries); i += 4 {
		if int(r.entries[i]&0x7f) != number {
			continue
		}
		v := le.Uint32(r.entries[i:]) >> 8
		if r.entries[i]&0x80 != 0 {
			return v, nil, true
		}
		if int(v) >= len(r.data) {
			return 0, nil, false
		}
		end := uint32(len(r.data))
		for j := 0; j < len(r.entries); j += 4 {
			if next := le.Uint32(r.entries[j:]) >> 8; r.entries[j]&0x80 == 0 && next > v && next < end {
				end = next
			}
		}
		return 0, r.data[v:end:end], true
	}
	return 0, nil, false
}

// Int returns a field as a 32-bit integer. ok is false when the record has no
// such field or it is too short to be one.
func (r *Record) Int(field int) (v int32, ok bool) {
	u, raw, ok := r.field(field)
	switch {
	case !ok:
		return 0, false
	case raw == nil:
		return int32(u), true
	case len(raw) < 4:
		return 0, false
	}
	return int32(le.Uint32(raw)), true
}

// Text returns a string field, decoded from windows-1252.
func (r *Record) Text(field int) (s string, ok bool) {
	_, raw, ok := r.field(field)
	if !ok || raw == nil {
		return "", false
	}
	return decodeString(raw), true
}

// Bytes returns a field as stored, with any padding before the next one. It is
// absent for a number held in the field's entry. The caller must not modify it.
func (r *Record) Bytes(field int) (b []byte, ok bool) {
	_, raw, ok := r.field(field)
	return raw, ok && raw != nil
}

// Time returns a Windows FILETIME field in UTC. ok is false when the record has
// no such field, or it holds zero or a time after the year 9999.
func (r *Record) Time(field int) (t time.Time, ok bool) {
	_, raw, ok := r.field(field)
	if !ok || len(raw) < 8 {
		return time.Time{}, false
	}
	t = fileTime(le.Uint64(raw))
	return t, !t.IsZero()
}

// number returns an integer field, or absent.
func (r *Record) number(field, absent int) int {
	if v, ok := r.Int(field); ok {
		return int(v)
	}
	return absent
}

func (r *Record) text(field int) string {
	s, _ := r.Text(field)
	return s
}

func (r *Record) time(field int) time.Time {
	t, _ := r.Time(field)
	return t
}
