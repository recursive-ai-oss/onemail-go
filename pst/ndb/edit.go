package ndb

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sort"
	"strings"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/internal/filelock"
	"recursiveai.org/go/onemail/pst/internal/ndbhook"
)

// Storage is what an [Editor] changes a store in; an *os.File is one.
type Storage interface {
	io.ReaderAt
	Output
}

// Risk is a class of damage or doubt a caller may accept to edit a file that
// would otherwise be refused. Values are bits.
type Risk uint8

// The risks.
const (
	// RiskHeaderChecksum accepts a header whose checksums or sentinel are
	// wrong. The first commit writes a sound header.
	RiskHeaderChecksum Risk = 1 << iota
	// RiskAllocationMaps accepts allocation maps that are marked invalid, are
	// damaged or disagree with the trees. Every map is rebuilt from the two
	// B-trees (MS-PST section 2.6.1.3.7) and written by the first commit.
	RiskAllocationMaps
	// RiskDensityList accepts a damaged density list, which is rebuilt.
	RiskDensityList
	// RiskDamage accepts more defects than the threshold that do not put the
	// trees themselves in doubt.
	RiskDamage
)

// Reason says why a file is refused for editing.
type Reason string

// The reasons.
const (
	ReasonNotAPST            Reason = "not-apst"
	ReasonANSI               Reason = "ansi"
	ReasonOfflineStore       Reason = "offline-store"
	ReasonLargePages         Reason = "large-pages"
	ReasonUnsupportedVersion Reason = "unsupported-version"
	ReasonProtectedContent   Reason = "protected-content"
	ReasonHeaderChecksum     Reason = "header-checksum"
	ReasonAllocationMaps     Reason = "allocation-maps"
	ReasonDensityList        Reason = "density-list"
	ReasonDamage             Reason = "damage"
)

// Refusal is one reason a file is not edited. CanAllow reports that accepting
// the matching [Risk] would let it be.
type Refusal struct {
	Reason   Reason
	CanAllow bool
}

// ErrRefused matches a [*RefusedError].
var ErrRefused = errors.New("pst: the file is not safe to edit")

// RefusedError is returned for a file that is not edited, with every reason
// found. The file has not been changed.
type RefusedError struct{ Refusals []Refusal }

func (e *RefusedError) Error() string {
	s := make([]string, len(e.Refusals))
	for i, r := range e.Refusals {
		s[i] = string(r.Reason)
		if r.CanAllow {
			s[i] += " (can be allowed)"
		}
	}
	return ErrRefused.Error() + ": " + strings.Join(s, ", ")
}

// Is matches [ErrRefused].
func (e *RefusedError) Is(target error) bool { return target == ErrRefused }

// ErrCommitted matches the error of a commit that made the changes the state
// of the file and then failed to finish, as when freed space could not be
// zeroed. The changes must not be made again.
var ErrCommitted = errors.New("pst: the changes are committed, but clean-up failed")

// errPanicked stops an editor that a panic left half-way through writing.
var errPanicked = errors.New("a panic interrupted the writing")

// DefectBlockReferenceCount: a block is named more often than its reference
// count says. An [Editor] never frees it.
const DefectBlockReferenceCount item.Code = "block-reference-count"

// EditOption sets how a store is edited.
type EditOption func(*editConfig)

type editConfig struct {
	allow     Risk
	keep      bool
	threshold int
	read      []Option
}

// AllowRisks accepts the named classes of risk. By default none is accepted.
func AllowRisks(risks ...Risk) EditOption {
	return func(c *editConfig) {
		for _, r := range risks {
			c.allow |= r
		}
	}
}

// KeepFreedData leaves what a commit or rollback frees as it was. By default it
// is overwritten with zeros, after the new state is durable.
func KeepFreedData() EditOption {
	return func(c *editConfig) { c.keep = true }
}

// WithDefectThreshold sets how many defects found while opening are tolerated
// before the file counts as damaged. The default is 0.
func WithDefectThreshold(n int) EditOption {
	return func(c *editConfig) { c.threshold = max(n, 0) }
}

// WithReadOptions sets the limits of reading the file.
func WithReadOptions(opts ...Option) EditOption {
	return func(c *editConfig) { c.read = append(c.read, opts...) }
}

// Editor changes the node database of a Unicode store in place. Changes are
// written to free space as they are made and become the file's state only at
// [Editor.Commit], which switches the header from the old B-trees to the new
// ones in one write. A process or power failure at any point leaves the old
// state or the new one, on the assumption that the 564-byte header write is not
// torn and that Sync is honoured.
//
// What a change frees is not reused before the next commit. An Editor is not
// safe for concurrent use. After a failed write or commit, or a panic of the
// Storage while writing, every later call returns the error, and only Close is
// left to do. A commit that fails after it has taken effect says so with
// [ErrCommitted].
type Editor struct {
	s      Storage
	closer io.Closer
	cfg    editConfig
	view   *File
	blocks *BlockBuilder

	// header is the committed header as stored, which keeps what this package
	// does not interpret.
	header []byte
	damage int // defects found while opening
	nbt    editTree
	bbt    editTree

	maps    []rangeMap
	nranges int // ranges of the committed file
	// length is that of the file, committed the length before the changes,
	// end the header's ibFileEof with the changes and comEnd without.
	length, committed int64
	end, comEnd       int64
	current           int // range allocated from last

	nextBlock, nextPage uint64
	counters            [32]uint32
	pinned              map[uint64]bool
	// pinAll is set when not every reference of the file could be read, so
	// that no block is known to be free of them.
	pinAll bool

	journal []undo
	freed   []extent // blocks released since the last commit
	stale   []extent // committed B-tree pages that have been copied
	rebuild bool     // the maps are to be written whole

	buf  []byte
	err  error
	done bool
}

type extent struct {
	at int64
	n  int
}

type rangeMap struct {
	bits  slotMap
	free  int
	dirty bool
	// noFit is a number of slots known not to be free in one run, or 0.
	noFit int
}

// OpenEditor opens the named store to change it, holding it exclusively. On
// systems with advisory locks only, programs that do not take them are not
// kept out. A file that is not safe to edit gives a [*RefusedError] and is left
// as it was.
func OpenEditor(name string, opts ...EditOption) (*Editor, error) {
	f, err := filelock.OpenWriter(name, os.O_RDWR)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	e, err := NewEditor(f, info.Size(), opts...)
	if err != nil {
		f.Close()
		return nil, err
	}
	e.closer = f
	return e, nil
}

// NewEditor edits the store of size bytes in s. The caller keeps other users of
// s away. Nothing is written before the first change.
func NewEditor(s Storage, size int64, opts ...EditOption) (*Editor, error) {
	e := &Editor{s: s, length: size, committed: size, pinned: map[uint64]bool{}}
	for _, o := range opts {
		o(&e.cfg)
	}
	if err := e.open(); err != nil {
		return nil, err
	}
	return e, nil
}

func refused(reasons ...Reason) error {
	out := &RefusedError{}
	for _, r := range reasons {
		out.Refusals = append(out.Refusals, Refusal{Reason: r})
	}
	return out
}

func (e *Editor) open() error {
	view, err := NewFile(e.s, e.length, e.cfg.read...)
	if errors.Is(err, ErrFormat) {
		head := make([]byte, 4)
		if _, err := e.s.ReadAt(head, 0); err == nil && string(head) == "!BDN" {
			return refused(ReasonUnsupportedVersion)
		}
		return refused(ReasonNotAPST)
	}
	if err != nil {
		return err
	}
	e.view = view
	h := view.header
	var never []Reason
	switch h.Layout {
	case ANSI:
		never = append(never, ReasonANSI)
	case Unicode4K:
		never = append(never, ReasonLargePages)
	}
	switch h.ClientMagic {
	case MagicPST:
	case MagicOST:
		never = append(never, ReasonOfflineStore)
	default:
		never = append(never, ReasonUnsupportedVersion)
	}
	if h.Layout == Unicode && h.Version != 21 && h.Version != 23 {
		never = append(never, ReasonUnsupportedVersion)
	}
	switch h.Encryption {
	case EncryptionNone, EncryptionPermute, EncryptionCyclic:
	default:
		never = append(never, ReasonProtectedContent)
	}
	if len(never) > 0 {
		return refused(never...)
	}

	e.header = make([]byte, headerSizeUnicode)
	if err := view.read(e.header, 0); err != nil {
		return err
	}
	var risks []Refusal
	var needed Risk
	risk := func(r Risk, reason Reason) {
		if needed&r == 0 && e.cfg.allow&r == 0 {
			risks = append(risks, Refusal{reason, true})
		}
		needed |= r
	}
	if !h.PartialCRCValid || !h.FullCRCValid || h.Sentinel != 0x80 {
		risk(RiskHeaderChecksum, ReasonHeaderChecksum)
	}
	// The stated size is not trusted beyond what is there.
	damage := 0
	eof := int64(min(h.Root.FileEOF, uint64(math.MaxInt64)))
	if eof > e.length {
		damage++
		eof = e.length
	}
	if eof < firstAMap+pageSize || (eof-firstAMap)/rangeSize >= 1<<22 {
		return refused(ReasonDamage)
	}
	e.end, e.comEnd = eof, eof
	e.nranges = int((eof - firstAMap + rangeSize - 1) / rangeSize)

	used := make([]slotMap, e.nranges)
	for i := range used {
		used[i].set(0, len(mapPages(i))*pageSize/slotSize)
	}
	w := &check{e: e, used: used}
	ok, err := w.run()
	if err != nil {
		return err
	}
	if !ok {
		return refused(ReasonDamage)
	}

	// The maps.
	rebuild := h.Root.AMapValid != 1 && h.Root.AMapValid != 2
	e.maps = make([]rangeMap, e.nranges)
	total := uint64(0)
	for i := range e.maps {
		at := firstAMap + int64(i)*rangeSize
		m := &e.maps[i]
		page := make([]byte, pageSize)
		if at+pageSize > e.length {
			rebuild = true
			continue
		}
		if err := view.read(page, at); err != nil {
			return err
		}
		p, ok, defects := ParsePage(page, Unicode, at)
		if !ok || p.Type != PageAMap || len(defects) > 0 {
			rebuild = true
			continue
		}
		copy(m.bits[:], page[:len(m.bits)])
		m.free = m.bits.free()
		total += uint64(m.free) * slotSize
		for j, b := range used[i] {
			if b&^m.bits[j] != 0 {
				rebuild = true
			}
		}
	}
	if total != h.Root.AMapFree {
		rebuild = true
	}
	if rebuild {
		risk(RiskAllocationMaps, ReasonAllocationMaps)
		for i := range e.maps {
			e.maps[i] = rangeMap{bits: used[i], free: used[i].free(), dirty: true}
		}
		e.rebuild = true
	} else {
		page := make([]byte, pageSize)
		if err := view.read(page, densityListAt); err != nil {
			return err
		}
		if PageType(page[pageSize-16]) == PageDensityList {
			p, ok, defects := ParsePage(page, Unicode, densityListAt)
			if !ok || len(defects) > 0 || int(p.Body[1]) > (len(p.Body)-20)/4 {
				risk(RiskDensityList, ReasonDensityList)
			}
		}
	}

	for _, d := range view.Defects() {
		switch d.Code {
		case DefectFileSizeMismatch, DefectHeaderPartialCRCMismatch, DefectHeaderFullCRCMismatch,
			DefectBadSentinel, DefectAMapFlagInvalid, DefectAllocationPageInvalid, DefectDensityListInvalid:
		default:
			damage++
		}
	}
	e.damage = damage
	if damage > e.cfg.threshold {
		risk(RiskDamage, ReasonDamage)
	}
	if len(risks) > 0 {
		return &RefusedError{risks}
	}

	// Identifiers go on from above any in use, whatever the header says.
	e.nextBlock = max(h.NextBlockBID>>2, w.maxBlock+1)
	e.nextPage = max(h.NextPageBID, w.maxPage+1)
	if e.nextBlock >= 1<<60 || e.nextPage >= 1<<62 {
		return refused(ReasonDamage)
	}
	e.counters = h.NodeCounters
	e.nbt = editTree{e: e, typ: PageNodeBTree}
	e.bbt = editTree{e: e, typ: PageBlockBTree}
	e.blocks = NewBlockBuilder(h.Encryption, e.takeBID, e.place)
	view.live = e
	return nil
}

// countDamage counts n defects that a layer above found while opening towards
// the threshold, together with those of the node database. Over it, and without
// [RiskDamage] allowed, it returns a [*RefusedError].
func (e *Editor) countDamage(n int) error {
	if n > 0 && e.damage+n > e.cfg.threshold && e.cfg.allow&RiskDamage == 0 {
		return &RefusedError{[]Refusal{{ReasonDamage, true}}}
	}
	return nil
}

func init() {
	ndbhook.CountDamage = func(e any, n int) error { return e.(*Editor).countDamage(n) }
	ndbhook.NoteNID = func(e any, id uint32) { e.(*Editor).noteNID(NID(id)) }
	ndbhook.Stop = func(e any, err error) error { return e.(*Editor).fail(err) }
	ndbhook.ChecksumFailed = func(f any, data, sub uint64) (bool, error) {
		return f.(*File).checksumFailed(BID(data), BID(sub))
	}
	ndbhook.SubnodesWhole = func(f any, id uint64) (bool, error) { return f.(*File).subnodesWhole(BID(id)) }
}

// stopOnPanic is deferred around writing: if a panic of the storage unwinds
// through, it stops the editor, as going on from half a commit could zero what
// is now in use.
func (e *Editor) stopOnPanic() {
	if v := recover(); v != nil {
		e.fail(errPanicked)
		panic(v)
	}
}

// check walks both trees of a file being opened for editing: that they are
// sound enough to be changed, what of the file they use and how often each
// block is named.
type check struct {
	e        *Editor
	used     []slotMap
	bids     []uint64 // the block keys, in order
	refs     []uint16 // and their stated counts
	found    []uint32 // the references seen
	internal []Block
	nodes    []Node
	maxBlock uint64
	maxPage  uint64
}

// use marks the bytes of a page or block, which must lie in the allocated part
// of the file and be nobody else's.
func (c *check) use(at int64, n int) bool {
	if at < firstAMap || at%slotSize != 0 || at > c.e.end-int64(n) {
		return false
	}
	i := int((at - firstAMap) / rangeSize)
	first := int((at - firstAMap) % rangeSize / slotSize)
	count := (n + slotSize - 1) / slotSize
	if i >= len(c.used) || first+count > rangeSlots {
		return false
	}
	m := &c.used[i]
	for s := first; s < first+count; s++ {
		if m[s/8]&(0x80>>(s%8)) != 0 {
			return false
		}
	}
	m.set(first, count)
	return true
}

func (c *check) run() (bool, error) {
	root := c.e.view.header.Root
	ok, err := c.tree(PageBlockBTree, root.BlockTree)
	if !ok || err != nil {
		return ok, err
	}
	if ok, err = c.tree(PageNodeBTree, root.NodeBTree); !ok || err != nil {
		return ok, err
	}
	c.found = make([]uint32, len(c.bids))
	// distrust stops every freeing: something may name blocks that the count
	// of references below does not see.
	distrust := func(offset int64) {
		c.e.pinAll = true
		c.e.view.report(DefectSubnodeBadHeader, offset)
	}
	// tree says that the name stands where an internal block belongs. Readers
	// follow such a block whatever its identifier says, so an external one is
	// not read here and what it names would go uncounted.
	name := func(id BID, tree bool) {
		if id == 0 {
			return
		}
		if tree && !id.IsInternal() {
			distrust(-1)
		}
		// A new block must not take an identifier something already names.
		c.maxBlock = max(c.maxBlock, uint64(id)>>2)
		if i, ok := slices.BinarySearch(c.bids, id.key()); ok {
			c.found[i]++
		} else {
			c.e.view.report(DefectBlockNotFound, -1)
		}
	}
	for _, n := range c.nodes {
		name(n.Data, false)
		name(n.Sub, true)
	}
	for _, b := range c.internal {
		data, err := c.e.view.ReadBlock(b)
		if err != nil {
			return false, err
		}
		leaves, trees, ok := blockRefs(data)
		if !ok {
			distrust(b.Offset)
		}
		for _, id := range leaves {
			name(id, false)
		}
		for _, id := range trees {
			name(id, true)
		}
	}
	for i, n := range c.found {
		if n > 0 && n+1 > uint32(c.refs[i]) {
			c.e.pinned[c.bids[i]] = true
			c.e.view.report(DefectBlockReferenceCount, -1)
		}
	}
	return true, nil
}

// blockRefs lists what an internal block names: the children of a data tree
// block, or the data, subnode and child blocks of a subnode block. trees are
// those of them that must be internal blocks themselves.
func blockRefs(data []byte) (leaves, trees []BID, ok bool) {
	if len(data) < 8 {
		return nil, nil, false
	}
	typ, level, n := data[0], data[1], int(le.Uint16(data[2:]))
	switch {
	case typ == 1 && len(data) >= 8+8*n:
		for i := range n {
			id := BID(le.Uint64(data[8+8*i:]))
			if level > 1 {
				trees = append(trees, id)
			} else {
				leaves = append(leaves, id)
			}
		}
	case typ == 2 && level == 0 && len(data) >= 8+24*n:
		for i := range n {
			leaves = append(leaves, BID(le.Uint64(data[16+24*i:])))
			trees = append(trees, BID(le.Uint64(data[24+24*i:])))
		}
	case typ == 2 && level > 0 && len(data) >= 8+16*n:
		for i := range n {
			trees = append(trees, BID(le.Uint64(data[16+16*i:])))
		}
	default:
		return nil, nil, false
	}
	return leaves, trees, true
}

// maxTreeLevel is more than any B-tree of a real file has.
const maxTreeLevel = 16

func (c *check) tree(typ PageType, root BREF) (bool, error) {
	type pending struct {
		ref    BREF
		level  int
		lo, hi uint64
	}
	stack := []pending{{ref: root, level: -1, hi: math.MaxUint64}}
	for len(stack) > 0 {
		next := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if next.ref.Offset%pageSize != 0 || !c.use(next.ref.Offset, pageSize) {
			return false, nil
		}
		t, ok, err := c.e.strictPage(next.ref, typ, next.level)
		if !ok || err != nil {
			return false, err
		}
		c.maxPage = max(c.maxPage, uint64(next.ref.BID))
		if !sort.SliceIsSorted(t.keys, func(i, j int) bool { return t.keys[i] < t.keys[j] }) {
			return false, nil
		}
		for i, k := range t.keys {
			if k < next.lo || k >= next.hi || i > 0 && k == t.keys[i-1] {
				return false, nil
			}
		}
		if t.level > 0 {
			if len(t.keys) == 0 {
				return false, nil
			}
			for i := len(t.keys) - 1; i >= 0; i-- {
				hi := next.hi
				if i+1 < len(t.keys) {
					hi = t.keys[i+1]
				}
				stack = append(stack, pending{t.refs[i], t.level - 1, t.keys[i], hi})
			}
			continue
		}
		if typ == PageNodeBTree {
			c.nodes = append(c.nodes, t.nodes...)
			continue
		}
		for _, b := range t.blocks {
			if b.Size < 1 || b.Size > maxBlockData || b.Offset < 0 || !c.use(b.Offset, Unicode.BlockExtent(b.Size)) {
				return false, nil
			}
			c.bids, c.refs = append(c.bids, b.BID.key()), append(c.refs, b.Refs)
			c.maxBlock = max(c.maxBlock, uint64(b.BID)>>2)
			if b.BID.IsInternal() {
				c.internal = append(c.internal, b)
			}
		}
	}
	return true, nil
}

// strictPage reads a B-tree page that passes every check; level is the level it
// must have, -1 for a root.
func (e *Editor) strictPage(ref BREF, typ PageType, level int) (*editPage, bool, error) {
	if ref.Offset < 0 || ref.Offset > e.length-pageSize {
		return nil, false, nil
	}
	b := make([]byte, pageSize)
	if err := e.view.read(b, ref.Offset); err != nil {
		return nil, false, err
	}
	p, ok, defects := ParsePage(b, Unicode, ref.Offset)
	if !ok || p.Type != typ || len(defects) > 0 || p.BID.key() != ref.BID.key() {
		return nil, false, nil
	}
	t, ok, defects := ParseBTreePage(p, Unicode, ref.Offset)
	if !ok || len(defects) > 0 || level >= 0 && t.Level != level || t.Level > maxTreeLevel {
		return nil, false, nil
	}
	out := &editPage{ref: ref, level: t.Level, keys: slices.Clone(t.Keys)}
	switch {
	case t.Level > 0:
		out.refs = slices.Clone(t.Children)
		out.kids = make([]*editPage, len(out.refs))
	case typ == PageNodeBTree:
		out.nodes = slices.Clone(t.Nodes)
	default:
		out.blocks = slices.Clone(t.Blocks)
	}
	return out, true, nil
}

// File returns the store as it is with the changes made so far, for reading. It
// is valid until Close, and what is read from it of anything since changed or
// removed only until the next commit or rollback.
func (e *Editor) File() *File { return e.view }

// HasChanges reports whether there is something a commit would write.
func (e *Editor) HasChanges() bool { return len(e.journal) > 0 }

func (e *Editor) usable() error {
	if e.done {
		return ErrState
	}
	return e.err
}

func (e *Editor) fail(err error) error {
	if e.err == nil {
		e.err = fmt.Errorf("pst: editing stopped after an error: %w", err)
	}
	return e.err
}

// Close drops what has not been committed, as Rollback does, and closes the
// file [OpenEditor] opened.
func (e *Editor) Close() error {
	if e.done {
		return nil
	}
	var err error
	if e.err == nil {
		err = e.Rollback()
	}
	e.done = true
	if e.closer != nil {
		if c := e.closer.Close(); err == nil {
			err = c
		}
	}
	return err
}
