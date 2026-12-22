package mbox

import (
	"context"
	"io"

	"recursiveai.org/go/onemail/internal/ctxio"
)

// DetectVariantContext is [DetectVariant], stopping with the error of ctx when ctx is done.
func DetectVariantContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (Detection, error) {
	bound := ctxio.NewReaderAt(ctx, r)
	d, err := DetectVariant(bound, size, opts...)
	if stopped := ctx.Err(); stopped != nil {
		return Detection{}, stopped
	}
	return d, err
}
