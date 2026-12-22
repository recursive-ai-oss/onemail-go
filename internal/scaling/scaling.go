// Package scaling lets a test check that work grows with its input as it
// should, without saying how fast the machine has to be.
package scaling

import (
	"runtime"
	"testing"
	"time"
)

// Factor is how many times larger the full input is than the reduced one.
const Factor = 8

const (
	// Linear work takes Factor times as long on the full input, quadratic work
	// the square of that. The limit lies well away from both.
	limit = 3 * Factor
	// Times under these are mostly noise. Quadratic work on inputs large
	// enough to matter takes far longer than floor.
	floor    = 200 * time.Millisecond
	shortest = 5 * time.Millisecond
)

// Check runs work on a reduced input, with divisor [Factor], and on the full
// one, with divisor 1, and fails when the second takes out of proportion
// longer than the first. Both are measured in the same run, so a slow or busy
// machine slows both; a measurement that fails is taken again.
func Check(t testing.TB, name string, work func(divisor int)) {
	t.Helper()
	timed := func(divisor int) time.Duration {
		runtime.GC()
		start := time.Now()
		work(divisor)
		return time.Since(start)
	}
	small, large := timed(Factor), timed(1)
	for try := 0; large > floor && large > limit*max(small, shortest); try++ {
		if try == 3 {
			t.Errorf("%s: %v for an input %d times one that takes %v", name, large, Factor, small)
			return
		}
		small, large = min(small, timed(Factor)), min(large, timed(1))
	}
	if testing.Verbose() {
		t.Logf("%s: %v, reduced %v", name, large, small)
	}
}
