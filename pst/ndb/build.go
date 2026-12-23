package ndb

import (
	"fmt"
	"io"
	"slices"
	"sync"
)

// Limits of the structures a BlockBuilder writes (MS-PST sections 2.2.2.8.3.2
// and 2.2.2.8.3.3).
const (
	maxBlockData   = 8192 - 16
	xblockChildren = (maxBlockData - 8) / 8
	slEntries      = (maxBlockData - 8) / 24
	siEntries      = (maxBlockData - 8) / 16
	// maxDataTree is the most bytes a data tree states: lcbTotal has 32 bits.
	maxDataTree = 1<<32 - 1
)

// NewBlock is a block made to be written to a Unicode store. Everything but the
// signature of its trailer is independent of where it goes.
type NewBlock struct {
	BID BID
	// Data is the block's bytes as stored: a data block's are obfuscated
	// already. It is valid only during the call that hands the block over.
	Data []byte
}

// Extent returns the number of bytes the block occupies.
func (b *NewBlock) Extent() int { return Unicode.BlockExtent(len(b.Data)) }

// AppendImage appends the block as it is stored at offset: data, padding and
// trailer.
func (b *NewBlock) AppendImage(dst []byte, offset int64) []byte {
	start, n := len(dst), b.Extent()
	dst = slices.Grow(dst, n)[:start+n]
	image := dst[start:]
	clear(image[copy(image, b.Data):])
	t := image[n-16:]
	le.PutUint16(t, uint16(len(b.Data)))
	le.PutUint16(t[2:], Signature(offset, b.BID))
	le.PutUint32(t[4:], CRC(0, b.Data))
	le.PutUint64(t[8:], uint64(b.BID))
	return dst
}

// BlockRefs is the reference count of a new block in the block B-tree: the
// entry itself and the one node, subnode or block that names it.
const BlockRefs = 2

// DataInfo describes data written as a tree of blocks.
type DataInfo struct {
	// Root is the data block, or the XBLOCK or XXBLOCK over them; 0 for no data.
	Root BID
	// Length is the number of data bytes and Blocks the number of data blocks.
	Length int64
	Blocks int
}

// BlockBuilder makes the blocks of a Unicode store: data blocks, data trees
// and subnode trees. It does not place them: each is handed to the function it
// was made with, which must copy what it keeps.
type BlockBuilder struct {
	encryption Encryption
	next       func(internal bool) BID
	put        func(*NewBlock) error
	buf        []byte
}

// NewBlockBuilder returns a builder that obfuscates data blocks as encryption
// says, takes identifiers from next and hands blocks to put. A nil next counts
// from 1. Encryption other than none, permute and cyclic is taken for none.
func NewBlockBuilder(encryption Encryption, next func(internal bool) BID, put func(*NewBlock) error) *BlockBuilder {
	if next == nil {
		index := uint64(0)
		next = func(internal bool) BID {
			index++
			return MakeBID(index, internal)
		}
	}
	return &BlockBuilder{encryption: encryption, next: next, put: put}
}

// MakeBID returns the identifier with the given index.
func MakeBID(index uint64, internal bool) BID {
	id := BID(index << 2)
	if internal {
		id |= 2
	}
	return id
}

// data writes a data block under an identifier taken already.
func (b *BlockBuilder) data(id BID, data []byte) error {
	if len(data) == 0 || len(data) > maxBlockData {
		return fmt.Errorf("%w: a block of %d bytes", ErrInvalid, len(data))
	}
	b.buf = append(b.buf[:0], data...)
	Encode(b.buf, b.encryption, id)
	return b.put(&NewBlock{BID: id, Data: b.buf})
}

func (b *BlockBuilder) internal(data []byte) (BID, error) {
	id := b.next(true)
	return id, b.put(&NewBlock{BID: id, Data: data})
}

// Block writes one data block of 1 to 8,176 bytes.
func (b *BlockBuilder) Block(data []byte) (BID, error) {
	if len(data) == 0 || len(data) > maxBlockData {
		return 0, fmt.Errorf("%w: a block of %d bytes", ErrInvalid, len(data))
	}
	id := b.next(false)
	return id, b.data(id, data)
}

// Tree starts a data tree whose data blocks the caller sizes.
func (b *BlockBuilder) Tree() *TreeWriter {
	t := &TreeWriter{b: b}
	t.ids, t.sizes = t.few.ids[:0], t.few.sizes[:0]
	return t
}

// Data writes a run of bytes as a data tree, cut into full blocks.
func (b *BlockBuilder) Data(data []byte) (DataInfo, error) {
	t := b.Tree()
	for len(data) > 0 {
		n := min(len(data), maxBlockData)
		if err := t.Add(data[:n]); err != nil {
			return DataInfo{}, err
		}
		data = data[n:]
	}
	return t.Finish()
}

// WriteData writes what r yields as a data tree, a block at a time.
func (b *BlockBuilder) WriteData(r io.Reader) (DataInfo, error) {
	t := b.Tree()
	// Each block is copied out as it is written, so the buffer can serve the
	// next value.
	held := chunks.Get().(*[maxBlockData]byte)
	defer chunks.Put(held)
	chunk := held[:]
	for {
		n, err := io.ReadFull(r, chunk)
		if n > 0 {
			if err := t.Add(chunk[:n]); err != nil {
				return DataInfo{}, err
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return t.Finish()
		}
		if err != nil {
			return DataInfo{}, err
		}
	}
}

// chunks holds the buffers WriteData reads into.
var chunks = sync.Pool{New: func() any { return new([maxBlockData]byte) }}

// TreeWriter writes a data tree block by block.
type TreeWriter struct {
	b     *BlockBuilder
	ids   []BID
	sizes []uint16
	total int64
	open  int
	done  bool

	// few holds the lists of a short tree.
	few struct {
		ids   [2]BID
		sizes [2]uint16
	}
}

// Add writes the next data block.
func (t *TreeWriter) Add(data []byte) error {
	if len(data) == 0 || len(data) > maxBlockData {
		return fmt.Errorf("%w: a block of %d bytes", ErrInvalid, len(data))
	}
	slot, err := t.Reserve()
	if err != nil {
		return err
	}
	return t.Fill(slot, data)
}

// Reserve takes the next place and identifier for a data block that is written
// later with Fill.
func (t *TreeWriter) Reserve() (int, error) {
	if t.done {
		return 0, ErrState
	}
	if len(t.ids) >= xblockChildren*xblockChildren {
		return 0, fmt.Errorf("%w: too much data for one tree", ErrInvalid)
	}
	t.ids = append(t.ids, t.b.next(false))
	t.sizes = append(t.sizes, 0)
	t.open++
	return len(t.ids) - 1, nil
}

// Fill writes the block reserved as slot.
func (t *TreeWriter) Fill(slot int, data []byte) error {
	if t.done || slot < 0 || slot >= len(t.ids) || t.sizes[slot] != 0 {
		return ErrState
	}
	if t.total+int64(len(data)) > maxDataTree {
		return fmt.Errorf("%w: a data tree of more than 4 GiB", ErrInvalid)
	}
	if err := t.b.data(t.ids[slot], data); err != nil {
		return err
	}
	t.sizes[slot] = uint16(len(data))
	t.total += int64(len(data))
	t.open--
	return nil
}

// Finish writes the blocks above the data blocks. Every reserved block must
// have been filled.
func (t *TreeWriter) Finish() (DataInfo, error) {
	if t.done || t.open != 0 {
		return DataInfo{}, ErrState
	}
	t.done = true
	info := DataInfo{Length: t.total, Blocks: len(t.ids)}
	switch {
	case len(t.ids) == 0:
		return info, nil
	case len(t.ids) == 1:
		info.Root = t.ids[0]
		return info, nil
	}
	var above []BID
	for first := 0; first < len(t.ids); first += xblockChildren {
		last := min(first+xblockChildren, len(t.ids))
		total := 0
		for _, n := range t.sizes[first:last] {
			total += int(n)
		}
		id, err := t.b.index(1, uint32(total), t.ids[first:last])
		if err != nil {
			return DataInfo{}, err
		}
		above = append(above, id)
	}
	if len(above) == 1 {
		info.Root = above[0]
		return info, nil
	}
	var err error
	info.Root, err = t.b.index(2, uint32(t.total), above)
	return info, err
}

// index writes an XBLOCK or XXBLOCK.
func (b *BlockBuilder) index(level byte, total uint32, ids []BID) (BID, error) {
	out := make([]byte, 8+8*len(ids))
	out[0], out[1] = 1, level
	le.PutUint16(out[2:], uint16(len(ids)))
	le.PutUint32(out[4:], total)
	for i, id := range ids {
		le.PutUint64(out[8+8*i:], uint64(id))
	}
	return b.internal(out)
}

// Subnodes writes a subnode tree with the entries in any order and returns its
// root, 0 for none. A repeated NID is refused.
func (b *BlockBuilder) Subnodes(entries []Subnode) (BID, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	if len(entries) > slEntries*siEntries {
		return 0, fmt.Errorf("%w: %d subnodes", ErrInvalid, len(entries))
	}
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(x, y Subnode) int { return int(int64(x.NID) - int64(y.NID)) })
	for i := 1; i < len(sorted); i++ {
		if sorted[i].NID == sorted[i-1].NID {
			return 0, fmt.Errorf("%w: subnode %#x twice", ErrInvalid, uint32(sorted[i].NID))
		}
	}
	var index []byte
	var root BID
	for first := 0; first < len(sorted); first += slEntries {
		part := sorted[first:min(first+slEntries, len(sorted))]
		out := make([]byte, 8+24*len(part))
		out[0] = 2
		le.PutUint16(out[2:], uint16(len(part)))
		for i, e := range part {
			le.PutUint64(out[8+24*i:], uint64(e.NID))
			le.PutUint64(out[16+24*i:], uint64(e.Data))
			le.PutUint64(out[24+24*i:], uint64(e.Sub))
		}
		id, err := b.internal(out)
		if err != nil {
			return 0, err
		}
		root = id
		index = le.AppendUint64(le.AppendUint64(index, uint64(part[0].NID)), uint64(id))
	}
	if len(sorted) <= slEntries {
		return root, nil
	}
	out := []byte{2, 1, 0, 0, 0, 0, 0, 0}
	le.PutUint16(out[2:], uint16(len(index)/16))
	return b.internal(append(out, index...))
}
