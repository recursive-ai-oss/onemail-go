package ndb

import (
	"errors"

	"recursiveai.org/go/onemail/pst/internal/filelock"
)

// Errors of the writing side.
var (
	// ErrInvalid is returned for an argument that cannot be written: a block or
	// value of a size the format does not allow, a repeated identifier, an
	// option out of range.
	ErrInvalid = errors.New("pst: invalid argument")
	// ErrState is returned for an operation that is not allowed now: a write
	// after the file is complete, or completing a file that has identifiers
	// taken and never written.
	ErrState = errors.New("pst: operation not allowed now")
	// ErrLocked is returned when another writer has the file open, or, on
	// opening to write, when a reader has it.
	ErrLocked = filelock.ErrLocked
)

// pageSize is the size of a page of the layout this package writes.
const pageSize = 512

// sealPage fills in the trailer of a page at offset (MS-PST section 2.2.2.7.1).
// Allocation pages have no signature and their offset for an identifier.
func sealPage(p []byte, typ PageType, id BID, offset int64) {
	t := p[pageSize-16:]
	t[0], t[1] = byte(typ), byte(typ)
	var sig uint16
	switch typ {
	case PageAMap, PagePageMap, PageFreeMap, PageFreePageMap:
	default:
		sig = Signature(offset, id)
	}
	le.PutUint16(t[2:], sig)
	le.PutUint32(t[4:], CRC(0, p[:pageSize-16]))
	le.PutUint64(t[8:], uint64(id))
}

// Sizes of the entries of B-tree pages (MS-PST section 2.2.2.7.7).
const (
	nodeEntrySize  = 32
	blockEntrySize = 24
	indexEntrySize = 24
	entryBytes     = 488
)

func putNodeEntry(b []byte, n Node) {
	le.PutUint64(b, uint64(n.NID))
	le.PutUint64(b[8:], uint64(n.Data))
	le.PutUint64(b[16:], uint64(n.Sub))
	le.PutUint32(b[24:], uint32(n.Parent))
	le.PutUint32(b[28:], 0)
}

func putBlockEntry(b []byte, e Block) {
	le.PutUint64(b, uint64(e.BID))
	le.PutUint64(b[8:], uint64(e.Offset))
	le.PutUint16(b[16:], uint16(e.Size))
	le.PutUint16(b[18:], e.Refs)
	le.PutUint32(b[20:], 0)
}

// buildPage lays out a B-tree page from entries of size bytes each, packed one
// after another in entries.
func buildPage(typ PageType, level int, entries []byte, size int, id BID, offset int64) []byte {
	p := make([]byte, pageSize)
	copy(p, entries)
	p[488] = byte(len(entries) / size)
	p[489] = byte(entryBytes / size)
	p[490] = byte(size)
	p[491] = byte(level)
	sealPage(p, typ, id, offset)
	return p
}

// headerFields is what a written header says; the rest is fixed.
type headerFields struct {
	nextPage, nextBlock uint64
	unique              uint32
	counters            [32]uint32
	root                Root
	encryption          Encryption
}

// buildHeader lays out the header of a Unicode store (MS-PST section 2.2.2.6).
func buildHeader(h *headerFields) []byte {
	b := make([]byte, headerSizeUnicode)
	copy(b, "!BDN")
	le.PutUint16(b[8:], MagicPST)
	le.PutUint16(b[10:], 23)
	le.PutUint16(b[12:], 19)
	b[14], b[15] = 1, 1
	le.PutUint64(b[32:], h.nextPage)
	le.PutUint32(b[40:], h.unique)
	for i, v := range h.counters {
		le.PutUint32(b[44+4*i:], v)
	}
	r := b[180:252]
	le.PutUint64(r[4:], h.root.FileEOF)
	le.PutUint64(r[12:], h.root.AMapLast)
	le.PutUint64(r[20:], h.root.AMapFree)
	le.PutUint64(r[28:], h.root.PMapFree)
	le.PutUint64(r[36:], uint64(h.root.NodeBTree.BID))
	le.PutUint64(r[44:], uint64(h.root.NodeBTree.Offset))
	le.PutUint64(r[52:], uint64(h.root.BlockTree.BID))
	le.PutUint64(r[60:], uint64(h.root.BlockTree.Offset))
	r[68] = h.root.AMapValid
	// The deprecated maps of the header are all ones.
	for i := 256; i < 512; i++ {
		b[i] = 0xff
	}
	b[512] = 0x80
	b[513] = byte(h.encryption)
	le.PutUint64(b[516:], h.nextBlock)
	le.PutUint32(b[4:], CRC(0, b[8:479]))
	le.PutUint32(b[524:], CRC(0, b[8:524]))
	return b
}

// Allocation maps (MS-PST section 2.2.2.7.2): each covers a range of 496 * 8
// slots of 64 bytes and starts it.
const (
	firstAMap     = 0x4400
	densityListAt = 0x4200
	slotSize      = 64
	rangeSlots    = 496 * 8
	rangeSize     = rangeSlots * slotSize
)

// mapPages returns the types of the pages that start range i, the allocation
// map first.
func mapPages(i int) []PageType {
	p := []PageType{PageAMap}
	if i%8 == 0 {
		p = append(p, PagePageMap)
	}
	if i >= 128 && (i-128)%496 == 0 {
		p = append(p, PageFreeMap)
	}
	if i >= 8192 && (i-8192)%3968 == 0 {
		p = append(p, PageFreePageMap)
	}
	return p
}

// slotMap is the bits of one allocation map, the high bit of each byte first.
type slotMap [496]byte

func (m *slotMap) set(first, n int) {
	for i := first; i < first+n; i++ {
		m[i/8] |= 0x80 >> (i % 8)
	}
}

func (m *slotMap) free() int {
	n := 0
	for _, b := range m {
		for ; b != 0xff; b |= b + 1 {
			n++
		}
	}
	return n
}
