package mbox

import (
	"bytes"
	"errors"
	"io"
)

// window reads a file a piece at a time.
type window struct {
	r     io.ReaderAt
	size  int64
	chunk int
	buf   []byte
	at    int64
}

// bytes returns the n bytes at off, or those there are before the end. They are
// valid until the next call.
func (w *window) bytes(off int64, n int) ([]byte, error) {
	if off >= w.size {
		return nil, nil
	}
	if int64(n) > w.size-off {
		n = int(w.size - off)
	}
	if off < w.at || off+int64(n) > w.at+int64(len(w.buf)) {
		read := int64(max(n, w.chunk))
		read = min(read, w.size-off)
		if int64(cap(w.buf)) < read {
			w.buf = make([]byte, read)
		}
		w.buf, w.at = w.buf[:read], off
		if got, err := w.r.ReadAt(w.buf, off); got < len(w.buf) {
			w.buf = w.buf[:0]
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	i := off - w.at
	return w.buf[i : i+int64(n)], nil
}

// lineEnd returns the position after the line starting at off: past its LF, or
// the end of the file. long reports a line with more than max bytes before its
// line ending; end is then only known if whole is set.
func (w *window) lineEnd(off int64, max int, whole bool) (end int64, long bool, err error) {
	for at := off; at < w.size; {
		b, err := w.peek(at)
		if err != nil {
			return 0, false, err
		}
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			end = at + int64(i) + 1
			n := end - off - 1
			if n > 0 {
				last, err := w.bytes(end-2, 1)
				if err != nil {
					return 0, false, err
				}
				if last[0] == '\r' {
					n--
				}
			}
			return end, n > int64(max), nil
		}
		at += int64(len(b))
		// One byte over may be the CR of the line ending.
		if !whole && at-off > int64(max)+1 {
			return 0, true, nil
		}
	}
	return w.size, w.size-off > int64(max), nil
}

// peek returns what is buffered from off, reading more if nothing is.
func (w *window) peek(off int64) ([]byte, error) {
	if off >= w.at && off < w.at+int64(len(w.buf)) {
		return w.buf[off-w.at:], nil
	}
	return w.bytes(off, w.chunk)
}

var (
	from     = []byte("From ")
	lineFrom = []byte("\nFrom ")
)

// findFrom returns the first line starting "From " at or after pos and before
// limit, or limit.
func (w *window) findFrom(pos, limit int64) (int64, error) {
	if pos == 0 {
		b, err := w.bytes(0, len(from))
		if err != nil {
			return 0, err
		}
		if bytes.Equal(b, from) && limit > 0 {
			return 0, nil
		}
		pos = 1
	}
	for at := pos - 1; at+1 < limit; {
		b, err := w.peek(at)
		if err != nil {
			return 0, err
		}
		if len(b) < len(lineFrom) {
			if b, err = w.bytes(at, w.chunk); err != nil {
				return 0, err
			}
			if len(b) < len(lineFrom) {
				break
			}
		}
		if i := indexLineFrom(b); i >= 0 {
			return min(at+int64(i)+1, limit), nil
		}
		at += int64(len(b) - len(lineFrom) + 1)
	}
	return limit, nil
}

// indexLineFrom is bytes.Index(b, lineFrom). "F" is far rarer in mail than the
// end of a line, so it is looked for first, for as long as that pays.
func indexLineFrom(b []byte) int {
	at, misses := 1, 0
	for at < len(b) {
		i := bytes.IndexByte(b[at:], 'F')
		if i < 0 {
			return -1
		}
		at += i
		if b[at-1] == '\n' && bytes.HasPrefix(b[at:], from) {
			return at - 1
		}
		at++
		if misses++; misses > 8+at/64 {
			// Text full of "F": the general search does better.
			if i := bytes.Index(b[at-1:], lineFrom); i >= 0 {
				return at - 1 + i
			}
			return -1
		}
	}
	return -1
}
