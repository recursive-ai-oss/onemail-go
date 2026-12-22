package eml

import (
	"bytes"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

// Whole lines are decoded in one step; the result and the defects have to be
// those of reading byte by byte, which never sees a whole line.
func TestBase64LinesAsBytes(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	atoms := []string{"QUJD", "QUJD", "QUJDREVGR0hJSktM", "\r\n", "\r\n", "\n", "\r", "=", "==", "Q", "R9", " ", "!", "+/+/"}
	for round := range 2000 {
		var b strings.Builder
		for range r.IntN(60) {
			b.WriteString(atoms[r.IntN(len(atoms))])
		}
		in := []byte(b.String())
		slow := NewDecoder(iotest.OneByteReader(bytes.NewReader(in)), EncodingBase64)
		want, err := io.ReadAll(iotest.OneByteReader(slow))
		if err != nil {
			t.Fatal(err)
		}
		// io.ReadAll gives room enough for decoding in place; OneByteReader
		// does not.
		for _, small := range []bool{false, true} {
			fast := NewDecoder(bytes.NewReader(in), EncodingBase64)
			var from io.Reader = fast
			if small {
				from = iotest.OneByteReader(fast)
			}
			got, err := io.ReadAll(from)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) || !slices.Equal(fast.Defects(), slow.Defects()) {
				t.Fatalf("round %d, %q: %q %v, want %q %v", round, in, got, fast.Defects(), want, slow.Defects())
			}
		}
	}
}
