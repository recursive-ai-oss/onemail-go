// Package ctxio makes reads stop when a context is done, for the Context forms
// of the calls that open a file.
package ctxio

import (
	"context"
	"io"
	"sync/atomic"
)

// ReaderAt reads from r and fails with the context's error once it is done,
// until it is released. What is opened over it keeps it, and reads on through
// it after the opening call has returned.
type ReaderAt struct {
	r        io.ReaderAt
	ctx      context.Context
	released atomic.Bool
}

// NewReaderAt returns r bound to ctx.
func NewReaderAt(ctx context.Context, r io.ReaderAt) *ReaderAt { return &ReaderAt{r: r, ctx: ctx} }

// ReadAt implements [io.ReaderAt].
func (r *ReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if !r.released.Load() {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
	}
	return r.r.ReadAt(p, off)
}

// Release unbinds the context: it applied to the call that has ended.
func (r *ReaderAt) Release() { r.released.Store(true) }
