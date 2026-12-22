package rtf

import (
	"encoding/binary"
	"hash/crc32"
	"math"

	"recursiveai.org/go/onemail/item"
)

// CompressionType says how the contents of a compressed RTF stream are stored.
type CompressionType uint32

// The types of MS-OXRTFCP section 2.1.3.1.1, as their four bytes read
// little-endian.
const (
	// Compressed is "LZFu": LZ77 over a 4096-byte dictionary.
	Compressed CompressionType = 0x75465a4c
	// Uncompressed is "MELA": the RTF as it is.
	Uncompressed CompressionType = 0x414c454d
)

const (
	headerSize     = 16
	dictionarySize = 4096
	maxMatch       = 17
)

// The text the dictionary starts with (MS-OXRTFCP section 2.1.2.1).
const prebuffer = "{\\rtf1\\ansi\\mac\\deff0\\deftab720{\\fonttbl;}{\\f0\\fnil \\froman \\fswiss \\fmodern \\fscript " +
	"\\fdecor MS Sans SerifSymbolArialTimes New RomanCourier{\\colortbl\\red0\\green0\\blue0\r\n\\par " +
	"\\pard\\plain\\f0\\fs20\\b\\i\\u\\tab\\tx"

// Header is the 16-byte header of a compressed RTF stream.
type Header struct {
	// CompressedSize counts the bytes after its own field: the other 12 of
	// the header and the contents.
	CompressedSize uint32
	// RawSize is the size of the RTF.
	RawSize uint32
	// Type may be a value this package does not know.
	Type CompressionType
	// CRC is the checksum of the contents, 0 when they are uncompressed.
	CRC uint32
}

// ParseHeader reads the header of a compressed RTF stream. ok is false when
// data is shorter than a header. Nothing is checked.
func ParseHeader(data []byte) (h Header, ok bool) {
	if len(data) < headerSize {
		return Header{}, false
	}
	le := binary.LittleEndian
	return Header{le.Uint32(data), le.Uint32(data[4:]), CompressionType(le.Uint32(data[8:])), le.Uint32(data[12:])}, true
}

// The checksum of MS-OXRTFCP section 2.1.3.2 is CRC-32 starting at zero with
// no final inversion.
func checksum(b []byte) uint32 { return ^crc32.Update(math.MaxUint32, crc32.IEEETable, b) }

// Decompressed is the outcome of [Decompress].
type Decompressed struct {
	// Data is the RTF. It does not share memory with the input.
	Data []byte
	// CRCVerified is true for compressed contents whose checksum matched.
	CRCVerified bool
	Defects     []item.Defect
}

// Decompress expands a compressed RTF stream, the value of
// PidTagRtfCompressed. Damage (a wrong size or checksum, a missing end) is
// reported in Defects and whatever can be read is returned.
//
// The error is [ErrFormat] when data has no header of a known type, and an
// [item.LimitError] when the stream states or holds more than the limits allow;
// Data is then empty and Defects says why. The limits are checked before
// memory is allocated.
func Decompress(data []byte, opts ...Option) (Decompressed, error) {
	o := newOptions(opts)
	d := defects{max: o.limits.MaxDefects}
	var r Decompressed
	fail := func(code item.Code, offset int, err error) (Decompressed, error) {
		d.add(code, offset)
		r.Data, r.Defects = nil, d.list
		return r, err
	}
	h, ok := ParseHeader(data)
	if !ok {
		return fail(DefectHeaderTruncated, len(data), ErrFormat)
	}
	if h.Type != Compressed && h.Type != Uncompressed {
		return fail(DefectUnknownCompressionType, 8, ErrFormat)
	}
	end := len(data)
	if stated := int64(h.CompressedSize) + 4; stated != int64(len(data)) {
		d.add(DefectCompressedSizeMismatch, 0)
		if stated >= headerSize && stated < int64(len(data)) {
			end = int(stated)
		}
	}
	body := data[headerSize:end]
	max := o.limits.MaxDecompressedBytes
	overOutput := &item.LimitError{Limit: "decompressed size", Max: int64(max)}
	if int64(h.RawSize) > int64(max) {
		return fail(DefectOutputLimitExceeded, 4, overOutput)
	}
	if ratio := o.limits.MaxExpansionRatio; float64(h.RawSize) > ratio*float64(len(data)) {
		return fail(DefectExpansionRatioExceeded, 4, &item.LimitError{Limit: "expansion ratio", Max: int64(ratio)})
	}
	if h.Type == Uncompressed {
		if len(body) > max {
			return fail(DefectOutputLimitExceeded, headerSize, overOutput)
		}
		r.Data = append([]byte{}, body...)
	} else {
		var over bool
		// A two-byte reference yields at most 17 bytes, so the header cannot
		// make this reserve more than the input could produce.
		r.Data, over = expand(body, int(min(uint64(h.RawSize), uint64(len(body))*9)), max, &d)
		if over {
			return fail(DefectOutputLimitExceeded, headerSize, overOutput)
		}
		if r.CRCVerified = checksum(body) == h.CRC; !r.CRCVerified {
			d.add(DefectCRCMismatch, 12)
		}
	}
	if uint64(len(r.Data)) != uint64(h.RawSize) {
		d.add(DefectRawSizeMismatch, 4)
	}
	r.Defects = d.list
	return r, nil
}

// expand decodes LZFu contents (MS-OXRTFCP section 2.2). over is true when the
// output would pass max.
func expand(body []byte, sizeHint, max int, d *defects) (out []byte, over bool) {
	var dict [dictionarySize]byte
	copy(dict[:], prebuffer)
	at, filled := len(prebuffer), len(prebuffer)
	out = make([]byte, 0, sizeHint)
	put := func(b byte) {
		out = append(out, b)
		dict[at] = b
		at = (at + 1) % dictionarySize
		if filled < dictionarySize {
			filled++
		}
	}
	beyond := false
	for i := 0; i < len(body); {
		control := body[i]
		i++
		for bit := 0; bit < 8 && i < len(body); bit++ {
			if control&(1<<bit) == 0 {
				if len(out) >= max {
					return out, true
				}
				put(body[i])
				i++
				continue
			}
			if i+2 > len(body) {
				i = len(body)
				break
			}
			word := int(body[i])<<8 | int(body[i+1])
			offset, length := word>>4, word&15+2
			if offset == at {
				return out, false
			}
			if len(out) > max-length {
				return out, true
			}
			if offset >= filled && !beyond {
				beyond = true
				d.add(DefectReferenceBeyondDictionary, headerSize+i)
			}
			i += 2
			for k := range length {
				put(dict[(offset+k)%dictionarySize])
			}
		}
	}
	d.add(DefectMissingEndMarker, headerSize+len(body))
	return out, false
}

// Store wraps RTF in the uncompressed ("MELA") form. The format cannot hold
// more than 4 GiB.
func Store(rtf []byte) []byte {
	out := make([]byte, headerSize, headerSize+len(rtf))
	out = append(out, rtf...)
	putHeader(out, len(rtf), Uncompressed, 0)
	return out
}

func putHeader(out []byte, rawSize int, t CompressionType, crc uint32) {
	le := binary.LittleEndian
	le.PutUint32(out, uint32(len(out)-4))
	le.PutUint32(out[4:], uint32(rawSize))
	le.PutUint32(out[8:], uint32(t))
	le.PutUint32(out[12:], crc)
}

// Compress writes RTF in the compressed ("LZFu") form of MS-OXRTFCP section
// 2.3. The same input always gives the same bytes. The format cannot hold more
// than 4 GiB.
func Compress(rtf []byte) []byte {
	// The dictionary is always the last 4096 bytes of the starting text
	// followed by the input, at the positions modulo 4096.
	src := make([]byte, 0, len(prebuffer)+len(rtf))
	src = append(append(src, prebuffer...), rtf...)
	// Chains of earlier positions that start with the same two bytes.
	var head [1 << 16]int // position + 1
	var prev [dictionarySize]int
	insert := func(p int) {
		if p+1 < len(src) {
			h := int(src[p])<<8 | int(src[p+1])
			prev[p%dictionarySize] = head[h]
			head[h] = p + 1
		}
	}
	for p := range len(prebuffer) {
		insert(p)
	}

	out := make([]byte, headerSize, headerSize+len(rtf)/2+16)
	control, bit := 0, 8
	token := func(reference bool, b ...byte) {
		if bit == 8 {
			control, bit = len(out), 0
			out = append(out, 0)
		}
		if reference {
			out[control] |= 1 << bit
		}
		bit++
		out = append(out, b...)
	}
	reference := func(offset, length int) {
		word := offset%dictionarySize<<4 | (length - 2)
		token(true, byte(word>>8), byte(word))
	}
	for p := len(prebuffer); p < len(src); {
		best, from := 1, 0
		limit := min(maxMatch, len(src)-p)
		if limit >= 2 {
			c := head[int(src[p])<<8|int(src[p+1])] - 1
			for tries := 0; c >= 0 && p-c < dictionarySize && tries < 128; tries++ {
				n := 0
				for n < limit && src[c+n] == src[p+n] {
					n++
				}
				// The older of two equal matches, as the specification's
				// oldest-first search finds.
				if n >= 2 && n >= best {
					best, from = n, c
				}
				next := prev[c%dictionarySize] - 1
				if next >= c {
					break
				}
				c = next
			}
		}
		if best < 2 {
			token(false, src[p])
			best = 1
		} else {
			reference(from, best)
		}
		for range best {
			insert(p)
			p++
		}
	}
	reference(len(src), 2) // a reference to the write position ends the data
	putHeader(out, len(rtf), Compressed, checksum(out[headerSize:]))
	return out
}
