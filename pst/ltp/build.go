package ltp

import (
	"bytes"
	"fmt"
	"slices"
	"sync"

	"recursiveai.org/go/onemail/pst/ndb"
)

// Limits of a heap (MS-PST sections 2.3.1 and 2.6.2.1.2).
const (
	// MaxAllocation is the longest allocation of a heap; longer values go to
	// subnodes.
	MaxAllocation  = 3580
	heapBlockData  = 8192 - 16
	heapAllocs     = 2047
	heapMaxBlocks  = 1 << 16
	fillPerBitmap  = 128
	firstBitmap    = 8
	bitmapInterval = 128
)

// HeapBuilder writes a heap on a node. Blocks are written as they fill, so a
// long heap is not held in memory: only the first block, the blocks that carry
// fill levels and those holding a pinned allocation wait for Finish.
type HeapBuilder struct {
	client uint8
	root   HID
	tree   *ndb.TreeWriter

	cur     *openBlock
	blocks  int // number of the current block, plus one
	waiting []*openBlock
	// fill is the fill level of every finished block.
	fill []uint8
	done bool
	// A heap with no tree is only laid out, for the length it would have.
	length int64

	few struct {
		waiting [2]*openBlock
		fill    [8]uint8
	}
}

type openBlock struct {
	data   []byte
	ends   []uint16
	slot   int // place in the data tree
	index  int
	pinned bool
	first  [32]uint16
}

// NewHeapBuilder returns a builder of a heap with the client signature, its
// blocks made by b.
func NewHeapBuilder(b *ndb.BlockBuilder, client uint8) *HeapBuilder {
	return &HeapBuilder{client: client, tree: b.Tree()}
}

// SetRoot names the heap's main structure in its header.
func (h *HeapBuilder) SetRoot(id HID) { h.root = id }

// Alloc copies b, of 1 to 3,580 bytes, into the heap and returns its address.
func (h *HeapBuilder) Alloc(b []byte) (HID, error) {
	id, p, err := h.alloc(len(b))
	if err != nil {
		return 0, err
	}
	copy(p, b)
	return id, nil
}

// Pin allocates n zero bytes that may be filled in at any time until Finish,
// through the slice returned.
func (h *HeapBuilder) Pin(n int) (HID, []byte, error) {
	id, p, err := h.alloc(n)
	if err != nil {
		return 0, nil, err
	}
	h.cur.pinned = true
	return id, p, nil
}

func (h *HeapBuilder) alloc(n int) (HID, []byte, error) {
	if h.done {
		return 0, nil, ndb.ErrState
	}
	if n < 1 || n > MaxAllocation {
		return 0, nil, fmt.Errorf("%w: a heap allocation of %d bytes", ndb.ErrInvalid, n)
	}
	b := h.cur
	// The page map follows the last allocation at an even offset: two counts
	// and one offset more than there are allocations.
	if b == nil || len(b.ends) >= heapAllocs || (len(b.data)+n+1)&^1+4+2*(len(b.ends)+2) > heapBlockData {
		if err := h.open(); err != nil {
			return 0, nil, err
		}
		b = h.cur
	}
	start := len(b.data)
	b.data = b.data[:start+n]
	b.ends = append(b.ends, uint16(len(b.data)))
	return HID(uint32(b.index)<<16 | uint32(len(b.ends))<<5), b.data[start:], nil
}

// blockBuffers holds zeroed buffers for heap blocks. A store holds many small
// heaps, and each would otherwise cost a block of fresh memory.
var blockBuffers = sync.Pool{New: func() any { return new([heapBlockData]byte) }}

// release gives the buffer of a written block back: the writer has its own copy
// of the bytes.
func release(b *openBlock) {
	if cap(b.data) == heapBlockData {
		clear(b.data)
		blockBuffers.Put((*[heapBlockData]byte)(b.data[:heapBlockData]))
	}
	b.data = nil
}

// open seals the current block and starts the next.
func (h *HeapBuilder) open() error {
	if h.blocks >= heapMaxBlocks {
		return fmt.Errorf("%w: a heap of more than %d blocks", ndb.ErrInvalid, heapMaxBlocks)
	}
	if h.cur != nil {
		if err := h.seal(true); err != nil {
			return err
		}
	}
	i := h.blocks
	b := &openBlock{data: blockBuffers.Get().(*[heapBlockData]byte)[:blockHeader(i)], index: i}
	b.ends = b.first[:0]
	if h.fill == nil {
		h.fill, h.waiting = h.few.fill[:0], h.few.waiting[:0]
	}
	if i == 0 || isBitmap(i) {
		b.pinned = true
	}
	h.cur, h.blocks = b, i+1
	return nil
}

func isBitmap(i int) bool { return i >= firstBitmap && (i-firstBitmap)%bitmapInterval == 0 }

// fillLevel rates the free bytes of a block (MS-PST section 2.3.1.2).
func fillLevel(free int) uint8 {
	for level, least := range [...]int{3584, 2560, 2048, 1792, 1536, 1280, 1024, 768, 512, 256, 128, 64, 32, 16, 8} {
		if free >= least {
			return uint8(level)
		}
	}
	return 15
}

// seal appends the current block's page map. A block that is not the last is
// padded to the full length.
func (h *HeapBuilder) seal(more bool) error {
	b := h.cur
	if len(b.data)%2 != 0 {
		b.data = append(b.data, 0)
	}
	at := len(b.data)
	le.PutUint16(b.data, uint16(at))
	b.data = le.AppendUint16(le.AppendUint16(b.data, uint16(len(b.ends))), 0)
	b.data = le.AppendUint16(b.data, uint16(blockHeader(b.index)))
	for _, end := range b.ends {
		b.data = le.AppendUint16(b.data, end)
	}
	h.fill = append(h.fill, fillLevel(heapBlockData-len(b.data)))
	if more {
		n := len(b.data)
		b.data = b.data[:heapBlockData]
		clear(b.data[n:])
	}
	var err error
	if h.tree == nil {
		h.length += int64(len(b.data))
	}
	switch {
	case b.pinned:
		// It may still be written to, also when only laid out.
		if h.tree != nil {
			b.slot, err = h.tree.Reserve()
		}
		if err == nil {
			h.waiting = append(h.waiting, b)
		}
	case h.tree == nil:
		release(b)
	default:
		err = h.tree.Add(b.data)
		release(b)
	}
	h.cur = nil
	return err
}

// Finish writes the blocks still held and the data tree over all of them.
func (h *HeapBuilder) Finish() (ndb.DataInfo, error) {
	if h.done {
		return ndb.DataInfo{}, ndb.ErrState
	}
	if h.cur == nil {
		if err := h.open(); err != nil {
			return ndb.DataInfo{}, err
		}
	}
	if err := h.seal(false); err != nil {
		return ndb.DataInfo{}, err
	}
	h.done = true
	if h.tree == nil {
		for _, b := range h.waiting {
			release(b)
		}
		return ndb.DataInfo{Length: h.length}, nil
	}
	for _, b := range h.waiting {
		switch {
		case b.index == 0:
			b.data[2], b.data[3] = heapSignature, h.client
			le.PutUint32(b.data[4:], uint32(h.root))
			h.levels(b.data[8:12], 0)
		case isBitmap(b.index):
			h.levels(b.data[2:66], b.index)
		}
		if err := h.tree.Fill(b.slot, b.data); err != nil {
			return ndb.DataInfo{}, err
		}
		release(b)
	}
	return h.tree.Finish()
}

// levels writes the fill levels of the blocks from first on, a nibble each, the
// low one first.
func (h *HeapBuilder) levels(out []byte, first int) {
	for i := range 2 * len(out) {
		if first+i < len(h.fill) {
			out[i/2] |= h.fill[first+i] << (4 * (i % 2))
		}
	}
}

// compareKeys orders keys as the little-endian unsigned numbers they are.
func compareKeys(a, b []byte) int {
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] != b[i] {
			return int(a[i]) - int(b[i])
		}
	}
	return 0
}

// BTHBuilder writes a B-tree on a heap from records given in key order,
// holding one open node of each level.
type BTHBuilder struct {
	h                  *HeapBuilder
	keySize, valueSize int
	id                 HID
	header             []byte
	levels             [][]byte
	last               []byte

	few struct {
		levels [3][]byte
		last   [16]byte
	}
}

// NewBTHBuilder starts a tree with keys of 2, 4, 8 or 16 bytes and values of 1
// to 32. Its header is allocated at once.
func NewBTHBuilder(h *HeapBuilder, keySize, valueSize int) (*BTHBuilder, error) {
	switch keySize {
	case 2, 4, 8, 16:
	default:
		return nil, fmt.Errorf("%w: keys of %d bytes", ndb.ErrInvalid, keySize)
	}
	if valueSize < 1 || valueSize > 32 {
		return nil, fmt.Errorf("%w: values of %d bytes", ndb.ErrInvalid, valueSize)
	}
	id, header, err := h.Pin(8)
	if err != nil {
		return nil, err
	}
	t := &BTHBuilder{h: h, keySize: keySize, valueSize: valueSize, id: id, header: header}
	t.levels, t.last = t.few.levels[:0], nil
	return t, nil
}

// HID returns the address of the tree's header.
func (t *BTHBuilder) HID() HID { return t.id }

// Add appends a record. Its key must be above the one before, as a
// little-endian number.
func (t *BTHBuilder) Add(key, value []byte) error {
	if len(key) != t.keySize || len(value) != t.valueSize {
		return fmt.Errorf("%w: a record of %d and %d bytes", ndb.ErrInvalid, len(key), len(value))
	}
	if t.last != nil && compareKeys(key, t.last) <= 0 {
		return fmt.Errorf("%w: keys out of order or repeated", ndb.ErrState)
	}
	if t.last == nil {
		t.last = t.few.last[:0]
	}
	t.last = append(t.last[:0], key...)
	return t.add(0, key, value)
}

func (t *BTHBuilder) add(level int, key, value []byte) error {
	if level == len(t.levels) {
		t.levels = append(t.levels, make([]byte, 0, 32*(len(key)+len(value))))
	}
	size := len(key) + len(value)
	if len(t.levels[level]) == MaxAllocation/size*size {
		if err := t.emit(level); err != nil {
			return err
		}
	}
	t.levels[level] = append(append(t.levels[level], key...), value...)
	return nil
}

// emit allocates the open node of a level and names it in the level above.
func (t *BTHBuilder) emit(level int) error {
	node := t.levels[level]
	id, err := t.h.Alloc(node)
	if err != nil {
		return err
	}
	key := slices.Clone(node[:t.keySize])
	t.levels[level] = node[:0]
	return t.add(level+1, key, le.AppendUint32(nil, uint32(id)))
}

// Finish writes the nodes still open and fills in the header.
func (t *BTHBuilder) Finish() error {
	var root HID
	top := 0
	if len(t.levels) > 0 {
		for ; top < len(t.levels)-1; top++ {
			if err := t.emit(top); err != nil {
				return err
			}
		}
		var err error
		if root, err = t.h.Alloc(t.levels[top]); err != nil {
			return err
		}
	}
	t.header[0], t.header[1], t.header[2], t.header[3] = ClientBTH, byte(t.keySize), byte(t.valueSize), byte(top)
	le.PutUint32(t.header[4:], uint32(root))
	return nil
}

// BTH writes a tree of the records, in any order, and returns the address of
// its header. A repeated key is refused.
func (h *HeapBuilder) BTH(keySize, valueSize int, records []Record) (HID, error) {
	t, err := NewBTHBuilder(h, keySize, valueSize)
	if err != nil {
		return 0, err
	}
	for _, r := range records {
		if len(r.Key) != keySize {
			return 0, fmt.Errorf("%w: a key of %d bytes", ndb.ErrInvalid, len(r.Key))
		}
	}
	records = slices.Clone(records)
	slices.SortFunc(records, func(a, b Record) int { return compareKeys(a.Key, b.Key) })
	for i, r := range records {
		if i > 0 && bytes.Equal(r.Key, records[i-1].Key) {
			return 0, fmt.Errorf("%w: a repeated key", ndb.ErrState)
		}
		if err := t.Add(r.Key, r.Value); err != nil {
			return 0, err
		}
	}
	return t.id, t.Finish()
}
