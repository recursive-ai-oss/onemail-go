package ltp

import (
	"bytes"
	"errors"
	"io"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Storage says where the bytes of a [Value] are.
type Storage uint8

// The places.
const (
	// Empty: a value of no bytes.
	Empty Storage = iota
	// Inline: in the record or row itself, at most eight bytes.
	Inline
	// InHeap: an allocation of the heap.
	InHeap
	// InSubnode: the data of a subnode.
	InSubnode
)

// String returns "empty", "inline", "heap" or "subnode".
func (s Storage) String() string {
	switch s {
	case Inline:
		return "inline"
	case InHeap:
		return "heap"
	case InSubnode:
		return "subnode"
	}
	return "empty"
}

// ErrUnreadable is returned by [Value.Open] for a value that is damaged and
// cannot be read; the heap's defects say why.
var ErrUnreadable = errors.New("pst: value cannot be read")

// Value refers to the bytes of a property or cell. Nothing is read until it is
// asked for. It is an [item.Content], and is usable while its file is open.
type Value struct {
	heap    *Heap
	storage Storage
	n       uint8
	inline  [8]byte
	hnid    HNID
	// from identifies the property or cell, for defects.
	from uint64
}

var _ item.Content = Value{}

func inline(h *Heap, b []byte) Value {
	v := Value{heap: h, storage: Inline, n: uint8(len(b))}
	copy(v.inline[:], b)
	return v
}

func reference(h *Heap, id HNID) Value {
	switch {
	case id == 0:
		return Value{heap: h}
	case id.IsHID():
		return Value{heap: h, storage: InHeap, hnid: id}
	}
	return Value{heap: h, storage: InSubnode, hnid: id}
}

// Storage returns where the value is.
func (v Value) Storage() Storage { return v.storage }

// HNID returns the address of a value in the heap or a subnode, else 0.
func (v Value) HNID() HNID { return v.hnid }

// Subnode returns the subnode entry of a value stored in one.
func (v Value) Subnode() (ndb.Subnode, bool, error) {
	if v.storage != InSubnode {
		return ndb.Subnode{}, false, nil
	}
	return v.heap.Subnode(ndb.NID(v.hnid))
}

// resolve returns the bytes of a value held here or in the heap, or the data of
// its subnode; ok is false when the value cannot be read.
func (v Value) resolve() (b []byte, d *ndb.Data, ok bool, err error) {
	switch v.storage {
	case Inline:
		return v.inline[:v.n], nil, true, nil
	case InHeap:
		b, ok, err = v.heap.alloc(HID(v.hnid), v.from)
		return b, nil, ok, err
	case InSubnode:
		d, err = v.heap.subnodeData(ndb.NID(v.hnid))
		return nil, d, d != nil, err
	}
	return []byte{}, nil, true, nil
}

// Size returns the length of the value, 0 for one that cannot be read.
func (v Value) Size() (int64, error) {
	b, d, _, err := v.resolve()
	if d != nil {
		return d.Len(), err
	}
	return int64(len(b)), err
}

// Incomplete reports that part of the value is not there, or all of it.
func (v Value) Incomplete() bool {
	_, d, ok, err := v.resolve()
	if !ok || err != nil {
		return true
	}
	return d != nil && d.Incomplete()
}

// memory reads a value held in memory, and tells its length.
type memory struct{ *bytes.Reader }

func (memory) Close() error { return nil }

// Open returns a reader of the value. It returns [ErrUnreadable] when the value
// is damaged.
func (v Value) Open() (io.ReadCloser, error) {
	b, d, ok, err := v.resolve()
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, ErrUnreadable
	case d != nil:
		return d.Open()
	}
	return memory{bytes.NewReader(b)}, nil
}

// Bytes returns the whole value, a copy. It returns nil and no error for a
// value that cannot be read, which the heap's defects explain, and a
// [item.LimitError] for one longer than Limits.MaxValueBytes.
func (v Value) Bytes() ([]byte, error) {
	b, d, ok, err := v.resolve()
	if !ok || err != nil {
		return nil, err
	}
	n := int64(len(b))
	if d != nil {
		n = d.Len()
	}
	if v.heap != nil && n > v.heap.limits.MaxValueBytes {
		return nil, &item.LimitError{Limit: "value size", Max: v.heap.limits.MaxValueBytes}
	}
	if d == nil {
		return append([]byte{}, b...), nil
	}
	out := make([]byte, n)
	if _, err := d.ReadAt(out, 0); err != nil && err != io.EOF {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			v.heap.report(DefectValueUnreadable, -1, uint32(v.hnid))
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

// ReadAt implements io.ReaderAt, to read part of a long value.
func (v Value) ReadAt(p []byte, off int64) (int, error) {
	b, d, ok, err := v.resolve()
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return 0, ErrUnreadable
	case d != nil:
		return d.ReadAt(p, off)
	}
	return bytes.NewReader(b).ReadAt(p, off)
}
