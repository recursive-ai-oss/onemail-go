package ndb

import (
	"fmt"
	"io"
	"os"
	"sync"

	"recursiveai.org/go/onemail/pst/internal/filelock"
)

// Output is what a Writer writes a new store to; an *os.File is one. The writer
// cuts it to nothing first.
type Output interface {
	io.WriterAt
	Truncate(size int64) error
	// Sync makes everything written so far durable.
	Sync() error
}

// WriterOption sets an option of a Writer.
type WriterOption func(*writerConfig)

type writerConfig struct {
	encryption Encryption
	spool      func() (Spool, error)
	run        int
	// created says that the output is a file that did not exist before.
	created bool
}

// WithEncryption sets how data blocks are obfuscated: none, permute (the
// default, as Outlook writes) or cyclic. It protects nothing.
func WithEncryption(e Encryption) WriterOption {
	return func(c *writerConfig) { c.encryption = e }
}

// WithSpool sets where a writer puts what it cannot keep in memory. The default
// is a temporary file, and memory where none can be made.
func WithSpool(open func() (Spool, error)) WriterOption {
	return func(c *writerConfig) {
		if open != nil {
			c.spool = open
		}
	}
}

// WithSortRun sets how many B-tree entries are sorted in memory at a time.
// The default, and the value for n below 1, is 65,536.
func WithSortRun(n int) WriterOption {
	return func(c *writerConfig) {
		if n > 0 {
			c.run = min(n, 1<<20)
		}
	}
}

// Summary describes a completed file.
type Summary struct {
	FileSize       int64
	Blocks, Nodes  int
	AllocationMaps int
	FreeBytes      int64
}

// writeRun is the most bytes gathered for one write.
const writeRun = 64 << 10

// writeBuffers and sortBuffers keep the memory of finished writers for the next.
var (
	writeBuffers = sync.Pool{New: func() any {
		// Room for a full write and the gap and block that may follow it.
		b := make([]byte, 0, writeRun+8<<10)
		return &b
	}}
	sortBuffers sync.Pool
)

// Writer writes a new Unicode store from front to back: blocks as they are
// made, then the B-trees, the allocation maps and, last of all, the header. A
// file whose writing stops early has no header and no reader takes it.
//
// Its memory does not grow with the number of blocks or nodes. A Writer is not
// safe for concurrent use. After an I/O error every later call returns it.
type Writer struct {
	out    Output
	closer io.Closer
	cfg    writerConfig
	blocks *BlockBuilder

	nextBlock, nextPage uint64
	// pending holds the block identifiers taken and not yet written.
	pending map[BID]struct{}

	cursor int64
	index  int // of the current allocation range
	bits   slotMap
	// free holds the free slots of each finished range.
	free []int

	nodeSort, blockSort sorter
	counters            [32]uint32
	nblocks, nnodes     int

	buf   []byte
	bufAt int64

	err  error
	done bool
}

// CreateFile creates the named file and returns a writer of it that holds it
// open exclusively. A file that exists is not replaced: the error then matches
// fs.ErrExist.
func Create(name string, opts ...WriterOption) (*Writer, error) {
	f, err := filelock.OpenWriter(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, err
	}
	w, err := NewWriter(f, append(opts[:len(opts):len(opts)], func(c *writerConfig) { c.created = true })...)
	if err != nil {
		f.Close()
		os.Remove(name)
		return nil, err
	}
	w.closer = f
	return w, nil
}

// NewWriter returns a writer of a new store on out, which it cuts to nothing.
func NewWriter(out Output, opts ...WriterOption) (*Writer, error) {
	cfg := writerConfig{encryption: EncryptionPermute, spool: newTempSpool, run: 1 << 16}
	for _, o := range opts {
		o(&cfg)
	}
	switch cfg.encryption {
	case EncryptionNone, EncryptionPermute, EncryptionCyclic:
	default:
		return nil, fmt.Errorf("%w: encryption %d", ErrInvalid, cfg.encryption)
	}
	w := &Writer{out: out, cfg: cfg, nextPage: 0x40, pending: map[BID]struct{}{}, index: -1}
	w.buf = (*writeBuffers.Get().(*[]byte))[:0]
	w.nodeSort = sorter{size: nodeEntrySize, run: cfg.run, newSpool: cfg.spool}
	w.blockSort = sorter{size: blockEntrySize, run: cfg.run, newSpool: cfg.spool}
	for i := range w.counters {
		w.counters[i] = 0x400
	}
	w.counters[NIDTypeNormalMessage] = 0x10000
	w.counters[NIDTypeAssocMessage] = 0x8000
	w.blocks = NewBlockBuilder(cfg.encryption, w.takeBID, w.place)
	// A file created just now holds nothing that could be taken for a store.
	// One that is being replaced has its old header gone for good first.
	if !cfg.created {
		if err := out.Truncate(0); err != nil {
			return nil, err
		}
		if err := out.Sync(); err != nil {
			return nil, err
		}
	}
	if err := w.openRange(0); err != nil {
		return nil, err
	}
	return w, nil
}

// Blocks returns the builder whose blocks go into this file.
func (w *Writer) Blocks() *BlockBuilder { return w.blocks }

// NextBlockBID takes a block identifier. Complete refuses the file while an
// identifier taken has no block.
func (w *Writer) NextBlockBID(internal bool) BID { return w.takeBID(internal) }

// BlockCount returns the number of blocks written.
func (w *Writer) BlockCount() int { return w.nblocks }

// Position returns the offset the next block is tried at.
func (w *Writer) Position() int64 { return w.cursor }

// Counter returns the header's node index counter of a node type.
func (w *Writer) Counter(t NIDType) uint32 { return w.counters[t&31] }

// SetCounter sets the node index counter of a type. AddNode raises it as needed.
func (w *Writer) SetCounter(t NIDType, v uint32) { w.counters[t&31] = v }

func (w *Writer) takeBID(internal bool) BID {
	w.nextBlock++
	id := MakeBID(w.nextBlock, internal)
	w.pending[id] = struct{}{}
	return id
}

func (w *Writer) usable() error {
	if w.done {
		return ErrState
	}
	return w.err
}

func (w *Writer) place(b *NewBlock) error {
	if err := w.usable(); err != nil {
		return err
	}
	offset, err := w.alloc(b.Extent(), slotSize)
	if err != nil {
		return err
	}
	var rec [blockEntrySize]byte
	putBlockEntry(rec[:], Block{BID: b.BID, Offset: offset, Size: len(b.Data), Refs: BlockRefs})
	if err := w.blockSort.add(rec[:]); err != nil {
		return w.fail(err)
	}
	if err := w.reserve(offset, b.Extent()); err != nil {
		return err
	}
	w.buf = b.AppendImage(w.buf, offset)
	delete(w.pending, b.BID)
	w.nblocks++
	return nil
}

// AddNode adds an entry to the node B-tree. Nodes may come in any order. A NID
// of zero is refused; one added twice makes Complete refuse the file.
func (w *Writer) AddNode(n Node) error {
	if err := w.usable(); err != nil {
		return err
	}
	if n.NID == 0 {
		return fmt.Errorf("%w: node zero", ErrInvalid)
	}
	var rec [nodeEntrySize]byte
	putNodeEntry(rec[:], n)
	if err := w.nodeSort.add(rec[:]); err != nil {
		return w.fail(err)
	}
	if t := n.NID.Type(); n.NID.Index() > w.counters[t] {
		w.counters[t] = n.NID.Index()
	}
	w.nnodes++
	return nil
}

func (w *Writer) fail(err error) error {
	if w.err == nil {
		w.err = err
	}
	return w.err
}

func (w *Writer) rangeStart() int64 { return firstAMap + int64(w.index)*rangeSize }

// alloc takes n bytes aligned to align, a multiple of the slot size, and marks
// them. What does not fit in the current range starts the next one.
func (w *Writer) alloc(n, align int) (int64, error) {
	at := (w.cursor + int64(align) - 1) / int64(align) * int64(align)
	if at+int64(n) > w.rangeStart()+rangeSize {
		if err := w.closeRange(); err != nil {
			return 0, err
		}
		if err := w.openRange(w.index + 1); err != nil {
			return 0, err
		}
		at = w.cursor
	}
	w.bits.set(int(at-w.rangeStart())/slotSize, (n+slotSize-1)/slotSize)
	w.cursor = at + int64(n)
	return at, nil
}

// reserve readies the write buffer for n bytes at offset.
func (w *Writer) reserve(offset int64, n int) error {
	gap := offset - w.bufAt - int64(len(w.buf))
	if len(w.buf) > 0 && (gap < 0 || gap > 8192 || len(w.buf)+n > writeRun) {
		if err := w.flush(); err != nil {
			return err
		}
	}
	if len(w.buf) == 0 {
		w.bufAt = offset
	} else {
		w.buf = append(w.buf, make([]byte, gap)...)
	}
	return nil
}

func (w *Writer) write(p []byte, offset int64) error {
	if err := w.reserve(offset, len(p)); err != nil {
		return err
	}
	w.buf = append(w.buf, p...)
	return nil
}

func (w *Writer) flush() error {
	if w.err != nil || len(w.buf) == 0 {
		return w.err
	}
	if err := writeAll(w.out, w.buf, w.bufAt); err != nil {
		return w.fail(err)
	}
	w.buf = w.buf[:0]
	return nil
}

// openRange starts allocation range i and writes the pages that stand in for
// the deprecated maps, all ones.
func (w *Writer) openRange(i int) error {
	w.index = i
	w.bits = slotMap{}
	types := mapPages(i)
	start := w.rangeStart()
	w.bits.set(0, len(types)*pageSize/slotSize)
	w.cursor = start + int64(len(types)*pageSize)
	for n, typ := range types[1:] {
		at := start + int64((n+1)*pageSize)
		p := make([]byte, pageSize)
		for j := range p[:pageSize-16] {
			p[j] = 0xff
		}
		sealPage(p, typ, BID(at), at)
		if err := w.write(p, at); err != nil {
			return err
		}
	}
	return nil
}

func (w *Writer) closeRange() error {
	at := w.rangeStart()
	p := make([]byte, pageSize)
	copy(p, w.bits[:])
	sealPage(p, PageAMap, BID(at), at)
	w.free = append(w.free, w.bits.free())
	return w.write(p, at)
}

// treeBuilder writes a B-tree bottom up from entries in key order, holding one
// open page of each level.
type treeBuilder struct {
	w      *Writer
	typ    PageType
	size   int // of a leaf entry
	levels [][]byte
}

func (t *treeBuilder) entrySize(level int) int {
	if level == 0 {
		return t.size
	}
	return indexEntrySize
}

func (t *treeBuilder) add(level int, entry []byte) error {
	if level == len(t.levels) {
		t.levels = append(t.levels, nil)
	}
	if size := t.entrySize(level); len(t.levels[level]) == entryBytes/size*size {
		if _, err := t.emit(level, true); err != nil {
			return err
		}
	}
	t.levels[level] = append(t.levels[level], entry...)
	return nil
}

// emit writes the open page of a level and, unless it is the root, names it in
// the level above.
func (t *treeBuilder) emit(level int, linked bool) (BREF, error) {
	at, err := t.w.alloc(pageSize, pageSize)
	if err != nil {
		return BREF{}, err
	}
	ref := BREF{BID(t.w.nextPage), at}
	t.w.nextPage++
	entries := t.levels[level]
	if err := t.w.write(buildPage(t.typ, level, entries, t.entrySize(level), ref.BID, at), at); err != nil {
		return ref, err
	}
	if !linked {
		return ref, nil
	}
	var up [indexEntrySize]byte
	copy(up[:8], entries)
	le.PutUint64(up[8:], uint64(ref.BID))
	le.PutUint64(up[16:], uint64(at))
	t.levels[level] = entries[:0]
	return ref, t.add(level+1, up[:])
}

func (t *treeBuilder) finish() (BREF, error) {
	if len(t.levels) == 0 {
		t.levels = append(t.levels, nil)
	}
	for level := 0; level < len(t.levels)-1; level++ {
		if _, err := t.emit(level, true); err != nil {
			return BREF{}, err
		}
	}
	return t.emit(len(t.levels)-1, false)
}

func (w *Writer) tree(typ PageType, s *sorter) (BREF, error) {
	t := &treeBuilder{w: w, typ: typ, size: s.size}
	last, first := uint64(0), true
	err := s.merge(func(rec []byte) error {
		key := le.Uint64(rec)
		if !first && key == last {
			return fmt.Errorf("%w: %#x twice in a B-tree", ErrState, key)
		}
		last, first = key, false
		return t.add(0, rec)
	})
	if err != nil {
		return BREF{}, err
	}
	return t.finish()
}

// densityList lists the ranges with the most free space.
func (w *Writer) densityList(id BID) []byte {
	type entry struct{ index, free int }
	var list []entry
	for i, n := range w.free {
		if n == 0 || i >= 1<<20 {
			continue
		}
		at := len(list)
		for at > 0 && list[at-1].free < n {
			at--
		}
		list = append(list, entry{})
		copy(list[at+1:], list[at:])
		list[at] = entry{i, n}
		list = list[:min(len(list), 119)]
	}
	p := make([]byte, pageSize)
	p[0] = 1 // DFL_BACKFILL_COMPLETE
	p[1] = byte(len(list))
	le.PutUint32(p[4:], uint32(w.index))
	for i, e := range list {
		le.PutUint32(p[8+4*i:], uint32(e.index)|uint32(e.free)<<20)
	}
	sealPage(p, PageDensityList, id, densityListAt)
	return p
}

// Complete writes the B-trees, the maps and the header, and makes the file
// durable. A file with a block identifier taken and never written is refused
// with ErrState and stays without a header.
func (w *Writer) Complete() (Summary, error) {
	if err := w.usable(); err != nil {
		return Summary{}, err
	}
	if len(w.pending) > 0 {
		return Summary{}, fmt.Errorf("%w: %d block identifiers have no block", ErrState, len(w.pending))
	}
	s, err := w.complete()
	if err != nil {
		return Summary{}, w.fail(err)
	}
	w.done = true
	return s, nil
}

func (w *Writer) complete() (Summary, error) {
	bbt, err := w.tree(PageBlockBTree, &w.blockSort)
	if err != nil {
		return Summary{}, err
	}
	nbt, err := w.tree(PageNodeBTree, &w.nodeSort)
	if err != nil {
		return Summary{}, err
	}
	if err := w.closeRange(); err != nil {
		return Summary{}, err
	}
	free := int64(0)
	for _, n := range w.free {
		free += int64(n) * slotSize
	}
	if err := w.write(w.densityList(BID(w.nextPage)), densityListAt); err != nil {
		return Summary{}, err
	}
	w.nextPage++
	if err := w.flush(); err != nil {
		return Summary{}, err
	}
	end := w.rangeStart() + rangeSize
	if err := w.out.Truncate(end); err != nil {
		return Summary{}, err
	}
	if err := w.out.Sync(); err != nil {
		return Summary{}, err
	}
	header := buildHeader(&headerFields{
		nextPage:  w.nextPage,
		nextBlock: uint64(MakeBID(w.nextBlock+1, false)),
		unique:    1,
		counters:  w.counters,
		root: Root{
			FileEOF: uint64(end), AMapLast: uint64(w.rangeStart()), AMapFree: uint64(free),
			NodeBTree: nbt, BlockTree: bbt, AMapValid: 2,
		},
		encryption: w.cfg.encryption,
	})
	// The header goes in one write, after everything it refers to is durable.
	if err := writeAll(w.out, header, 0); err != nil {
		return Summary{}, err
	}
	if err := w.out.Sync(); err != nil {
		return Summary{}, err
	}
	return Summary{FileSize: end, Blocks: w.nblocks, Nodes: w.nnodes, AllocationMaps: w.index + 1, FreeBytes: free}, nil
}

// Close removes the writer's temporary files and closes the file CreateFile
// opened. Without Complete the file is left without a header.
func (w *Writer) Close() error {
	err := w.nodeSort.close()
	if e := w.blockSort.close(); err == nil {
		err = e
	}
	if w.closer != nil {
		if e := w.closer.Close(); err == nil {
			err = e
		}
		w.closer = nil
	}
	if w.buf != nil {
		b := w.buf[:0]
		writeBuffers.Put(&b)
		w.buf = nil
	}
	w.done = true
	return err
}
