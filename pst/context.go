package pst

import (
	"context"
	"io"

	"recursiveai.org/go/onemail/internal/ctxio"
	"recursiveai.org/go/onemail/pst/internal/filelock"
)

// OpenContext is [Open], stopping with the error of ctx when ctx is done while
// the store is being opened. ctx does not apply to reading the store afterwards.
func OpenContext(ctx context.Context, name string, opts ...Option) (*Store, error) {
	file, err := filelock.OpenReader(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	s, err := NewFileContext(ctx, file, info.Size(), opts...)
	if err != nil {
		file.Close()
		return nil, err
	}
	s.closer = file
	return s, nil
}

// NewFileContext is [NewFile], stopping with the error of ctx as [OpenContext]
// does.
func NewFileContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*Store, error) {
	bound := ctxio.NewReaderAt(ctx, r)
	s, err := NewFile(bound, size, opts...)
	bound.Release()
	if stopped := ctx.Err(); stopped != nil {
		return nil, stopped
	}
	return s, err
}
