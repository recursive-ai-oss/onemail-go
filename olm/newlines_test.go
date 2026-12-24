package olm

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// A CR and the LF after it may arrive in different reads.
func TestNewlinesAcrossReads(t *testing.T) {
	for _, in := range []string{"", "plain", "a\r\nb", "a\rb", "\n\n", "\r\r\n\n", "a\r", "\r\nlong enough to need no change\r\n"} {
		want := strings.ReplaceAll(strings.ReplaceAll(in, "\r\n", "\n"), "\r", "\n")
		for _, r := range []io.Reader{strings.NewReader(in), iotest.OneByteReader(strings.NewReader(in)), iotest.HalfReader(strings.NewReader(in)), iotest.DataErrReader(strings.NewReader(in))} {
			got, err := io.ReadAll(&newlines{r: r})
			if err != nil || string(got) != want {
				t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
			}
		}
	}
}
