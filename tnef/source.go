package tnef

import (
	"bytes"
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
		return item.Bytes(s.mem[off : off+n : off+n])
	}
	return section{s.r, off, n}
}

type section struct {
	r      io.ReaderAt
	off, n int64
}

func (s section) Open() (io.ReadCloser, error) {
	return io.NopCloser(io.NewSectionReader(s.r, s.off, s.n)), nil
}

func (s section) Size() (int64, error) { return s.n, nil }

// sum returns the checksum of content: its bytes added up modulo 65536
// (MS-OXTNEF section 2.1.3.2), and its length.
func sum(c item.Content) (uint16, int64, error) {
	r, err := c.Open()
	if err != nil {
		return 0, 0, err
	}
	defer r.Close()
	var total uint16
	var n int64
	buf := make([]byte, 32<<10)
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
	for _, c := range b {
		total += uint16(c)
	}
	return total
}

func readAll(c item.Content) ([]byte, error) {
	r, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var b bytes.Buffer
	_, err = b.ReadFrom(r)
	return b.Bytes(), err
}
