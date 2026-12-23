package tnef

import (
	"bytes"
	"testing"
)

// The checksum is the bytes added up modulo 65536 (MS-OXTNEF section 2.1.3.2).
func TestSumBytes(t *testing.T) {
	b := make([]byte, 5000)
	for i := range b {
		b[i] = 0xff - byte(i%3)
	}
	for _, start := range []int{0, 1, 7} {
		for n := 0; start+n <= len(b); n += 1 + n/64 {
			var want uint16
			for _, c := range b[start : start+n] {
				want += uint16(c)
			}
			if got := sumBytes(b[start : start+n]); got != want {
				t.Fatalf("%d bytes from %d: %d, want %d", n, start, got, want)
			}
		}
	}
}

// Long runs of the largest byte are where a lane would overflow.
func TestSumBytesLong(t *testing.T) {
	for _, n := range []int{4095, 4096, 4097, 8192 + 63, 1<<20 + 5} {
		if got, want := sumBytes(bytes.Repeat([]byte{0xff}, n)), uint16(255*n); got != want {
			t.Errorf("%d bytes: %d, want %d", n, got, want)
		}
	}
}
