package msg

import (
	"io"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
)

// streamContent is a value held in a stream of the file.
type streamContent struct{ entry *cfb.Entry }

type streamReader struct{ *io.SectionReader }

func (streamReader) Close() error { return nil }

func (s streamContent) Open() (io.ReadCloser, error) {
	r, err := s.entry.Open()
	if err != nil {
		return nil, err
	}
	return streamReader{r}, nil
}

func (s streamContent) Size() (int64, error) { return s.entry.Size, nil }

// Incomplete reports a stream that damage cut short.
func (s streamContent) Incomplete() bool {
	return s.entry.Damaged && s.entry.Size < s.entry.DeclaredSize
}

// elementContent is one string of a multi-valued property: a stream without the
// terminator that ends it.
type elementContent struct {
	entry *cfb.Entry
	nul   int
}

func (s elementContent) Open() (io.ReadCloser, error) {
	n, err := s.Size()
	if err != nil {
		return nil, err
	}
	r, err := s.entry.Open()
	if err != nil {
		return nil, err
	}
	return streamReader{io.NewSectionReader(r, 0, n)}, nil
}

func (s elementContent) Size() (int64, error) {
	size := s.entry.Size
	if size < int64(s.nul) {
		return size, nil
	}
	r, err := s.entry.Open()
	if err != nil {
		return 0, err
	}
	var tail [2]byte
	if _, err := r.ReadAt(tail[:s.nul], size-int64(s.nul)); err != nil && err != io.EOF {
		return 0, err
	}
	if tail == ([2]byte{}) {
		size -= int64(s.nul)
	}
	return size, nil
}

var empty = item.Bytes(nil)

// read returns the first n bytes of a stream.
func read(e *cfb.Entry, n int64) ([]byte, error) {
	r, err := e.Open()
	if err != nil {
		return nil, err
	}
	b := make([]byte, min(n, e.Size))
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}
