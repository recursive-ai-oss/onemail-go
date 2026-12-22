package mapi

import (
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"testing"
	"unicode/utf16"
)

func TestUTF16StringAgainstStandardDecoder(t *testing.T) {
	units := []uint16{0, 'a', 'b', ' ', 0x7F, 0x80, 0xE9, 0x800, 0x8000, 0x65E5, 0xD83D, 0xDE00, 0xFFFF}
	for range 20000 {
		var in []uint16
		var b []byte
		for range rand.IntN(300) {
			u := uint16('x')
			if rand.IntN(4) == 0 {
				u = units[rand.IntN(len(units))]
			}
			in, b = append(in, u), binary.LittleEndian.AppendUint16(b, u)
		}
		if i := slices.Index(in, 0); i >= 0 {
			in = in[:i]
		}
		if got, want := utf16String(b), string(utf16.Decode(in)); got != want {
			t.Fatalf("%x: %q, want %q", b, got, want)
		}
	}
}
