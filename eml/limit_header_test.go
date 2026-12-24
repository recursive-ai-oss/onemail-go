package eml_test

import (
	"testing"

	"recursiveai.org/go/onemail/eml"
)

// A header block or field of exactly the limit is whole; one byte more is cut
// and reported.
func TestHeaderByteLimitsExact(t *testing.T) {
	const first, second = "Subject: one\r\n", "X-Long: two\r\n folded\r\n"
	data := []byte(first + second + "\r\nbody")
	for name, c := range map[string]struct {
		limit int
		set   func(*eml.Limits, int)
	}{
		"block": {len(first + second), func(l *eml.Limits, n int) { l.MaxHeaderBlockBytes = n }},
		"field": {len(second), func(l *eml.Limits, n int) { l.MaxHeaderFieldBytes = n }},
	} {
		for _, less := range []int{0, 1} {
			var l eml.Limits
			c.set(&l, c.limit-less)
			m, err := eml.Parse(data, eml.WithLimits(l))
			if err != nil {
				t.Fatal(err)
			}
			_, kept := m.Root.Header.Lookup("X-Long")
			if kept != (less == 0) || (len(m.Defects()) > 0) != (less == 1) {
				t.Errorf("%s, %d under: kept %v, %v", name, less, kept, m.Defects())
			}
		}
	}
}
