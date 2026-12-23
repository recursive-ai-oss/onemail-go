// Package inmem is content held in memory, which a writer of ours can use as it
// is, without opening it and copying it through a Reader.
package inmem

import (
	"bytes"
	"io"
)

// Content is an item.Content over its bytes.
type Content []byte

// Open returns a reader of the bytes.
func (c Content) Open() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(c)), nil }

// Size returns the number of bytes.
func (c Content) Size() (int64, error) { return int64(len(c)), nil }

// Kept is Content that whoever builds a store from it may hold on to until the
// object it is a part of is finished, without a copy: the builder's own caller
// makes the object and finishes it in one call.
type Kept struct{ Content }
