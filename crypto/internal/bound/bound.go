// Package bound sets how much content the layers of a protected message may
// hold together, and holds that content once.
//
// Compressed data lets a short message stand for hundreds of megabytes, so the
// content is bounded in proportion to the message as well as absolutely.
package bound

import (
	"bytes"
	"io"
	"slices"

	"recursiveai.org/go/onemail/eml"
)

const (
	// Floor is the content a message of any size may hold.
	Floor = 32 << 20
	// DefaultRatio is the content allowed for each byte of a protected part
	// beyond Floor. Logs compress 5 to 25 times and pictures of pages about
	// 100 to 200 times; deflate reaches about 1000.
	DefaultRatio = 200
)

// Content returns the most content that the layers found in e may hold
// together: limit, but no more than ratio bytes for each byte of e once that
// is over Floor. A ratio of zero means DefaultRatio, a negative one that only
// limit applies.
func Content(e *eml.Entity, limit int64, ratio int) int64 {
	if ratio < 0 || limit <= Floor {
		return limit
	}
	if ratio == 0 {
		ratio = DefaultRatio
	}
	var n counter
	// An entity that cannot be read fails where its layer is opened.
	_, _ = e.WriteTo(&n)
	if int64(n) > limit/int64(ratio) {
		return limit
	}
	return min(limit, max(Floor, int64(n)*int64(ratio)))
}

type counter int64

func (c *counter) Write(p []byte) (int, error) {
	*c += counter(len(p))
	return len(p), nil
}

// chunkSize is the size of the pieces long content is held in.
const chunkSize = 4 << 20

// Buffer collects content in pieces, so that it is never copied to grow.
// The zero Buffer takes nothing; set Left to the most it may take.
type Buffer struct {
	Left int64
	// Over is the error of a write past Left.
	Over error

	chunks [][]byte
	size   int64
}

// Len is the number of bytes held.
func (b *Buffer) Len() int64 { return b.size }

// Write adds p, or nothing and b.Over if p does not fit.
func (b *Buffer) Write(p []byte) (int, error) {
	if int64(len(p)) > b.Left {
		return 0, b.Over
	}
	b.Left -= int64(len(p))
	b.size += int64(len(p))
	n := len(p)
	for len(p) > 0 {
		last := len(b.chunks) - 1
		if last < 0 || len(b.chunks[last]) == chunkSize {
			var c []byte
			if last >= 0 {
				c = make([]byte, 0, chunkSize)
			}
			b.chunks = append(b.chunks, c)
			last++
		}
		k := min(len(p), chunkSize-len(b.chunks[last]))
		c := b.chunks[last]
		if need := len(c) + k; need > cap(c) {
			// Only the first piece starts small and grows.
			c = append(make([]byte, 0, min(chunkSize, max(need, 2*cap(c), 512))), c...)
		}
		b.chunks[last] = append(c, p[:k]...)
		p = p[k:]
	}
	return n, nil
}

// Bytes returns the content in one piece, not nil. Long content is copied.
func (b *Buffer) Bytes() []byte {
	switch len(b.chunks) {
	case 0:
		return []byte{}
	case 1:
		return b.chunks[0]
	}
	return bytes.Join(b.chunks, nil)
}

// Head returns the first bytes, at least up to n or all there is.
func (b *Buffer) Head() []byte {
	if len(b.chunks) == 0 {
		return nil
	}
	return b.chunks[0]
}

// Pieces returns the content as it is held: nil if there is none.
func (b *Buffer) Pieces() [][]byte {
	if len(b.chunks) == 0 {
		return [][]byte{{}}
	}
	return b.chunks
}

// Section reads b as a section of its own.
func Section(b []byte) *io.SectionReader {
	return io.NewSectionReader(bytes.NewReader(b), 0, int64(len(b)))
}

// Parse reads the pieces, one after the other, as a message that refers to
// them, and returns beside it a reader of the bytes the message was read from.
func Parse(pieces ...[]byte) (*eml.Message, *io.SectionReader, error) {
	if len(pieces) == 1 {
		m, err := eml.Parse(pieces[0])
		return m, Section(pieces[0]), err
	}
	sections := make([]*io.SectionReader, len(pieces))
	for i, p := range pieces {
		sections[i] = Section(p)
	}
	src := Join(sections...)
	m, err := eml.ParseReaderAt(src, src.Size())
	return m, src, err
}

// Join reads the sections one after the other, without copying them.
func Join(sections ...*io.SectionReader) *io.SectionReader {
	j := &joined{}
	var size int64
	for _, s := range sections {
		if s.Size() > 0 {
			j.sections, j.starts = append(j.sections, s), append(j.starts, size)
			size += s.Size()
		}
	}
	return io.NewSectionReader(j, 0, size)
}

type joined struct {
	sections []*io.SectionReader
	starts   []int64
}

func (j *joined) ReadAt(p []byte, off int64) (int, error) {
	i, found := slices.BinarySearch(j.starts, off)
	if !found {
		i--
	}
	n := 0
	for ; n < len(p) && i >= 0 && i < len(j.sections); i++ {
		k, err := j.sections[i].ReadAt(p[n:], off+int64(n)-j.starts[i])
		n += k
		if err != nil && err != io.EOF {
			return n, err
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
