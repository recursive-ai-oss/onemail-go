package ltp

import (
	"bytes"
	"iter"
	"slices"
)

// BTH is a B-tree on a heap (MS-PST section 2.3.2): records of a fixed-size key
// and value, in key order.
type BTH struct {
	h *Heap
	// KeySize is 2, 4, 8 or 16 and ValueSize 1 to 32.
	KeySize, ValueSize int
	// Levels is the number of index levels above the records.
	Levels int
	root   HID
}

// Record is one record of a [BTH]. Keys are little-endian unsigned integers.
// The slices share the heap's bytes and must not be modified.
type Record struct {
	Key, Value []byte
}

const bthHeaderSize = 8

// BTH opens the tree whose header is at id. It returns nil, with a defect, when
// there is no usable tree there.
func (h *Heap) BTH(id HID) (*BTH, error) {
	if !h.ok {
		return nil, nil
	}
	b, ok, err := h.Alloc(id)
	if !ok || err != nil {
		return nil, err
	}
	bad := func() (*BTH, error) {
		h.report(DefectBTHBadHeader, h.offset(id.Block()), uint32(id))
		return nil, nil
	}
	if len(b) != bthHeaderSize || b[0] != ClientBTH {
		return bad()
	}
	t := &BTH{h: h, KeySize: int(b[1]), ValueSize: int(b[2]), Levels: int(b[3]), root: HID(le.Uint32(b[4:]))}
	switch t.KeySize {
	case 2, 4, 8, 16:
	default:
		return bad()
	}
	if t.ValueSize < 1 || t.ValueSize > 32 {
		return bad()
	}
	if t.Levels >= h.limits.MaxBTHDepth {
		h.report(DefectBTHTooDeep, h.offset(id.Block()), uint32(id))
		return nil, nil
	}
	return t, nil
}

// node returns the bytes of a node and the size of its records: a whole number
// of them, whatever the allocation holds.
func (t *BTH) node(id HID, level int) ([]byte, int, error) {
	size := t.KeySize + t.ValueSize
	if level > 0 {
		size = t.KeySize + 4
	}
	b, ok, err := t.h.Alloc(id)
	if !ok || err != nil {
		return nil, size, err
	}
	if rest := len(b) % size; rest != 0 {
		t.h.report(DefectBTHNodeSize, t.h.offset(id.Block()), uint32(id))
		b = b[:len(b)-rest]
	}
	return b, size, nil
}

// compare orders two keys of equal length as little-endian integers.
func compare(a, b []byte) int {
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Records lists the records in key order. A record whose key does not follow
// its predecessor's is left out, with a defect. An error is an I/O failure and
// ends the sequence.
func (t *BTH) Records() iter.Seq2[Record, error] {
	return func(yield func(Record, error) bool) {
		if t.root == 0 {
			return
		}
		type frame struct {
			rest        []byte
			size, level int
		}
		var stack []frame
		var last []byte
		// A node takes two bytes of the heap at least, so a tree cannot have
		// more; nodes named several times must not multiply the work.
		budget := t.h.Len()/2 + 16
		push := func(id HID, level int) bool {
			if budget--; budget < 0 {
				t.h.report(DefectBTHTooManyNodes, -1, uint32(id))
				return false
			}
			b, size, err := t.node(id, level)
			if err != nil {
				yield(Record{}, err)
				return false
			}
			stack = append(stack, frame{b, size, level})
			return true
		}
		if !push(t.root, t.Levels) {
			return
		}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			if len(top.rest) < top.size {
				stack = stack[:len(stack)-1]
				continue
			}
			rec := top.rest[:top.size:top.size]
			top.rest = top.rest[top.size:]
			if top.level > 0 {
				if !push(HID(le.Uint32(rec[t.KeySize:])), top.level-1) {
					return
				}
				continue
			}
			key := rec[:t.KeySize:t.KeySize]
			if last != nil && compare(key, last) <= 0 {
				t.h.report(DefectBTHKeyOrder, -1, le.Uint32(append(slices.Clone(key), 0, 0)))
				continue
			}
			last = key
			if !yield(Record{key, rec[t.KeySize:]}, nil) {
				return
			}
		}
	}
}

// Find returns the value of the record with the key, which must be KeySize
// bytes long.
func (t *BTH) Find(key []byte) ([]byte, bool, error) {
	if len(key) != t.KeySize || t.root == 0 {
		return nil, false, nil
	}
	id := t.root
	for level := t.Levels; ; level-- {
		b, size, err := t.node(id, level)
		if err != nil {
			return nil, false, err
		}
		n := len(b) / size
		if level == 0 {
			for i := range n {
				if rec := b[i*size : (i+1)*size]; bytes.Equal(rec[:t.KeySize], key) {
					return rec[t.KeySize:len(rec):len(rec)], true, nil
				}
			}
			return nil, false, nil
		}
		// The child to follow is the last whose first key is not above.
		next := -1
		for i := range n {
			if compare(b[i*size:i*size+t.KeySize], key) > 0 {
				break
			}
			next = i
		}
		if next < 0 {
			return nil, false, nil
		}
		id = HID(le.Uint32(b[next*size+t.KeySize:]))
	}
}
