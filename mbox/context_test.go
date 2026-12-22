package mbox_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/mbox"
)

func TestDetectContextCancelled(t *testing.T) {
	r := strings.NewReader("From a@example.org Mon Jan  5 09:00:00 2026\nSubject: a\n\nbody\n")
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := mbox.DetectVariantContext(ctx, r, r.Size()); err != nil {
		t.Error(err)
	}
	cancel()
	if _, err := mbox.DetectVariantContext(ctx, r, r.Size()); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
