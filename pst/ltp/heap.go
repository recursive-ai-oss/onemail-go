package ltp

import (
	"encoding/binary"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/ndb"
)

var le = binary.LittleEndian

// HID is the address of an allocation in a heap (MS-PST section 2.3.1.1).
type HID uint32

// Type returns the node type bits, zero in a heap address.
func (h HID) Type() ndb.NIDType { return ndb.NIDType(h & 0x1f) }

// Index returns the allocation's number within its block, from 1.
func (h HID) Index() int { return int(h>>5) & 0x7ff }

// Block returns the number of the heap block, from 0.
func (h HID) Block() int { return int(h >> 16) }

// HNID is a [HID] or the [ndb.NID] of a subnode (MS-PST section 2.3.3.2).
type HNID uint32

// IsHID reports whether the value is a heap address.
func (h HNID) IsHID() bool { return h&0x1f == 0 }

// The client signatures of the structures a heap holds (MS-PST section
// 2.3.1.2).
const (
	ClientTableContext    uint8 = 0x7c
	ClientBTH             uint8 = 0xb5
	ClientPropertyContext uint8 = 0xbc
)

const (
	heapSignature = 0xec
	heapHeader    = 12
	// cachedBlocks bounds the heap blocks held.
	cachedBlocks = 16
)

// Heap is the heap on a node: the node's data read as blocks of numbered
// allocations, with the node's subnodes for what does not fit in one.
type Heap struct {
	f      *ndb.File
	limits Limits
	log    defectLog

	data   *ndb.Data
	sub    ndb.BID
	ok     bool
	client uint8
	root   HID

	blocks map[int]heapBlock
	// offsets of the blocks in the file, for defects.
	offsets map[int]int64

	subnodes   ndb.Subnodes
	subsLoaded bool
}

type heapBlock struct {
	data []byte
	// pageMap is the offsets of the allocations and of the end of the last;
	// nil when the block's page map cannot be used.
	pageMap []byte
}

// OpenHeap reads the heap whose data is the block tree data and whose subnode
// tree is sub, as a node or subnode entry gives them. A node that is not a
// usable heap gives a Heap whose OK is false and whose defects say why.
func OpenHeap(f *ndb.File, data, sub ndb.BID, opts ...Option) (*Heap, error) {
	h := newHeap(f, opts)
	h.sub = sub
	d, err := f.Data(data)
	if err != nil {
		return nil, err
	}
	h.data = d
	if d.Len() == 0 {
		h.report(DefectHeapUnreadable, -1, 0)
		return h, nil
	}
	b, err := d.Block(0)
	if err != nil {
		return nil, err
	}
	switch {
	case len(b) < heapHeader:
		h.report(DefectHeapBadHeader, h.offset(0), 0)
	case b[2] != heapSignature:
		h.report(DefectHeapBadSignature, h.offset(0), 0)
	default:
		h.ok, h.client, h.root = true, b[3], HID(le.Uint32(b[4:]))
	}
	return h, nil
}

// OpenNode reads the heap on a node of the node B-tree.
func OpenNode(f *ndb.File, id ndb.NID, opts ...Option) (*Heap, error) {
	n, ok, err := f.Node(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		h := newHeap(f, opts)
		h.data = &ndb.Data{}
		h.report(DefectNodeNotFound, -1, uint32(id))
		return h, nil
	}
	return OpenHeap(f, n.Data, n.Sub, opts...)
}

func newHeap(f *ndb.File, opts []Option) *Heap {
	l := newLimits(opts)
	return &Heap{f: f, limits: l, log: defectLog{max: l.MaxDefects}}
}

// OK reports whether the node holds a heap.
func (h *Heap) OK() bool { return h.ok }

// File returns the file the heap is in.
func (h *Heap) File() *ndb.File { return h.f }

// Client returns the signature of the structure the heap holds.
func (h *Heap) Client() uint8 { return h.client }

// Root returns the address of the heap's main structure.
func (h *Heap) Root() HID { return h.root }

// Blocks returns the number of data blocks of the heap.
func (h *Heap) Blocks() int { return h.data.Blocks() }

// Len returns the length of the heap's data.
func (h *Heap) Len() int64 { return h.data.Len() }

// Defects returns what has been found wrong so far.
func (h *Heap) Defects() []item.Defect { return slices.Clone(h.log.list) }

func (h *Heap) report(c item.Code, offset int64, ref uint32) {
	h.log.add(item.Defect{Family: Family, Code: c, Offset: offset}, ref, 0)
}

// offset returns the file position of the node's first data block, or -1: the
// place a defect of the heap is given.
func (h *Heap) offset(block int) int64 {
	if o, ok := h.offsets[block]; ok {
		return o
	}
	o := int64(-1)
	if id, ok := h.data.BlockID(block); ok {
		if b, ok, err := h.f.Block(id); ok && err == nil {
			o = b.Offset
		}
	}
	if h.offsets == nil || len(h.offsets) >= cachedBlocks {
		h.offsets = make(map[int]int64)
	}
	h.offsets[block] = o
	return o
}

func (h *Heap) block(i int) (heapBlock, error) {
	if b, ok := h.blocks[i]; ok {
		return b, nil
	}
	data, err := h.data.Block(i)
	if err != nil {
		return heapBlock{}, err
	}
	b := heapBlock{data: data}
	if len(data) == 0 {
		h.report(DefectHeapBlockMissing, -1, uint32(i))
	} else if b.pageMap = pageMap(data, i); b.pageMap == nil {
		h.report(DefectHeapPageMapInvalid, h.offset(i), uint32(i))
	}
	if h.blocks == nil || len(h.blocks) >= cachedBlocks {
		h.blocks = make(map[int]heapBlock)
	}
	h.blocks[i] = b
	return b, nil
}

// blockHeader returns the size of the header of heap block i: the first has the
// heap header, and every 128th from the ninth a map of fill levels (MS-PST
// section 2.3.1.4).
func blockHeader(i int) int {
	switch {
	case i == 0:
		return heapHeader
	case i >= 8 && (i-8)%128 == 0:
		return 66
	}
	return 2
}

func pageMap(data []byte, i int) []byte {
	if len(data) < 2 {
		return nil
	}
	at := int(le.Uint16(data))
	if at < blockHeader(i) || at > len(data)-4 {
		return nil
	}
	n := int(le.Uint16(data[at:]))
	if n > (len(data)-at-4)/2-1 {
		return nil
	}
	return data[at+4 : at+4+2*(n+1)]
}

// Alloc returns the bytes of an allocation. ok is false, with a defect, when
// the address does not name one. The caller must not modify the result.
func (h *Heap) Alloc(id HID) (b []byte, ok bool, err error) {
	return h.alloc(id, 0)
}

// alloc is Alloc for the property or cell from, so that each one naming a bad
// address is reported.
func (h *Heap) alloc(id HID, from uint64) (b []byte, ok bool, err error) {
	if !h.ok {
		return nil, false, nil
	}
	if id.Type() != 0 || id.Index() == 0 {
		h.invalidHID(h.offset(0), id, from)
		return nil, false, nil
	}
	if id.Block() >= h.data.Blocks() {
		h.report(DefectHeapBlockMissing, -1, uint32(id.Block()))
		return nil, false, nil
	}
	block, err := h.block(id.Block())
	if err != nil || block.pageMap == nil {
		return nil, false, err
	}
	i := id.Index()
	if 2*i+2 <= len(block.pageMap) {
		start, end := int(le.Uint16(block.pageMap[2*i-2:])), int(le.Uint16(block.pageMap[2*i:]))
		if start >= blockHeader(id.Block()) && start <= end && end <= int(le.Uint16(block.data)) {
			return block.data[start:end:end], true, nil
		}
	}
	h.invalidHID(h.offset(id.Block()), id, from)
	return nil, false, nil
}

func (h *Heap) invalidHID(offset int64, id HID, from uint64) {
	h.log.add(item.Defect{Family: Family, Code: DefectHIDInvalid, Offset: offset}, uint32(id), from)
}

// Subnodes returns the entries of the node's subnode tree.
func (h *Heap) Subnodes() (ndb.Subnodes, error) {
	if !h.subsLoaded {
		s, err := h.f.Subnodes(h.sub)
		if err != nil {
			return nil, err
		}
		if h.sub != 0 && len(s) == 0 {
			h.report(DefectSubnodesUnreadable, -1, 0)
		}
		h.subnodes, h.subsLoaded = s, true
	}
	return h.subnodes, nil
}

// Subnode looks up one subnode, reporting a defect when it is not there.
func (h *Heap) Subnode(id ndb.NID) (ndb.Subnode, bool, error) {
	s, err := h.Subnodes()
	if err != nil {
		return ndb.Subnode{}, false, err
	}
	e, ok := s.Find(id)
	if !ok {
		h.report(DefectSubnodeMissing, -1, uint32(id))
	}
	return e, ok, nil
}

// subnodeData returns the data of a subnode, or nil with a defect when it is
// missing or not all of it can be read.
func (h *Heap) subnodeData(id ndb.NID) (*ndb.Data, error) {
	e, ok, err := h.Subnode(id)
	if !ok || err != nil {
		return nil, err
	}
	d, err := h.f.Data(e.Data)
	if err != nil {
		return nil, err
	}
	bad := e.Data != 0 && d.Blocks() == 0
	for i := range d.Blocks() {
		bad = bad || d.BlockSize(i) == 0
	}
	if bad {
		h.report(DefectValueUnreadable, -1, uint32(id))
		return nil, nil
	}
	return d, nil
}
