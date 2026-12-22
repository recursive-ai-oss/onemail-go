package eml

import (
	"encoding/binary"
	"testing"
)

func TestAllPrintable(t *testing.T) {
	for at := range 8 {
		for c := range 256 {
			for _, rest := range []byte{' ', 'a', '~'} {
				var b [8]byte
				for i := range b {
					b[i] = rest
				}
				b[at] = byte(c)
				if got := allPrintable(binary.LittleEndian.Uint64(b[:])); got != (c >= 0x20 && c < 0x7F) {
					t.Fatalf("byte %#x at %d among %q: %v", c, at, rest, got)
				}
			}
		}
	}
}
