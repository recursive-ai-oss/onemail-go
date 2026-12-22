package charset

import "testing"

// Every code page that names an encoding is the one the encoding reports.
func TestCodePageRoundTrip(t *testing.T) {
	for n := 1; n <= 65001; n++ {
		e, ok := CodePage(n)
		// Some pages are read as another one, as the Encoding Standard has it.
		if !ok || n == 50221 || n == 50222 || n == 858 || n == 28599 || n == 28601 || n == 51949 {
			continue
		}
		if got := e.CodePage(); got != n {
			t.Errorf("CodePage(%d) = %s, which reports %d", n, e, got)
		}
	}
}
