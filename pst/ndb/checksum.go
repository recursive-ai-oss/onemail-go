package ndb

import "hash/crc32"

// CRC returns the checksum of MS-PST section 5.3 over data, continuing from
// seed; a store's checksums start from zero. It is the CRC-32 polynomial of
// IEEE 802.3 without the usual inversions.
func CRC(seed uint32, data []byte) uint32 {
	return ^crc32.Update(^seed, crc32.IEEETable, data)
}

// Signature returns the signature a page or block trailer holds (MS-PST
// section 5.5).
func Signature(offset int64, bid BID) uint16 {
	v := uint32(offset) ^ uint32(bid)
	return uint16(v>>16) ^ uint16(v)
}

// Encode obfuscates data in place as method does when a data block is written.
// bid is the block's identifier, which keys the cyclic method. Other methods
// than permute and cyclic leave data unchanged.
func Encode(data []byte, method Encryption, bid BID) {
	switch method {
	case EncryptionPermute:
		substitute(data, &mpbbR)
	case EncryptionCyclic:
		cyclic(data, uint32(bid))
	}
}

// Decode reverses [Encode].
func Decode(data []byte, method Encryption, bid BID) {
	switch method {
	case EncryptionPermute:
		substitute(data, &mpbbI)
	case EncryptionCyclic:
		cyclic(data, uint32(bid))
	}
}

func substitute(data []byte, table *[256]byte) {
	for len(data) >= 8 {
		d := data[:8]
		d[0], d[1], d[2], d[3] = table[d[0]], table[d[1]], table[d[2]], table[d[3]]
		d[4], d[5], d[6], d[7] = table[d[4]], table[d[5]], table[d[6]], table[d[7]]
		data = data[8:]
	}
	for i, b := range data {
		data[i] = table[b]
	}
}

// cyclic is MS-PST section 5.2, its own inverse.
func cyclic(data []byte, key uint32) {
	w := uint16(key ^ key>>16)
	for i, b := range data {
		lo, hi := byte(w), byte(w>>8)
		b = mpbbR[b+lo]
		b = mpbbS[b+hi]
		b = mpbbI[b-hi]
		data[i] = b - lo
		w++
	}
}
