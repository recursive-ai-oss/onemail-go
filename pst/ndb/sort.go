package ndb

import (
	"bytes"
	"container/heap"
	"io"
	"os"
	"slices"
)

// Spool holds what a writer cannot keep in memory: it is written from the start
// and read back at places. A temporary file is used unless WithSpool says
// otherwise.
type Spool interface {
	io.Writer
	io.ReaderAt
	io.Closer
}

// NewMemorySpool returns a Spool held in memory.
func NewMemorySpool() Spool { return &memorySpool{} }

type memorySpool struct{ b []byte }

func (m *memorySpool) Write(p []byte) (int, error) {
	m.b = append(m.b, p...)
	return len(p), nil
}

func (m *memorySpool) ReadAt(p []byte, off int64) (int, error) {
	return bytes.NewReader(m.b).ReadAt(p, off)
}

func (m *memorySpool) Close() error {
	m.b = nil
	return nil
}

// tempSpool is a temporary file removed on closing.
type tempSpool struct{ *os.File }

func (t tempSpool) Close() error {
	err := t.File.Close()
	if e := os.Remove(t.Name()); err == nil {
		err = e
	}
	return err
}

func newTempSpool() (Spool, error) {
	f, err := os.CreateTemp("", "onemail-pst-*")
	if err != nil {
		// Where there are no files, memory has to do.
		return NewMemorySpool(), nil
	}
	return tempSpool{f}, nil
}

// sorter orders records of size bytes by their first eight, a little-endian
// number, keeping at most run of them in memory.
type sorter struct {
	size, run int
	newSpool  func() (Spool, error)
	buf       []byte
	spool     Spool
	// ends holds the offset in the spool at which each sorted run ends.
	ends []int64
}

func (s *sorter) add(rec []byte) error {
	if len(s.buf) >= s.run*s.size {
		if err := s.flush(); err != nil {
			return err
		}
	}
	if s.buf == nil {
		if b, ok := sortBuffers.Get().(*[]byte); ok {
			s.buf = *b
		}
	}
	s.buf = append(s.buf, rec...)
	return nil
}

func (s *sorter) sorted() []byte {
	recs := make([][]byte, 0, len(s.buf)/s.size)
	for b := s.buf; len(b) > 0; b = b[s.size:] {
		recs = append(recs, b[:s.size])
	}
	slices.SortFunc(recs, func(a, b []byte) int {
		x, y := le.Uint64(a), le.Uint64(b)
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return 0
	})
	out := make([]byte, 0, len(s.buf))
	for _, r := range recs {
		out = append(out, r...)
	}
	return out
}

func (s *sorter) flush() error {
	if s.spool == nil {
		sp, err := s.newSpool()
		if err != nil {
			return err
		}
		s.spool = sp
	}
	if _, err := s.spool.Write(s.sorted()); err != nil {
		return err
	}
	end := int64(len(s.buf))
	if n := len(s.ends); n > 0 {
		end += s.ends[n-1]
	}
	s.ends = append(s.ends, end)
	s.buf = s.buf[:0]
	return nil
}

// runReader reads one sorted run.
type runReader struct {
	r   io.Reader
	rec []byte
}

type runHeap []*runReader

func (h runHeap) Len() int           { return len(h) }
func (h runHeap) Less(i, j int) bool { return le.Uint64(h[i].rec) < le.Uint64(h[j].rec) }
func (h runHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *runHeap) Push(x any)        { *h = append(*h, x.(*runReader)) }
func (h *runHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// merge hands every record to emit in order. It can be called once.
func (s *sorter) merge(emit func(rec []byte) error) error {
	if s.spool == nil {
		for b := s.sorted(); len(b) > 0; b = b[s.size:] {
			if err := emit(b[:s.size]); err != nil {
				return err
			}
		}
		return nil
	}
	if len(s.buf) > 0 {
		if err := s.flush(); err != nil {
			return err
		}
	}
	var h runHeap
	start := int64(0)
	// The read buffers of all runs together stay within a few megabytes.
	size := max(s.size, min(32<<10, (4<<20)/len(s.ends))/s.size*s.size)
	for _, end := range s.ends {
		r := &runReader{r: &chunkReader{r: io.NewSectionReader(s.spool, start, end-start), buf: make([]byte, size)}, rec: make([]byte, s.size)}
		if _, err := io.ReadFull(r.r, r.rec); err != nil {
			return err
		}
		h = append(h, r)
		start = end
	}
	heap.Init(&h)
	for len(h) > 0 {
		r := h[0]
		if err := emit(r.rec); err != nil {
			return err
		}
		switch _, err := io.ReadFull(r.r, r.rec); err {
		case nil:
			heap.Fix(&h, 0)
		case io.EOF:
			heap.Pop(&h)
		default:
			return err
		}
	}
	return nil
}

// chunkReader reads ahead in chunks of the size of buf.
type chunkReader struct {
	r    io.Reader
	buf  []byte
	rest []byte
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(c.rest) == 0 {
		n, err := io.ReadFull(c.r, c.buf)
		if n == 0 {
			return 0, err
		}
		c.rest = c.buf[:n]
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (s *sorter) close() error {
	// A buffer grown for a large store is left to the collector.
	if n := cap(s.buf); n > 0 && n <= 1<<20 {
		b := s.buf[:0]
		sortBuffers.Put(&b)
	}
	s.buf = nil
	if s.spool == nil {
		return nil
	}
	err := s.spool.Close()
	s.spool = nil
	return err
}
