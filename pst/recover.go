package pst

// Recovery of damaged and deleted content: what a store still holds, read
// without trusting its header, its B-trees or its allocation maps.

import (
	"context"
	"errors"
	"io"
	"iter"
	"os"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/internal/filelock"
	"recursiveai.org/go/onemail/pst/ndb"
)

// RecoveryFamily is the defect family of recovery.
const RecoveryFamily item.Family = "pst-recovery"

// The defect codes of recovery.
const (
	// DefectHeaderUnusable: the header could not be used; the file's form was
	// inferred from its blocks.
	DefectHeaderUnusable item.Code = "header-unusable"
	// DefectNodeIndexRebuilt and DefectBlockIndexRebuilt: a B-tree was damaged
	// and its index was rebuilt from the pages and blocks found.
	DefectNodeIndexRebuilt  item.Code = "node-index-rebuilt"
	DefectBlockIndexRebuilt item.Code = "block-index-rebuilt"
	// DefectBlockDamaged: a block fails its signature or checksum and is not
	// read. DefectBlockMissing: a block an item names is not to be found.
	DefectBlockDamaged item.Code = "block-damaged"
	DefectBlockMissing item.Code = "block-missing"
	// DefectDamagedPageEntriesKept: entries of a page whose checksum fails
	// were kept, because the blocks they name read back.
	DefectDamagedPageEntriesKept item.Code = "damaged-page-entries-kept"
	// DefectMessageUnreadable: a message node has nothing that can be read as
	// a message. See [Recovery.Unreadable].
	DefectMessageUnreadable item.Code = "message-unreadable"
	// DefectMessageDamaged: part of the item could not be read.
	DefectMessageDamaged item.Code = "message-damaged"
	// DefectIndexEntryRebuilt: the item was found through a rebuilt index.
	DefectIndexEntryRebuilt item.Code = "index-entry-rebuilt"
	// DefectNotListedByFolder, DefectFolderNotInHierarchy and
	// DefectListingUnknown say what the folders tell about an item.
	DefectNotListedByFolder    item.Code = "not-listed-by-folder"
	DefectFolderNotInHierarchy item.Code = "folder-not-in-hierarchy"
	DefectListingUnknown       item.Code = "listing-unknown"
	// DefectSupersededVersion: an earlier version of an item that still exists.
	DefectSupersededVersion item.Code = "superseded-version"
	// DefectSubnodesNotFound: no node names the message, so its recipients,
	// attachments and long values cannot be found.
	DefectSubnodesNotFound item.Code = "subnodes-not-found"
)

// MissingValue is a property value of a recovered item that could not be read
// in full.
type MissingValue struct {
	// Subnode places the object that had the property: 0 is the message.
	Subnode ndb.NID
	ID      mapi.ID
	Type    mapi.PropType
	// Partial reports that the property is there with the pieces that could be
	// read (see [Incomplete]); otherwise it is absent.
	Partial bool
}

// Recovered is an item found by recovery.
type Recovered struct {
	// Recovery says how the item was found and what of it is missing. Its
	// Ranges are the blocks the item was read from and Lost those that held
	// part of it and could not be read; a block that is nowhere to be found has
	// no range. Its Defects are of the family [RecoveryFamily]. The provenance
	// of Message holds the same value.
	*item.Recovery
	// NID is the item's node, 0 when no node names it. BID is its data block.
	NID ndb.NID
	BID ndb.BID
	// Missing lists the values that could not be read in full.
	Missing []MissingValue
	// PlaceInFolder reports that the item belongs in its folder; otherwise it
	// was deleted, superseded or unplaced.
	PlaceInFolder bool
	// Message is the item. Its Folder is nil when that is not known. It and
	// its parts can be read while the Recovery is open.
	Message *Message
}

// Unreadable is a message node nothing could be read from.
type Unreadable struct {
	NID          ndb.NID
	BID          ndb.BID
	Ranges, Lost []item.Range
}

// RecoveryStats counts what recovery found. Pages, DamagedPages and the stale
// and superseded counts are 0 when the file did not need to be scanned.
type RecoveryStats struct {
	Pages, DamagedPages int
	// Blocks is the number of blocks indexed and DamagedBlocks the number that
	// fail a check.
	Blocks, DamagedBlocks int
	// Nodes is the number of nodes indexed, ReachedNodes those the node
	// B-tree of the header reaches and StaleNodes those only older pages name.
	Nodes, ReachedNodes, StaleNodes int
	// SupersededVersions is the number of earlier versions of nodes found.
	SupersededVersions int
	// Unlisted is the number of nodes the latest listing of the items passed
	// over because their folder no longer lists them or is gone. [WithForensic]
	// returns them.
	Unlisted int
}

// RecoveryOption configures recovery.
type RecoveryOption func(*recoveryConfig)

type recoveryConfig struct {
	forensic, superseded bool
	maxItems, maxBlocks  int
	repairBytes          int64
	limits               []Option
}

// WithForensic looks for deleted items too: nodes their folder no longer lists,
// nodes only older pages name, and messages no node names, in live or freed
// blocks. It reads the whole file.
func WithForensic() RecoveryOption { return func(c *recoveryConfig) { c.forensic = true } }

// WithSuperseded also returns earlier versions of items that still exist. It
// has an effect only with [WithForensic].
func WithSuperseded() RecoveryOption { return func(c *recoveryConfig) { c.superseded = true } }

// WithMaxItems bounds the items returned. The default is 10,000,000; zero keeps
// it and a negative number removes it.
func WithMaxItems(n int) RecoveryOption {
	return func(c *recoveryConfig) {
		if n != 0 {
			c.maxItems = n
		}
	}
}

// WithMaxBlocks bounds the blocks read of each data tree and subnode tree of
// an item; what is over is left out and the item is partial. The default is 1,048,576; zero
// keeps it and a negative number removes it.
func WithMaxBlocks(n int) RecoveryOption {
	return func(c *recoveryConfig) {
		if n != 0 {
			c.maxBlocks = n
		}
	}
}

// WithMaxRepairBytes bounds the bytes of values a repair copies over all items.
// A store may name the same data from any number of items, each of which gets
// its own copy. The default is 16 times the length of the source, and at least
// 64 MiB; zero keeps it and a negative number removes it. Past the bound each
// item still keeps values up to 64 KiB together, and what does not fit is
// listed in [RepairedItem.DroppedProperties].
func WithMaxRepairBytes(n int64) RecoveryOption {
	return func(c *recoveryConfig) { c.repairBytes = n }
}

// WithReadOptions sets the limits of reading what is found.
func WithReadOptions(opts ...Option) RecoveryOption {
	return func(c *recoveryConfig) { c.limits = append(c.limits, opts...) }
}

// Recovery is a store opened to get out of it what can be got. It reads its
// source and never writes to it. It is for one goroutine at a time.
type Recovery struct {
	src    io.ReaderAt
	size   int64
	closer io.Closer
	cfg    recoveryConfig
	limits Limits
	ctx    context.Context

	header       ndb.Header
	headerUsable bool
	// reader reads blocks given by place; it has no index of its own.
	reader *ndb.File

	blocks             map[ndb.BID]*blockState
	live, current      map[ndb.NID]ndb.Node
	older              map[ndb.NID][]ndb.Node // versions other than current, newest first
	nodesClean, bClean bool
	scanned            bool

	store          *Store
	hierarchyClean bool
	listings       map[tableData]listing
	// rowsLeft is the rows of contents tables still to be read, and rangesLeft
	// the byte ranges still to be listed by the items of the listing under way:
	// many folders may share one table, and many items one tree of blocks.
	rowsLeft, rangesLeft int64
	// visits is the block visits left to the listing under way, of budget.
	visits, budget int64
	unlisted       int
	// walk is what is left for the items of the listing under way together.
	walk *walk

	stats      RecoveryStats
	log        []item.Defect
	unreadable []Unreadable
	seen       map[version]bool
}

type version struct {
	nid ndb.NID
	bid ndb.BID
}

// key is a block identifier without its reserved bit.
func key(id ndb.BID) ndb.BID { return id &^ 1 }

// Recover opens the named store for recovery. Close it when done. It returns
// [ErrFormat] when nothing of a store is in the file.
func OpenRecovery(name string, opts ...RecoveryOption) (*Recovery, error) {
	return OpenRecoveryContext(context.Background(), name, opts...)
}

// RecoverContext is [OpenRecovery] with a context that stops the work, then and in
// later calls.
func OpenRecoveryContext(ctx context.Context, name string, opts ...RecoveryOption) (*Recovery, error) {
	file, err := filelock.OpenReader(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	r, err := NewRecoveryContext(ctx, file, info.Size(), opts...)
	if err != nil {
		file.Close()
		return nil, err
	}
	r.closer = file
	return r, nil
}

// NewRecovery recovers from a store of size bytes read from src. It reads the
// header and the B-trees, and the whole file when they are damaged or deleted
// items are wanted; items are read as [Recovery.Items] lists them.
func NewRecovery(src io.ReaderAt, size int64, opts ...RecoveryOption) (*Recovery, error) {
	return NewRecoveryContext(context.Background(), src, size, opts...)
}

// NewRecoveryContext is [NewRecovery] with a context that stops the work, then
// and in later calls.
func NewRecoveryContext(ctx context.Context, src io.ReaderAt, size int64, opts ...RecoveryOption) (*Recovery, error) {
	cfg := recoveryConfig{maxItems: 10_000_000, maxBlocks: 1 << 20}
	for _, o := range opts {
		o(&cfg)
	}
	r := &Recovery{src: src, size: max(size, 0), cfg: cfg, limits: newLimits(cfg.limits), ctx: ctx,
		blocks: map[ndb.BID]*blockState{}, live: map[ndb.NID]ndb.Node{}, current: map[ndb.NID]ndb.Node{},
		older: map[ndb.NID][]ndb.Node{}, listings: map[tableData]listing{}, seen: map[version]bool{}}
	r.rowsLeft = r.size/16 + 1<<16
	if err := r.index(); err != nil {
		return nil, err
	}
	if err := r.folders(); err != nil {
		return nil, err
	}
	return r, nil
}

// Close closes the file if [OpenRecovery] opened it.
func (r *Recovery) Close() error {
	if r.closer == nil {
		return nil
	}
	return r.closer.Close()
}

// HeaderUsable reports whether the file's header could be read.
func (r *Recovery) HeaderUsable() bool { return r.headerUsable }

// Header returns the header read, or the one inferred.
func (r *Recovery) Header() ndb.Header { return r.header }

// IndexRebuilt reports that a B-tree was damaged, or unreachable, and the
// index comes from the pages and blocks found.
func (r *Recovery) IndexRebuilt() bool { return !r.nodesClean || !r.bClean }

// Stats returns the counts of what was found.
func (r *Recovery) Stats() RecoveryStats {
	s := r.stats
	s.Unlisted = r.unlisted
	return s
}

// Defects returns what is wrong with the store as a whole. Listing items can
// add to it.
func (r *Recovery) Defects() []item.Defect { return slices.Clone(r.log) }

// Unreadable lists the message nodes met so far by [Recovery.Items] that hold
// nothing readable.
func (r *Recovery) Unreadable() []Unreadable { return slices.Clone(r.unreadable) }

// Folders lists the folders recovery knows, search folders included.
func (r *Recovery) Folders() []*Folder { return r.store.Folders() }

// Database returns the node database recovery reads by: the current nodes and
// the blocks that read back. Building it reads every indexed block.
func (r *Recovery) Database() (*ndb.File, error) {
	nodes := make([]ndb.Node, 0, len(r.current))
	for _, n := range r.current {
		nodes = append(nodes, n)
	}
	var blocks []ndb.Block
	for id := range r.blocks {
		b, ok, err := r.block(id)
		if err != nil {
			return nil, err
		}
		if ok {
			blocks = append(blocks, b)
		}
	}
	return r.file(nodes, blocks), nil
}

func (r *Recovery) file(nodes []ndb.Node, blocks []ndb.Block) *ndb.File {
	return ndb.NewIndexedFile(r.src, r.size, r.header, nodes, blocks, ndb.WithLimits(r.limits.Database))
}

func (r *Recovery) report(c item.Code, offset int64) {
	if len(r.log) < r.limits.MaxDefects || r.limits.MaxDefects < 0 {
		r.log = append(r.log, item.Defect{Family: RecoveryFamily, Code: c, Offset: offset})
	}
}

// readAt fills b from offset, which the caller has checked to be in range.
func (r *Recovery) readAt(b []byte, offset int64) error {
	n, err := r.src.ReadAt(b, offset)
	if n == len(b) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// Items reads the recovered items one at a time: those of nodes in node
// identifier order, then those no node names in block identifier order. An
// error is an I/O failure, or the end of the context, and ends the sequence.
func (r *Recovery) Items() iter.Seq2[*Recovered, error] {
	return func(yield func(*Recovered, error) bool) {
		left := r.cfg.maxItems
		r.visits, r.unlisted = r.budget, 0
		r.walk = newWalk(r.limits, r.size, r.header.Layout == ndb.Unicode4K)
		r.rangesLeft = r.size/16 + 1<<16
		emit := func(it *Recovered) bool {
			if left == 0 {
				return false
			}
			left--
			return yield(it, nil) && left != 0
		}
		if err := r.items(emit); err != nil && !errors.Is(err, errStop) {
			yield(nil, err)
		}
	}
}

var errStop = errors.New("stop")

func isMessage(id ndb.NID) bool {
	t := id.Type()
	return t == ndb.NIDTypeNormalMessage || t == ndb.NIDTypeAssocMessage
}

func (r *Recovery) items(emit func(*Recovered) bool) error {
	var ids []ndb.NID
	for id := range r.current {
		if isMessage(id) {
			ids = append(ids, id)
		}
	}
	for id := range r.older {
		if _, ok := r.current[id]; !ok && isMessage(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		older := r.older[id]
		if n, ok := r.current[id]; ok {
			it, err := r.currentItem(n)
			if err != nil {
				return err
			}
			if it != nil && !emit(it) {
				return errStop
			}
		} else if r.cfg.forensic {
			it, err := r.read(older[0], origin{status: item.RecoveredOrphaned, node: true,
				reason: "only an older page of the node tree names it"})
			if err != nil {
				return err
			}
			if it != nil && !emit(it) {
				return errStop
			}
			older = older[1:]
		}
		if !r.cfg.forensic || !r.cfg.superseded {
			continue
		}
		for _, n := range older {
			it, err := r.read(n, origin{status: item.RecoveredOrphaned, node: true,
				codes: []item.Code{DefectSupersededVersion}, reason: "an earlier version, named by an older page"})
			if err != nil {
				return err
			}
			if it != nil && !emit(it) {
				return errStop
			}
		}
	}
	// Messages no node names are looked for where the node tree cannot be
	// relied on, or when deleted items are wanted.
	if r.scanned && (r.cfg.forensic || !r.nodesClean) {
		return r.unnamed(emit)
	}
	return nil
}

// currentItem reads the item of the current version of a node. It returns nil
// for one that is not to be returned.
func (r *Recovery) currentItem(n ndb.Node) (*Recovered, error) {
	o := origin{node: true, status: item.RecoveredLive, place: true, reason: "listed by its folder"}
	if _, reached := r.live[n.NID]; !reached {
		o.status, o.reason = item.RecoveredOrphaned, "found through a node index rebuilt from the pages"
		o.codes = []item.Code{DefectIndexEntryRebuilt}
		return r.read(n, o)
	}
	folder := r.store.byID[n.Parent]
	var unlisted item.Code
	switch {
	case folder == nil && r.hierarchyClean:
		unlisted = DefectFolderNotInHierarchy
	case folder == nil:
		o.codes, o.reason = []item.Code{DefectListingUnknown}, "in the node tree; its folder cannot be read"
	default:
		l, err := r.listing(folder.ID, n.NID.Type())
		if err != nil {
			return nil, err
		}
		if !l.known {
			o.codes, o.reason = []item.Code{DefectListingUnknown}, "in the node tree; its folder's table cannot be read"
		} else if !l.rows[n.NID] {
			unlisted = DefectNotListedByFolder
		}
	}
	if unlisted != "" {
		if !r.cfg.forensic {
			r.unlisted++
			return nil, nil
		}
		o.status, o.place, o.codes = item.RecoveredSoftDeleted, false, []item.Code{unlisted}
		o.reason = "in the node tree, but " + string(unlisted)
	}
	return r.read(n, o)
}

// tableData is what a table is made of; folders whose table nodes name the same
// blocks have one listing.
type tableData struct{ data, sub ndb.BID }

type listing struct {
	rows  map[ndb.NID]bool
	known bool
}

// listing reads the rows of a folder's contents table of one kind.
func (r *Recovery) listing(folder ndb.NID, kind ndb.NIDType) (listing, error) {
	t := ndb.NIDTypeContentsTable
	if kind == ndb.NIDTypeAssocMessage {
		t = ndb.NIDTypeAssocContentsTable
	}
	table := folder&^0x1f | ndb.NID(t)
	var l listing
	if n, ok := r.current[table]; ok {
		if l, ok := r.listings[tableData{n.Data, n.Sub}]; ok {
			return l, nil
		}
		c, err := r.closure(n.Data, n.Sub, -1, r.visits)
		if err != nil {
			return l, err
		}
		r.visits -= int64(len(c.blocks))
		view := r.view([]ndb.Node{n}, c.blocks)
		l.rows = map[ndb.NID]bool{}
		cut := false
		err = view.rows(table, func(_ *reading, tc tableContext, row tableRow) (bool, error) {
			if r.rowsLeft <= 0 {
				cut = true
				return false, nil
			}
			r.rowsLeft--
			l.rows[ndb.NID(row.ID())] = true
			return true, nil
		})
		if err != nil {
			return l, err
		}
		l.known = !cut && c.whole() && len(view.log.list) == 0 && len(view.f.Defects()) == 0
		if cut {
			r.report(DefectLimitReached, -1)
		}
		r.listings[tableData{n.Data, n.Sub}] = l
	}
	return l, nil
}

// view is a store over the given nodes and blocks, with its own defects.
func (r *Recovery) view(nodes []ndb.Node, blocks []ndb.Block) *Store {
	s := &Store{f: r.file(nodes, blocks), limits: r.limits, log: defectLog{max: r.limits.MaxDefects},
		folderBudget: budget{r.limits.MaxFolderBytes}}
	if r.store != nil {
		s.names, s.byID = r.store.names, r.store.byID
	}
	return s
}

func ambiguousOnly(lists ...[]item.Defect) bool {
	for _, list := range lists {
		for _, d := range list {
			if !d.Code.Ambiguous() {
				return false
			}
		}
	}
	return true
}

// os.FileInfo of the source, when it has one.
func (r *Recovery) sourceInfo() (os.FileInfo, bool) {
	f, ok := r.src.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return nil, false
	}
	info, err := f.Stat()
	return info, err == nil
}
