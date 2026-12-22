package olm

import (
	"context"
	"io"
	"os"

	"recursiveai.org/go/onemail/internal/ctxio"
)

// OpenContext is [Open], stopping with the error of ctx when ctx is done while
// the archive is being opened, which with [WithRecovery] may read all of it.
// ctx does not apply to reading the archive afterwards.
func OpenContext(ctx context.Context, name string, opts ...Option) (*Archive, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		var a *Archive
		if a, err = NewFileContext(ctx, f, info.Size(), opts...); err == nil {
			a.file, a.name = f, name
			return a, nil
		}
	}
	f.Close()
	return nil, err
}

// NewFileContext is [NewFile], stopping with the error of ctx as [OpenContext]
// does.
func NewFileContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*Archive, error) {
	bound := ctxio.NewReaderAt(ctx, r)
	a, err := NewFile(bound, size, opts...)
	bound.Release()
	if stopped := ctx.Err(); stopped != nil {
		return nil, stopped
	}
	return a, err
}
