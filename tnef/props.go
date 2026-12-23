package tnef

import (
	"encoding/binary"

	"recursiveai.org/go/onemail/charset"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// The property lists of attMsgProps, attRecipTable and attAttachment
// (MS-OXTNEF section 2.1.3.4).

const windowSize = 4 << 10

// cursor walks a range of the input. It stops for good at the first thing it
// cannot read.
type cursor struct {
	src      source
	pos, end int64
	window   []byte
	at       int64 // position of the window
	err      error // input failed
}

// next returns the next n bytes, or nil when the range has no n more. The
// result is only good until the following call.
func (c *cursor) next(n int64) []byte {
	if c.err != nil || n > c.end-c.pos {
		return nil
	}
	if c.src.mem != nil {
		b := c.src.mem[c.pos : c.pos+n]
		c.pos += n
		return b
	}
	if c.pos < c.at || c.pos+n > c.at+int64(len(c.window)) {
		c.window, c.err = c.src.read(c.pos, max(n, min(windowSize, c.end-c.pos)))
		c.at = c.pos
		if c.err != nil {
			return nil
		}
	}
	b := c.window[c.pos-c.at:][:n]
	c.pos += n
	return b
}

func (c *cursor) u32() (uint32, bool) {
	b := c.next(4)
	if b == nil {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b), true
}

// skip passes over padding, which may be cut off at the end of a list.
func (c *cursor) skip(n int64) { c.pos += min(n, c.end-c.pos) }

func padding(n int64) int64 { return -n & 3 }

// span is a range of the input.
type span struct{ off, n int64 }

// list is one decoded property list.
type list struct {
	props []mapi.Property
	// objects holds the range of each object value, by index in props.
	objects map[int]span
}

type propertyReader struct {
	cfg     *config
	defects *defects
}

// read decodes the list at the cursor. It reports false when the rest of the
// data cannot be read, having recorded why; what was decoded is returned.
func (r *propertyReader) read(c *cursor) (l list, ok bool) {
	start := c.pos
	fail := func(code item.Code) (list, bool) {
		if c.err == nil {
			r.defects.add(code, start)
		}
		return l, false
	}
	count, ok := c.u32()
	if !ok {
		return fail(DefectTruncatedProperties)
	}
	// The count is the input's word, so room is made for a few at most; each
	// property needs eight bytes.
	if n := min(int64(count), int64(r.cfg.limits.MaxProperties), (c.end-c.pos)/8, 32); n > 0 {
		l.props = make([]mapi.Property, 0, n)
	}
	for i := uint32(0); i < count; i++ {
		if len(l.props) >= r.cfg.limits.MaxProperties {
			return fail(DefectLimitReached)
		}
		head := c.next(4)
		if head == nil {
			return fail(DefectTruncatedProperties)
		}
		t := mapi.PropType(binary.LittleEndian.Uint16(head))
		id := mapi.ID(binary.LittleEndian.Uint16(head[2:]))
		var key mapi.Key = id
		if id.Named() {
			name, code := r.name(c)
			if code != "" {
				return fail(code)
			}
			key = name
		}
		element := t.Element()
		var variable bool
		switch element {
		case mapi.TypeString8, mapi.TypeUnicode, mapi.TypeBinary:
			variable = true
		case mapi.TypeObject, mapi.TypeServerID, mapi.TypeRestriction, mapi.TypeRuleAction:
			if t.Multi() {
				return fail(DefectUnknownPropertyType)
			}
			variable = true
		case mapi.TypeNull, mapi.TypeUnspecified:
			if t.Multi() {
				return fail(DefectUnknownPropertyType)
			}
		default:
			if element.FixedSize() == 0 {
				return fail(DefectUnknownPropertyType)
			}
		}
		n := uint32(1)
		if variable || t.Multi() {
			if n, ok = c.u32(); !ok {
				return fail(DefectTruncatedProperties)
			}
		}
		keep := n
		if t.Multi() {
			if int64(n) > int64(r.cfg.limits.MaxValues) {
				return fail(DefectLimitReached)
			}
		} else if n != 1 {
			r.defects.add(DefectValueCount, start)
			keep = min(n, 1)
		}
		// A multivalued property gathers lists; another has one value, kept
		// without them.
		var values []item.Content
		var raws [][]byte
		var value item.Content
		var raw []byte
		multi := t.Multi()
		var object span
		lazy := false
		for j := uint32(0); j < n; j++ {
			size := int64(element.FixedSize())
			if variable {
				v, ok := c.u32()
				if !ok {
					return fail(DefectTruncatedProperties)
				}
				size = int64(v)
			}
			if size > c.end-c.pos {
				return fail(DefectTruncatedProperties)
			}
			wire := size
			if element == mapi.TypeBoolean {
				size, wire = 1, 2
			}
			if j >= keep {
				c.skip(wire + padding(wire))
				continue
			}
			off := c.pos
			if element == mapi.TypeObject {
				object = span{off, size}
			}
			unit := int64(0) // of a string's terminator
			switch element {
			case mapi.TypeString8:
				unit = 1
			case mapi.TypeUnicode:
				unit = 2
			}
			if c.src.mem == nil && size > r.cfg.limits.MaxEagerBytes {
				var tail []byte
				if unit > 0 && size >= unit {
					if tail, c.err = c.src.read(off+size-unit, unit); c.err != nil {
						return l, false
					}
				}
				lazy = true
				content := c.src.content(off, size-r.terminator(tail, unit, start))
				if multi {
					values = append(values, content)
					raws = append(raws, nil)
				} else {
					value = content
				}
				c.pos += size
			} else {
				b := c.next(size)
				if b == nil {
					return fail(DefectTruncatedProperties)
				}
				var tail []byte
				if size >= unit {
					tail = b[size-unit:]
				}
				length := size - r.terminator(tail, unit, start)
				b = b[:length:length]
				if c.src.mem == nil {
					b = append([]byte(nil), b...)
				}
				if multi {
					raws = append(raws, b)
					values = append(values, nil)
				} else {
					raw = b
				}
			}
			c.skip(wire - size + padding(wire))
		}
		var p mapi.Property
		switch {
		case lazy && multi:
			for j := range values {
				if values[j] == nil {
					values[j] = item.Bytes(raws[j])
				}
			}
			p = mapi.NewLazyMultiProperty(key, t, values...)
		case lazy:
			p = mapi.NewLazyProperty(key, t, value)
		case multi:
			p = mapi.NewMultiProperty(key, t, raws...)
		default:
			p = mapi.NewProperty(key, t, raw)
		}
		p.Tag = mapi.MakeTag(id, t)
		if element == mapi.TypeObject {
			if l.objects == nil {
				l.objects = map[int]span{}
			}
			l.objects[len(l.props)] = object
		}
		l.props = append(l.props, p)
	}
	return l, true
}

// terminator returns how much of a string value is its terminator, given the
// last unit bytes of the value; unit is 0 for other types.
func (r *propertyReader) terminator(tail []byte, unit, start int64) int64 {
	if unit == 0 {
		return 0
	}
	if int64(len(tail)) == unit && tail[0] == 0 && tail[unit-1] == 0 {
		return unit
	}
	r.defects.add(DefectUnterminatedString, start)
	return 0
}

func (r *propertyReader) name(c *cursor) (mapi.PropertyName, item.Code) {
	var name mapi.PropertyName
	b := c.next(16)
	if b == nil {
		return name, DefectTruncatedProperties
	}
	copy(name.Set[:], b)
	kind, ok := c.u32()
	if !ok {
		return name, DefectTruncatedProperties
	}
	v, ok := c.u32()
	if !ok {
		return name, DefectTruncatedProperties
	}
	switch kind {
	case 0:
		name.LID = v
	case 1:
		b := c.next(int64(v))
		if b == nil {
			return name, DefectTruncatedProperties
		}
		text, ok := mapi.NewProperty(mapi.ID(0), mapi.TypeUnicode, b).Text(0, charset.UTF8)
		if !ok || text == "" {
			return name, DefectInvalidPropertyName
		}
		name.Name = text
		c.skip(padding(int64(v)))
	default:
		return name, DefectInvalidPropertyName
	}
	return name, ""
}
