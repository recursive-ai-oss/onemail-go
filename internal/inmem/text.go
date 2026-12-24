package inmem

import (
	"io"
	"strings"
)

// Text is an item.Content over a string, for a format that holds its text as
// characters: it is read and given back without being copied into bytes first.
type Text string

// Open returns a reader of the bytes.
func (t Text) Open() (io.ReadCloser, error) { return textReader{strings.NewReader(string(t))}, nil }

// Size returns the number of bytes.
func (t Text) Size() (int64, error) { return int64(len(t)), nil }

type textReader struct{ *strings.Reader }

func (textReader) Close() error { return nil }
