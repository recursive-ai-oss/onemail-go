package calendar

import (
	"testing"
	"time"
)

// firstOf against the time package, for every month a rule can reach.
func TestFirstOf(t *testing.T) {
	for y := range 10001 {
		for m := 1; m <= 12; m++ {
			want := time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC).Unix()
			at, c := firstOf(y, m)
			if at != want || c != dateOf(want) {
				t.Fatalf("%d-%02d: got %d %+v, want %d %+v", y, m, at, c, want, dateOf(want))
			}
		}
	}
}
