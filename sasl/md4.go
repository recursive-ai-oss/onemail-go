package sasl

import (
	"encoding/binary"
	"math/bits"
)

// MD4 returns the MD4 digest of data (RFC 1320). MD4 is broken; it is here
// because NTLM defines a password's hash with it.
func MD4(data []byte) [16]byte {
	s := [4]uint32{0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476}
	var tail [128]byte
	full := len(data) &^ 63
	n := copy(tail[:], data[full:])
	tail[n] = 0x80
	end := 64
	if n >= 56 {
		end = 128
	}
	binary.LittleEndian.PutUint64(tail[end-8:], uint64(len(data))<<3)
	for i := 0; i < full; i += 64 {
		md4Block(&s, data[i:i+64])
	}
	for i := 0; i < end; i += 64 {
		md4Block(&s, tail[i:i+64])
	}
	var out [16]byte
	for i, v := range s {
		binary.LittleEndian.PutUint32(out[4*i:], v)
	}
	return out
}

func md4Block(s *[4]uint32, p []byte) {
	var x [16]uint32
	for i := range x {
		x[i] = binary.LittleEndian.Uint32(p[4*i:])
	}
	a, b, c, d := s[0], s[1], s[2], s[3]
	shifts := [3][4]int{{3, 7, 11, 19}, {3, 5, 9, 13}, {3, 9, 11, 15}}
	order := [3][16]int{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
		{0, 4, 8, 12, 1, 5, 9, 13, 2, 6, 10, 14, 3, 7, 11, 15},
		{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15},
	}
	for round := range 3 {
		for i, k := range order[round] {
			var f uint32
			switch round {
			case 0:
				f = b&c | ^b&d
			case 1:
				f = (b&c | b&d | c&d) + 0x5a827999
			default:
				f = (b ^ c ^ d) + 0x6ed9eba1
			}
			a = bits.RotateLeft32(a+f+x[k], shifts[round][i%4])
			// The four words take turns as the one updated.
			a, b, c, d = d, a, b, c
		}
	}
	s[0] += a
	s[1] += b
	s[2] += c
	s[3] += d
}
