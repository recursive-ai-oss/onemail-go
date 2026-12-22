package olm_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"recursiveai.org/go/onemail/olm"
)

func TestNewFileContextCancelled(t *testing.T) {
	data := archive(t, file{inbox + "1.xml", emails(email("a"))})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := olm.NewFileContext(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
