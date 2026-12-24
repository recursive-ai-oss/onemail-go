package eml

import (
	"encoding/binary"
	"testing"
)

func TestPrintablePrefix(t *testing.T) {
	// Every byte value, at every place, among neighbours that could borrow
	// from a subtraction or carry into one.
	for _, fill := range []byte{' ', '!', 'a', '~'} {
		for at := range 8 {
			for c := range 256 {
				for _, next := range []byte{fill, 0x00, 0x1F, 0x20, 0x7F, 0x80, 0xFF} {
					var b [8]byte
					for i := range b {
						b[i] = fill
					}
					b[at] = byte(c)
					if at < 7 {
						b[at+1] = next
					}
					want := 0
					for want < 8 && b[want] >= 0x20 && b[want] <= 0x7E {
						want++
					}
					if got := printablePrefix(binary.LittleEndian.Uint64(b[:])); got != want {
						t.Fatalf("%q: got %d, want %d", b, got, want)
					}
				}
			}
		}
	}
}
