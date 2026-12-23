package mapi

import (
	"bytes"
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

// The encoder takes ASCII eight bytes at a time, so every kind of byte is tried
// at every place around such a run.
func TestUTF16BytesAgainstStandardEncoder(t *testing.T) {
	pieces := []string{"a", "\x00", "\x7f", "é", "€", "\U0001F600", "\x80", "\xc3", "\xed\xa0\x80", "plain text"}
	for range 20000 {
		var s string
		for range rand.IntN(40) {
			if rand.IntN(3) == 0 {
				s += pieces[rand.IntN(len(pieces))]
			} else {
				s += "x"
			}
		}
		var want []byte
		for _, u := range utf16.Encode([]rune(s)) {
			want = binary.LittleEndian.AppendUint16(want, u)
		}
		if got := utf16Bytes(s); !bytes.Equal(got, want) {
			t.Fatalf("%q: %x, want %x", s, got, want)
		}
	}
}
