package eml_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
)

// A short message is built and written with a small number of allocations,
// which are a large part of what doing so costs.
func TestSmallMessageAllocations(t *testing.T) {
	draft := eml.Draft{
		From:      []eml.Address{{Name: "Ann Example", Addr: "ann@example.org"}},
		To:        []eml.Address{{Name: "Bob Example", Addr: "bob@example.org"}},
		Subject:   "Minutes",
		Date:      time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC),
		MessageID: "1@example.org",
		Text:      strings.Repeat("A line of ordinary text in a message.\n", 40),
	}
	n := testing.AllocsPerRun(100, func() {
		m, err := draft.Message()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.WriteTo(io.Discard); err != nil {
			t.Fatal(err)
		}
	})
	if n > 24 {
		t.Errorf("%v allocations, want at most 24", n)
	}
}
