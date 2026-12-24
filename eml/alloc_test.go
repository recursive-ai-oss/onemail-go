package eml_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
)

// A short message is built and written with a small number of allocations,
// which are a large part of what doing so costs. The second one needs encoded
// words and quoted-printable.
func TestSmallMessageAllocations(t *testing.T) {
	for _, c := range []struct {
		name, author, subject, line string
		most                        float64
	}{
		{"plain", "Ann Example", "Minutes", "A line of ordinary text in a message.\n", 18},
		{"encoded", "Ann Exämple", "Café minutes of the naïve committee", "A line of ordinary text in a café.\n", 20},
	} {
		draft := eml.Draft{
			From:      []eml.Address{{Name: c.author, Addr: "ann@example.org"}},
			To:        []eml.Address{{Name: "Bob Example", Addr: "bob@example.org"}},
			Subject:   c.subject,
			Date:      time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC),
			MessageID: "1@example.org",
			Text:      strings.Repeat(c.line, 40),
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
		t.Log(c.name, n)
		if n > c.most {
			t.Errorf("%s: %v allocations, want at most %v", c.name, n, c.most)
		}
	}
}
