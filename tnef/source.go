package tnef

import (
	"bytes"
	"encoding/binary"
	"io"

	"recursiveai.org/go/onemail/item"
)

// source is the input: a byte slice, or else a ReaderAt. Every stream, embedded
// ones included, is a range of it, so nothing is copied to nest.
type source struct {
	mem []byte
	r   io.ReaderAt
}

// read returns n bytes at off. The caller has checked the range against the
// size of the input. A slice of memory input is not copied.
func (s source) read(off, n int64) ([]byte, error) {
	if s.mem != nil {
		return s.mem[off : off+n : off+n], nil
	}
	b := make([]byte, n)
	if got, err := s.r.ReadAt(b, off); got < len(b) {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

func (s source) content(off, n int64) item.Content {
	if s.mem != nil {
		return memory(s.mem[off : off+n : off+n])
	}
	return section{s.r, off, n}
}

// memory is content that is part of the input slice, so that it is used where it
// lies instead of being copied.
type memory []byte

func (m memory) Open() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(m)), nil }
func (m memory) Size() (int64, error)         { return int64(len(m)), nil }

type section struct {
	r      io.ReaderAt
	off, n int64
}

func (s section) Open() (io.ReadCloser, error) {
	return io.NopCloser(io.NewSectionReader(s.r, s.off, s.n)), nil
}

func (s section) Size() (int64, error) { return s.n, nil }

// contents hands out content of memory input from blocks, so that each
// attribute does not cost an allocation of its own.
type contents []memory

func (c *contents) of(s source, off, n int64) item.Content {
	if s.mem == nil {
		return s.content(off, n)
	}
	if len(*c) == cap(*c) {
		*c = make(contents, 0, 16)
	}
	*c = append(*c, memory(s.mem[off:off+n:off+n]))
	return &(*c)[len(*c)-1]
}

// inMemory returns the bytes of content that is part of an input slice.
func inMemory(c item.Content) (memory, bool) {
	switch m := c.(type) {
	case memory:
		return m, true
	case *memory:
		return *m, true
	}
	return nil, false
}

// sum returns the checksum of content: its bytes added up modulo 65536
// (MS-OXTNEF section 2.1.3.2), and its length.
func sum(c item.Content) (uint16, int64, error) {
	if m, ok := inMemory(c); ok {
		return sumBytes(m), int64(len(m)), nil
	}
	size, err := c.Size()
	if err != nil {
		return 0, 0, err
	}
	r, err := c.Open()
	if err != nil {
		return 0, 0, err
	}
	defer r.Close()
	var total uint16
	var n int64
	buf := make([]byte, max(min(size, 32<<10), 64))
	for {
		got, err := r.Read(buf)
		total += sumBytes(buf[:got])
		n += int64(got)
		if err == io.EOF {
			return total, n, nil
		}
		if err != nil {
			return 0, 0, err
		}
	}
}

func sumBytes(b []byte) (total uint16) {
	// Eight words a step. all adds up the words as they are, and odd their odd
	// bytes as four 16-bit sums. The sum of the even bytes is what is left of
	// all without the odd ones: exact, also where all has wrapped. A step adds
	// at most 1020 to each sum, so 64 steps fit before they are added up.
	const mask = 0x00ff00ff00ff00ff
	for len(b) >= 64 {
		var all0, all1, odd0, odd1 uint64
		for range min(len(b)/64, 64) {
			w := (*[64]byte)(b)
			x0, x1 := binary.LittleEndian.Uint64(w[0:]), binary.LittleEndian.Uint64(w[8:])
			x2, x3 := binary.LittleEndian.Uint64(w[16:]), binary.LittleEndian.Uint64(w[24:])
			x4, x5 := binary.LittleEndian.Uint64(w[32:]), binary.LittleEndian.Uint64(w[40:])
			x6, x7 := binary.LittleEndian.Uint64(w[48:]), binary.LittleEndian.Uint64(w[56:])
			all0 += x0
			odd0 += x0 >> 8 & mask
			all1 += x1
			odd1 += x1 >> 8 & mask
			all0 += x2
			odd0 += x2 >> 8 & mask
			all1 += x3
			odd1 += x3 >> 8 & mask
			all0 += x4
			odd0 += x4 >> 8 & mask
			all1 += x5
			odd1 += x5 >> 8 & mask
			all0 += x6
			odd0 += x6 >> 8 & mask
			all1 += x7
			odd1 += x7 >> 8 & mask
			b = b[64:]
		}
		for _, lanes := range [...]uint64{all0 - odd0<<8, odd0, all1 - odd1<<8, odd1} {
			total += uint16(lanes) + uint16(lanes>>16) + uint16(lanes>>32) + uint16(lanes>>48)
		}
	}
	for _, c := range b {
		total += uint16(c)
	}
	return total
}

func readAll(c item.Content) ([]byte, error) {
	if m, ok := inMemory(c); ok {
		return m, nil
	}
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var b bytes.Buffer
	_, err = b.ReadFrom(r)
	return b.Bytes(), err
}
