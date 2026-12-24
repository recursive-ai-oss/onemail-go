package pst

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/internal/ndbhook"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Errors of editing. Errors of the node database, such as [ndb.ErrRefused],
// [ndb.ErrNIDSpace] and [ndb.ErrLocked], come through as they are.
var (
	ErrFolderNotFound = errors.New("pst: no such folder")
	ErrItemNotFound   = errors.New("pst: no such item")
	// ErrFolderOperation is returned for what may not be done with a folder:
	// removing or moving the root, a folder directly under it or Deleted
	// Items, moving a folder into the root or into itself, or putting
	// something in a search folder.
	ErrFolderOperation = errors.New("pst: not allowed for this folder")
	// ErrLossy is returned by [Editor.ReplaceMessage] when something of the
	// new message cannot be stored, or something of the stored one cannot be
	// read, which replacing it would free.
	ErrLossy = errors.New("pst: the replacement cannot be stored whole")
	// ErrMembership: a folder's tables and an item's own record of its folder
	// disagree, so deleting or moving it could destroy or lose something that
	// another folder lists. Nothing was changed.
	ErrMembership = errors.New("pst: the folder tables and the item disagree about where it is")
	// ErrStale is returned for reading what a [Message] of [Editor.Message]
	// had not yet read, once the editor no longer holds it: the message was
	// replaced, changed or deleted, the change that made it was rolled back,
	// or the editor is closed.
	ErrStale = errors.New("pst: the message is no longer there to read")
	// ErrCommitted is [ndb.ErrCommitted]: the changes are the state of the
	// file, and finishing failed afterwards. Do not make them again.
	ErrCommitted = ndb.ErrCommitted
)

// EditOption sets how a store is edited.
type EditOption func(*editConfig)

type editConfig struct {
	database []ndb.EditOption
	write    []WriteOption
	read     []Option
	rows     int
}

const defaultCommitRows = 20_000

// WithEditorOptions sets how the node database is edited: the risks accepted
// in opening, what becomes of freed data and so on.
func WithEditorOptions(opts ...ndb.EditOption) EditOption {
	return func(c *editConfig) { c.database = append(c.database, opts...) }
}

// WithItemOptions sets how items are written: [WithTimestamp],
// [WithoutRequiredProperties] and [WithMaxEmbeddingDepth]. The other options
// are of new stores and do nothing here.
func WithItemOptions(opts ...WriteOption) EditOption {
	return func(c *editConfig) { c.write = append(c.write, opts...) }
}

// WithStoreOptions sets the limits of reading the store.
func WithStoreOptions(opts ...Option) EditOption {
	return func(c *editConfig) { c.read = append(c.read, opts...) }
}

// WithAutoCommit makes the editor commit at the end of an operation when at
// least rows changes of table rows are waiting, which bounds its memory. 0
// keeps the default, 20,000; a negative value commits only when asked.
func WithAutoCommit(rows int) EditOption {
	return func(c *editConfig) {
		if rows != 0 {
			c.rows = rows
		}
	}
}

// Editor changes an existing Unicode PST in place: it adds, replaces, moves and
// deletes messages and folders and sets properties. Changes become the state of
// the file at [Editor.Commit], all together, and a failure or power cut at any
// point leaves the old state or the new one, on the assumption that the header
// write is not torn and that Sync is honoured (see [ndb.Editor]). A cut during
// a commit can leave the allocation maps marked invalid: the next OpenEditor then
// refuses the file unless [ndb.RiskAllocationMaps] is allowed, which rebuilds
// them.
//
// An operation that returns an error has changed nothing, unless it was the
// automatic commit after it that failed. The change is then made in the editor:
// [Editor.AddMessage], [Editor.AddAssociatedMessage] and [Editor.CreateFolder]
// return the new identifier with the error. The other operations return the
// error alone, and what they did shows in the editor: a deleted message is no
// longer found, a moved one is listed in its new folder. An error matching
// [ErrCommitted] says the changes are in the file. Otherwise they are still
// pending, unless the editor has stopped: a later Commit tries them again, and
// [Editor.Rollback] drops them with every other change since the last commit.
// An editor that never commits by itself (see [WithAutoCommit]) returns no such
// error from an operation. A panic from a caller's [item.Content] leaves nothing of the
// operation behind.
//
// A message or folder is placed both by its own node and by the tables of the
// folders. A file where the two disagree is damaged, and even when
// [ndb.RiskDamage] is allowed, deleting or moving what they disagree about
// gives [ErrMembership]. A folder that two tables list, one of them that of the
// folder it names itself, is under the latter for the Editor: other changes to
// it are written to its row there, and the other row is left as it was. A
// [Store], which goes by the tables, may show it under the other folder.
//
// So that memory stays bounded, an Editor also commits by itself at the end of
// an operation when 20,000 changes of table rows are waiting: see
// [WithAutoCommit] for a change that has to be all or nothing.
//
// Search folders' results and the search queues are not maintained. An Editor
// is not safe for concurrent use.
type Editor struct {
	// closed is set by Close.
	closed bool
	db     *ndb.Editor
	cfg    editConfig
	wcfg   writeConfig
	items  itemWriter

	// store is the store as last committed, with the names added since.
	store   *Store
	folders map[ndb.NID]*editFolder
	// wastebasket is Deleted Items, and ipm the top of the mail folders.
	wastebasket, ipm ndb.NID
	// nameBase is the number of name indexes the file's map has used.
	nameBase int
	pending  int
	// astray holds the messages and folders whose own record of their folder
	// and the tables that list them disagree, each with the folders involved.
	astray map[ndb.NID][]ndb.NID
	// home is the folder each folder of astray names as its own, where that
	// folder's table lists it too.
	home map[ndb.NID]ndb.NID
	// applied is set once the operation under way has made its change.
	applied bool
	nidErr  error
	lossy   bool
	defects []item.Defect
}

type editFolder struct {
	id, parent ndb.NID
	children   []ndb.NID
	// rows are the changes of the contents and associated contents tables,
	// and subfolders those of the hierarchy table; nil cells remove the row.
	rows    [2]map[uint32][]ltp.Cell
	columns [2][]ltp.Column
	// dirty is set when the folder's counts or its row in its parent may
	// have changed, hierarchy when its own list of subfolders has.
	dirty     bool
	hierarchy map[ndb.NID]*childChange
}

// childChange is a row of a hierarchy table to be added, rebuilt or removed.
type childChange struct {
	removed bool
	// old is the row the folder had where it was before.
	old *fields
}

var tableTypes = [2]ndb.NIDType{ndb.NIDTypeContentsTable, ndb.NIDTypeAssocContentsTable}

// Edit opens the named store to change it, holding it exclusively. A file that
// is not safe to edit gives a [*ndb.RefusedError] and is left as it was; so do
// ANSI files and OST files, which are only read.
func OpenEditor(name string, opts ...EditOption) (*Editor, error) {
	cfg := newEditConfig(opts)
	db, err := ndb.OpenEditor(name, cfg.database...)
	if err != nil {
		return nil, err
	}
	return newEditor(db, cfg)
}

// EditFile edits the store of size bytes in s, keeping others away from which
// is the caller's affair.
func NewEditor(s ndb.Storage, size int64, opts ...EditOption) (*Editor, error) {
	cfg := newEditConfig(opts)
	db, err := ndb.NewEditor(s, size, cfg.database...)
	if err != nil {
		return nil, err
	}
	return newEditor(db, cfg)
}

var _ ndb.Storage = (*os.File)(nil)

func newEditConfig(opts []EditOption) editConfig {
	c := editConfig{rows: defaultCommitRows}
	for _, o := range opts {
		o(&c)
	}
	return c
}

func newEditor(db *ndb.Editor, cfg editConfig) (*Editor, error) {
	e := &Editor{db: db, cfg: cfg, wcfg: newWriteConfig(cfg.write)}
	err := e.load()
	if err == nil {
		err = e.checkMembership()
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return e, nil
}

// load reads the store as it is committed.
func (e *Editor) load() error {
	s, err := newStore(e.db.File(), newLimits(e.cfg.read))
	if err != nil {
		return err
	}
	e.store, e.pending = s, 0
	e.folders = make(map[ndb.NID]*editFolder, len(s.folders))
	for _, f := range s.folders {
		v := &editFolder{id: f.ID}
		if f.parent != nil {
			v.parent = f.parent.ID
		}
		for _, c := range f.children {
			v.children = append(v.children, c.ID)
		}
		e.folders[f.ID] = v
	}
	e.placeHome()
	e.wastebasket = nidDeletedItems
	if id, ok := s.props.Binary(mapi.ID(0x35e3)); ok && len(id) == 24 {
		e.wastebasket = ndb.NID(le.Uint32(id[20:]))
	}
	e.ipm = nidIPMSubtree
	if id, ok := s.props.Binary(mapi.ID(0x35e0)); ok && len(id) == 24 {
		e.ipm = ndb.NID(le.Uint32(id[20:]))
	}
	names, err := e.readNameIDs()
	if err != nil {
		return err
	}
	e.items = itemWriter{
		blocks:     e.db.Blocks(),
		names:      names,
		newNID:     e.newNID,
		useSubnode: func(id ndb.NID) { ndbhook.NoteNID(e.db, uint32(id)) },
		required:   e.wcfg.required,
		timestamp:  e.wcfg.timestamp,
		depth:      e.wcfg.depth,
		report:     e.report,
	}
	e.nameBase = names.base
	return nil
}

func (e *Editor) newNID(t ndb.NIDType) ndb.NID {
	id, err := e.db.AllocateNID(t)
	if err != nil && e.nidErr == nil {
		e.nidErr = err
	}
	return id
}

func (e *Editor) report(c item.Code) {
	switch c {
	case DefectValueUnreadable, DefectUnsupportedType, DefectNamedPropertyLimit, DefectNamedPropertyUnmapped, DefectTooManyChildren, DefectEmbeddingTooDeep, DefectLimitReached,
		mapi.DefectRecipientsIncomplete:
		e.lossy = true
	}
	d := defect(c)
	if !slices.Contains(e.defects, d) {
		e.defects = append(e.defects, d)
	}
}

// Defects returns what of the items written was added, changed or left out,
// each kind once, and then what was found wrong in reading the store.
func (e *Editor) Defects() []item.Defect {
	out := slices.Concat(e.defects, e.db.File().Defects(), e.store.Defects())
	if len(e.astray) > 0 {
		out = append(out, defect(DefectMembershipMismatch))
	}
	return out
}

// Database returns the node database editor underneath. Changes made through it
// are committed and rolled back with the editor's own, so commit and roll back
// through the Editor only: the database's Commit leaves out the folder tables
// the Editor has yet to write, and its Rollback or RevertTo leaves the Editor
// expecting what is gone. Changes made this way are not checked for
// [ErrMembership].
func (e *Editor) Database() *ndb.Editor { return e.db }

// HasChanges reports whether a commit would write something.
func (e *Editor) HasChanges() bool { return e.db.HasChanges() }

// Folders returns the identifiers of the folders, search folders included, as
// they are with the changes, in rising order.
func (e *Editor) Folders() []ndb.NID { return slices.Sorted(maps.Keys(e.folders)) }

// FolderInfo describes a folder of a store being edited.
type FolderInfo struct {
	ID, Parent  ndb.NID
	Name, Class string
	Search      bool
	Subfolders  []ndb.NID
}

// Folder describes a folder as it is with the changes.
func (e *Editor) Folder(id ndb.NID) (FolderInfo, error) {
	f, err := e.folder(id)
	if err != nil {
		return FolderInfo{}, err
	}
	p, err := e.nodeFields(id, hierarchyColumns)
	if err != nil {
		return FolderInfo{}, err
	}
	out := FolderInfo{ID: id, Parent: f.parent, Search: id.Type() == ndb.NIDTypeSearchFolder,
		Subfolders: slices.Clone(f.children)}
	out.Name = e.text(p, pidDisplayName)
	out.Class = e.text(p, 0x3613)
	return out, nil
}

// IPMSubtree returns the top of the mail folders, the folder a mail program
// shows the user's folders under: the one the store names, else the one it has
// in a store made by [NewBuilder] or by Outlook (NID 0x8022). See
// [Builder.IPMSubtree].
func (e *Editor) IPMSubtree() ndb.NID { return e.ipm }

// FindFolder follows names down from the folder parent and returns the folder
// they lead to, as the folders are with the changes; with no names that is
// parent itself. A name matches the whole stored name exactly, case included,
// and of several folders with one name the first listed is taken. Names are
// not split at "/", which a name may itself hold: give each on its own, as
// [Folder.Path] does. [ndb.NIDRootFolder] is the folder above all others.
// The error matches [ErrFolderNotFound] when parent or a name is not there.
func (e *Editor) FindFolder(parent ndb.NID, names ...string) (ndb.NID, error) {
	at, err := e.folder(parent)
	if err != nil {
		return 0, err
	}
names:
	for _, name := range names {
		for _, id := range at.children {
			info, err := e.Folder(id)
			if err != nil {
				return 0, err
			}
			if info.Name == name {
				if at, err = e.folder(id); err != nil {
					return 0, err
				}
				continue names
			}
		}
		return 0, fmt.Errorf("%w: %q in %#x", ErrFolderNotFound, name, uint32(at.id))
	}
	return at.id, nil
}

func (e *Editor) text(f *fields, id uint16) string {
	v, ok := f.get(id)
	if !ok {
		return ""
	}
	b, _, err := v.short()
	if err != nil {
		return ""
	}
	o := mapi.Object{Props: mapi.NewBag(mapi.NewProperty(mapi.ID(id), v.t, b))}
	s, _ := o.String(mapi.ID(id))
	return s
}

func (e *Editor) folder(id ndb.NID) (*editFolder, error) {
	f := e.folders[id]
	if f == nil {
		return nil, fmt.Errorf("%w: %#x", ErrFolderNotFound, uint32(id))
	}
	return f, nil
}

// holder returns a folder that can have messages and folders put in it.
func (e *Editor) holder(id ndb.NID) (*editFolder, error) {
	f, err := e.folder(id)
	if err == nil && id.Type() == ndb.NIDTypeSearchFolder {
		return nil, fmt.Errorf("%w: a search folder holds nothing of its own", ErrFolderOperation)
	}
	return f, err
}

// message returns the node of a message and its folder.
func (e *Editor) message(id ndb.NID) (ndb.Node, *editFolder, error) {
	missing := func() (ndb.Node, *editFolder, error) {
		return ndb.Node{}, nil, fmt.Errorf("%w: %#x", ErrItemNotFound, uint32(id))
	}
	if t := id.Type(); t != ndb.NIDTypeNormalMessage && t != ndb.NIDTypeAssocMessage {
		return missing()
	}
	n, ok, err := e.db.Node(id)
	if err != nil {
		return ndb.Node{}, nil, err
	}
	f := e.folders[n.Parent]
	if !ok || f == nil {
		return missing()
	}
	return n, f, nil
}

// Messages returns the identifiers of the messages of a folder, or of its
// associated messages, as they are with the changes, in rising order.
func (e *Editor) Messages(folder ndb.NID, associated bool) ([]ndb.NID, error) {
	f, err := e.folder(folder)
	if err != nil {
		return nil, err
	}
	kind := 0
	if associated {
		kind = 1
	}
	ids := map[ndb.NID]bool{}
	err = e.store.rows(sibling(folder, tableTypes[kind]), func(_ *reading, _ *ltp.TableContext, row ltp.Row) (bool, error) {
		ids[ndb.NID(row.ID())] = true
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	for id, cells := range f.rows[kind] {
		if cells == nil {
			delete(ids, ndb.NID(id))
		} else {
			ids[ndb.NID(id)] = true
		}
	}
	return slices.Sorted(maps.Keys(ids)), nil
}

// Message reads a message as it is with the changes, to be looked at, changed
// and given to [Editor.ReplaceMessage], or added elsewhere.
//
// Its recipients, attachments, attached messages and longer values are read
// when first asked for. They can be read until the message is replaced, has
// properties set or deleted, or is deleted itself (also by
// [Editor.DeleteFolder]), until the change that made it is rolled back, or
// until the editor is closed. Commits, moves and changes of other things leave
// them readable.
// Whatever was read by then stays usable: the lists and attached messages, and
// values that are in memory. Longer values are read from the file each time.
// Reading anything that is gone gives [ErrStale], and so does every writer and
// converter given such a message. The methods that have no error result, such
// as Subject or Recipients, show what is gone as absent: ask
// [mapi.Message.Stale] first when the message may be stale. To remove a
// message and add it again elsewhere, use [Editor.MoveMessage], or add it
// before deleting it.
//
// The limits of one message apply, not those on reading a whole store (see
// [Limits.MaxWalkBytes]). What a limit still leaves out, the message says in
// its defects with [DefectLimitReached], once the part concerned has been read.
func (e *Editor) Message(id ndb.NID) (*Message, error) {
	n, _, err := e.message(id)
	if err != nil {
		return nil, err
	}
	// What one caller reads must not shorten what the next one gets, which
	// may be written back over the stored message.
	gone, err := e.staleCheck(n)
	if err != nil {
		return nil, err
	}
	m, err := e.store.messageWithin(nil, gone, n, nil, -1, nil)
	if m == nil && err == nil {
		err = fmt.Errorf("%w: %#x cannot be read", ErrItemNotFound, uint32(id))
	}
	return m, err
}

// staleCheck returns the function that reports whether what is read later of
// the node n is still there. All of that is under its subnode tree. Blocks are
// never changed or numbered again, and a block holds its references to those
// below it, so while the root of the tree is there, so is everything under it.
func (e *Editor) staleCheck(n ndb.Node) (func() error, error) {
	file := e.db.File()
	root := n.Sub
	if root != 0 {
		// A tree that is missing already is damage, reported as such.
		_, ok, err := file.Block(root)
		if err != nil {
			return nil, err
		}
		if !ok {
			root = 0
		}
	}
	return func() error {
		if e.closed {
			return fmt.Errorf("%w: %#x: the editor is closed", ErrStale, uint32(n.NID))
		}
		if root == 0 {
			return nil
		}
		_, ok, err := file.Block(root)
		if err == nil && !ok {
			err = fmt.Errorf("%w: %#x has been changed or deleted", ErrStale, uint32(n.NID))
		}
		return err
	}, nil
}

// readsWhole returns an error matching [ErrLossy] unless everything the message
// of node n holds can be read.
func (e *Editor) readsWhole(n ndb.Node) error {
	lossy := fmt.Errorf("%w: %#x cannot be read whole", ErrLossy, uint32(n.NID))
	file := e.db.File()
	type tree struct{ data, sub ndb.BID }
	stack := []tree{{n.Data, n.Sub}}
	met := map[tree]bool{}
	for len(stack) > 0 {
		at := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if met[at] {
			continue
		}
		if met[at] = true; len(met) > 1<<20 {
			return lossy
		}
		d, err := file.Data(at.data)
		if err != nil {
			return err
		}
		whole, err := ndbhook.SubnodesWhole(file, uint64(at.sub))
		if err != nil {
			return err
		}
		if d.Incomplete() || !whole {
			return lossy
		}
		under, err := file.Subnodes(at.sub)
		if err != nil {
			return err
		}
		for _, s := range under {
			stack = append(stack, tree{s.Data, s.Sub})
		}
	}
	// Read by a view of its own, so that what earlier reads used up does not
	// count and what is found is of this message alone.
	view := &Store{f: file, limits: e.store.limits, log: defectLog{max: e.store.limits.MaxDefects}, names: e.store.names}
	m, err := view.message(n, nil, -1, nil)
	if err != nil {
		return err
	}
	if m == nil {
		return lossy
	}
	if err := load(m.Message); err != nil {
		return err
	}
	found, _ := view.log.report()
	for _, d := range append(found, m.Defects()...) {
		switch d.Code {
		case DefectLimitReached, DefectValueUnreadable, DefectNodeNotFound, DefectContextUnreadable,
			DefectEmbeddingTooDeep, DefectLowerLayerDefect:
			return lossy
		}
	}
	return nil
}

// atomically runs an operation that leaves nothing behind when it fails, and
// commits when enough rows wait.
func (e *Editor) atomically(op func() error) error {
	mark := e.db.Mark()
	e.nidErr, e.lossy, e.applied = nil, false, false
	// A panic in a caller's content leaves nothing of the operation behind.
	returned := false
	defer func() {
		if !returned {
			_ = e.db.RevertTo(mark) // a failure stops the editor
		}
	}()
	err := op()
	returned = true
	if err == nil {
		err = e.nidErr
	}
	if err != nil {
		if re := e.db.RevertTo(mark); re != nil {
			return errors.Join(err, re)
		}
		return err
	}
	e.applied = true
	// Names the operation gave identifiers to can be read back at once.
	for i, n := range e.items.names.names {
		id := mapi.ID(0x8000 + e.nameBase + i)
		if e.store.names == nil {
			e.store.names = map[mapi.ID]mapi.PropertyName{}
		}
		e.store.names[id] = n
	}
	if e.cfg.rows > 0 && e.pending >= e.cfg.rows {
		return e.Commit()
	}
	return nil
}

// setRow records a change of a table of a folder.
func (e *Editor) setRow(f *editFolder, kind int, id ndb.NID, cells []ltp.Cell) {
	if f.rows[kind] == nil {
		f.rows[kind] = map[uint32][]ltp.Cell{}
	}
	if _, ok := f.rows[kind][uint32(id)]; !ok {
		e.pending++
	}
	f.rows[kind][uint32(id)] = cells
	f.dirty = true
}

func (e *Editor) setChild(f *editFolder, id ndb.NID, c *childChange) {
	if f.hierarchy == nil {
		f.hierarchy = map[ndb.NID]*childChange{}
	}
	if old := f.hierarchy[id]; old != nil && c.old == nil {
		c.old = old.old
	}
	f.hierarchy[id] = c
	f.dirty = true
	e.pending++
}

// table opens the table on a node.
func (e *Editor) table(id ndb.NID) (*ltp.TableContext, ndb.Node, error) {
	n, ok, err := e.db.Node(id)
	if err != nil {
		return nil, n, err
	}
	if !ok {
		return nil, n, fmt.Errorf("%w: table %#x is missing", ltp.ErrRewrite, uint32(id))
	}
	h, err := ltp.OpenHeap(e.db.File(), n.Data, n.Sub, ltp.WithLimits(e.store.limits.Structure))
	if err != nil {
		return nil, n, err
	}
	tc, err := h.TableContext()
	if err == nil && tc == nil {
		err = fmt.Errorf("%w: table %#x cannot be read", ltp.ErrRewrite, uint32(id))
	}
	return tc, n, err
}

func (e *Editor) columns(f *editFolder, kind int) ([]ltp.Column, error) {
	if f.columns[kind] == nil {
		tc, _, err := e.table(sibling(f.id, tableTypes[kind]))
		if err != nil {
			return nil, err
		}
		f.columns[kind] = tc.Columns()
	}
	return f.columns[kind], nil
}

func kindOf(id ndb.NID) int {
	if id.Type() == ndb.NIDTypeAssocMessage {
		return 1
	}
	return 0
}

// AddMessage writes a message into a folder and returns its identifier. What of
// it cannot be stored is reported by [Editor.Defects].
func (e *Editor) AddMessage(folder ndb.NID, m *mapi.Message) (ndb.NID, error) {
	return e.add(folder, m, ndb.NIDTypeNormalMessage)
}

// AddAssociatedMessage writes a folder associated message.
func (e *Editor) AddAssociatedMessage(folder ndb.NID, m *mapi.Message) (ndb.NID, error) {
	return e.add(folder, m, ndb.NIDTypeAssocMessage)
}

func (e *Editor) add(folder ndb.NID, m *mapi.Message, t ndb.NIDType) (ndb.NID, error) {
	f, err := e.holder(folder)
	if err != nil {
		return 0, err
	}
	if m == nil {
		return 0, fmt.Errorf("%w: no message", ndb.ErrInvalid)
	}
	var id ndb.NID
	err = e.atomically(func() error {
		if id, err = e.allocate(t); err != nil {
			return err
		}
		return e.writeMessage(f, id, m)
	})
	if err != nil && !e.applied {
		return 0, err
	}
	return id, err
}

// writeMessage writes the node of a message and records its row. The row is
// recorded last: nothing after it fails.
func (e *Editor) writeMessage(f *editFolder, id ndb.NID, m *mapi.Message) error {
	columns, err := e.columns(f, kindOf(id))
	if err != nil {
		return err
	}
	out, err := e.items.message(m, id, 0)
	if err != nil {
		return err
	}
	if e.nidErr != nil {
		return e.nidErr
	}
	row, err := cells(columns, out.fields)
	if err != nil {
		return err
	}
	if err := e.db.SetNode(ndb.Node{NID: id, Data: out.data, Sub: out.sub, Parent: f.id}); err != nil {
		return err
	}
	e.setRow(f, kindOf(id), id, append([]ltp.Cell{}, row...))
	return nil
}

// ReplaceMessage writes m in place of a message, which keeps its identifier and
// folder. To change recipients or attachments, read the message with
// [Editor.Message], change it and replace it; properties alone are better set
// with [Editor.SetProperties]. It returns [ErrLossy] when something of m cannot
// be stored, such as the data of an OLE attachment, and when the stored message
// cannot be read whole, through damage or a limit: a message read from it
// lacks that part, and replacing would free it. Such a message can still be
// deleted.
func (e *Editor) ReplaceMessage(id ndb.NID, m *mapi.Message) error {
	if err := e.inPlace(id); err != nil {
		return err
	}
	n, f, err := e.message(id)
	if err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("%w: no message", ndb.ErrInvalid)
	}
	if err := e.readsWhole(n); err != nil {
		return err
	}
	return e.atomically(func() error {
		columns, err := e.columns(f, kindOf(id))
		if err != nil {
			return err
		}
		out, err := e.items.message(m, id, 0)
		if err != nil {
			return err
		}
		if e.lossy {
			return ErrLossy
		}
		if e.nidErr != nil {
			return e.nidErr
		}
		row, err := cells(columns, out.fields)
		if err != nil {
			return err
		}
		if err := e.db.SetNode(ndb.Node{NID: id, Data: out.data, Sub: out.sub, Parent: f.id}); err != nil {
			return err
		}
		e.setRow(f, kindOf(id), id, append([]ltp.Cell{}, row...))
		return nil
	})
}

// DeleteMessage removes a message and frees what it holds. An error from the
// automatic commit leaves the message deleted and the change pending, unless it
// matches [ErrCommitted] (see [Editor]).
func (e *Editor) DeleteMessage(id ndb.NID) error {
	if err := e.inPlace(id); err != nil {
		return err
	}
	_, f, err := e.message(id)
	if err != nil {
		return err
	}
	return e.atomically(func() error {
		if _, err := e.columns(f, kindOf(id)); err != nil {
			return err
		}
		if _, err := e.db.RemoveNode(id); err != nil {
			return err
		}
		e.setRow(f, kindOf(id), id, nil)
		return nil
	})
}

// MoveMessage moves a message to another folder. The message itself is not
// written again. An error from the automatic commit leaves it moved and the
// change pending, unless it matches [ErrCommitted] (see [Editor]).
func (e *Editor) MoveMessage(id, to ndb.NID) error {
	if err := e.inPlace(id); err != nil {
		return err
	}
	n, from, err := e.message(id)
	if err != nil {
		return err
	}
	dst, err := e.holder(to)
	if err != nil {
		return err
	}
	if dst == from {
		return nil
	}
	kind := kindOf(id)
	return e.atomically(func() error {
		columns, err := e.columns(dst, kind)
		if err != nil {
			return err
		}
		have, err := e.nodeFields(n.NID, tagsOf(columns))
		if err != nil {
			return err
		}
		row, err := e.rowFields(from, kind, id)
		if err != nil {
			return err
		}
		for _, v := range row.list {
			have.set(v)
		}
		moved, err := cells(columns, have)
		if err != nil {
			return err
		}
		if _, err := e.db.SetParent(id, to); err != nil {
			return err
		}
		e.setRow(from, kind, id, nil)
		e.setRow(dst, kind, id, append([]ltp.Cell{}, moved...))
		return nil
	})
}

func tagsOf(columns []ltp.Column) []mapi.Tag {
	out := make([]mapi.Tag, len(columns))
	for i, c := range columns {
		out[i] = mapi.MakeTag(mapi.ID(c.ID), c.Type)
	}
	return out
}

// fieldsOf turns the cells of a row back into fields.
func fieldsOf(columns []ltp.Column, row []ltp.Cell) (*fields, error) {
	out := newFields()
	for _, c := range row {
		v := field{id: columns[c.Column].ID, t: columns[c.Column].Type, value: c.Value}
		b, ok, err := v.short()
		if err != nil {
			return nil, err
		}
		if ok {
			out.set(bytesField(v.id, v.t, b))
		}
	}
	return out, nil
}

// rowFields returns the row a message has in its folder, if it has one.
func (e *Editor) rowFields(f *editFolder, kind int, id ndb.NID) (*fields, error) {
	if row, ok := f.rows[kind][uint32(id)]; ok {
		return fieldsOf(f.columns[kind], row)
	}
	return e.tableRow(sibling(f.id, tableTypes[kind]), uint32(id))
}

// tableRow returns a row of a committed table as fields, none when there is no
// such row or table.
func (e *Editor) tableRow(table ndb.NID, id uint32) (*fields, error) {
	if _, ok, err := e.db.Node(table); !ok || err != nil {
		return newFields(), err
	}
	tc, _, err := e.table(table)
	if err != nil {
		return nil, err
	}
	te, err := ltp.EditTable(tc, e.db.Blocks())
	if err != nil {
		return nil, err
	}
	row, ok, err := te.Cells(id)
	if !ok || err != nil {
		return newFields(), err
	}
	return fieldsOf(te.Columns(), row)
}

// nodeFields returns the properties of a node that a table with these columns
// repeats.
func (e *Editor) nodeFields(id ndb.NID, columns []mapi.Tag) (*fields, error) {
	h, err := ltp.OpenNode(e.db.File(), id, ltp.WithLimits(e.store.limits.Structure))
	if err != nil {
		return nil, err
	}
	pc, err := h.PropertyContext()
	if err != nil {
		return nil, err
	}
	out := newFields()
	if pc == nil {
		return out, nil
	}
	for _, tag := range columns {
		p, ok, err := pc.Property(uint16(tag.ID()))
		if err != nil {
			return nil, err
		}
		// A string held in the code page shows in a table's Unicode column.
		narrow := ok && p.Type == mapi.TypeString8 && tag.Type() == mapi.TypeUnicode
		if !ok || p.Type != tag.Type() && !narrow {
			continue
		}
		size, err := p.Value.Size()
		if err != nil {
			return nil, err
		}
		if size > maxRowValue {
			continue
		}
		b, err := p.Value.Bytes()
		if err != nil {
			return nil, err
		}
		if narrow {
			text, err := widen(pc, p.ID, b)
			if err != nil {
				return nil, err
			}
			if b = utf16le(text); len(b) > maxRowValue {
				continue
			}
		}
		out.set(bytesField(p.ID, tag.Type(), b))
	}
	return out, nil
}

// widen decodes a string stored in the code page the object of pc names.
func widen(pc *ltp.PropertyContext, id uint16, b []byte) (string, error) {
	o := mapi.Object{Props: mapi.NewBag(mapi.NewProperty(mapi.ID(id), mapi.TypeString8, b))}
	for _, cp := range []uint16{0x3ffd, 0x3fde} {
		p, ok, err := pc.Property(cp)
		if err != nil {
			return "", err
		}
		if !ok || p.Type != mapi.TypeInt32 {
			continue
		}
		v, err := p.Value.Bytes()
		if err != nil {
			return "", err
		}
		o.Props.Add(mapi.NewProperty(mapi.ID(cp), mapi.TypeInt32, v))
	}
	text, _ := o.String(mapi.ID(id))
	return text, nil
}

// rewrite gives a node the property context or table written again.
func (e *Editor) rewrite(n ndb.Node, r ltp.Rewritten) error {
	for _, k := range r.Kept {
		if err := e.db.AddRef(k.Data); err != nil {
			return err
		}
		if err := e.db.AddRef(k.Sub); err != nil {
			return err
		}
	}
	sub, err := e.db.Blocks().Subnodes(slices.Concat(r.Kept, r.Subnodes))
	if err != nil {
		return err
	}
	n.Data, n.Sub = r.Data, sub
	return e.db.SetNode(n)
}

// properties opens the property context of a node, lets change alter it and
// writes it again.
func (e *Editor) properties(id ndb.NID, change func(*ltp.PropertyEditor, *ltp.PropertyContext, ndb.Node) error) error {
	n, ok, err := e.db.Node(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: node %#x is missing", ltp.ErrRewrite, uint32(id))
	}
	h, err := ltp.OpenHeap(e.db.File(), n.Data, n.Sub, ltp.WithLimits(e.store.limits.Structure))
	if err != nil {
		return err
	}
	pe, err := ltp.EditProperties(h, e.db.Blocks())
	if err != nil {
		return err
	}
	pc, err := h.PropertyContext()
	if err != nil {
		return err
	}
	if err := change(pe, pc, n); err != nil {
		return err
	}
	s := &subnodes{w: &e.items}
	r, err := pe.Finish(s.next)
	if err != nil {
		return err
	}
	return e.rewrite(n, r)
}

// tableNode writes a new, empty table on a node that is not there yet.
func (e *Editor) tableNode(id ndb.NID, columns []mapi.Tag) error {
	s := &subnodes{w: &e.items}
	t, err := ltp.NewTableBuilder(e.db.Blocks(), columns, ltp.TableOptions{Ascending: true, NextSubnode: s.next})
	if err != nil {
		return err
	}
	n, err := t.Finish()
	if err != nil {
		return err
	}
	return e.rewrite(ndb.Node{NID: id}, ltp.Rewritten{Node: n})
}

// CreateFolder makes a folder under parent and returns its identifier. An empty
// class is "IPF.Note".
func (e *Editor) CreateFolder(parent ndb.NID, name, class string) (ndb.NID, error) {
	p, err := e.holder(parent)
	if err != nil {
		return 0, err
	}
	if name == "" {
		return 0, fmt.Errorf("%w: a folder needs a name", ndb.ErrInvalid)
	}
	if class == "" {
		class = "IPF.Note"
	}
	var id ndb.NID
	err = e.atomically(func() error {
		for {
			if id, err = e.allocate(ndb.NIDTypeNormalFolder); err != nil {
				return err
			}
			free := true
			for _, t := range folderNodes {
				_, taken, err := e.db.Node(sibling(id, t))
				if err != nil {
					return err
				}
				free = free && !taken
			}
			if free {
				break
			}
		}
		s := &subnodes{w: &e.items}
		pc := ltp.NewPropertyBuilder(e.db.Blocks(), s.next)
		for _, v := range []field{textField(pidDisplayName, name), int32Field(0x3602, 0), int32Field(0x3603, 0),
			bytesField(0x360a, mapi.TypeBoolean, []byte{0}), textField(0x3613, class)} {
			if err := pc.Set(v.id, v.t, v.value); err != nil {
				return err
			}
		}
		n, err := pc.Finish()
		if err != nil {
			return err
		}
		sub, err := e.db.Blocks().Subnodes(n.Subnodes)
		if err != nil {
			return err
		}
		if err := e.db.SetNode(ndb.Node{NID: id, Data: n.Data, Sub: sub, Parent: parent}); err != nil {
			return err
		}
		for _, t := range []struct {
			t       ndb.NIDType
			columns []mapi.Tag
		}{
			{ndb.NIDTypeHierarchyTable, hierarchyColumns},
			{ndb.NIDTypeContentsTable, contentsColumns},
			{ndb.NIDTypeAssocContentsTable, associatedColumns},
		} {
			if err := e.tableNode(sibling(id, t.t), t.columns); err != nil {
				return err
			}
		}
		e.folders[id] = &editFolder{id: id, parent: parent}
		p.children = append(p.children, id)
		e.setChild(p, id, &childChange{})
		return nil
	})
	if err != nil && !e.applied {
		return 0, err
	}
	return id, err
}

// RenameFolder gives a folder another display name.
func (e *Editor) RenameFolder(id ndb.NID, name string) error {
	if _, err := e.folder(id); err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("%w: a folder needs a name", ndb.ErrInvalid)
	}
	return e.SetProperties(id, mapi.NewProperty(mapi.ID(pidDisplayName), mapi.TypeUnicode, utf16le(name)))
}

// movable returns a folder that may be moved or removed.
func (e *Editor) movable(id ndb.NID) (*editFolder, error) {
	f, err := e.folder(id)
	if err != nil {
		return nil, err
	}
	if id == ndb.NIDRootFolder || f.parent == ndb.NIDRootFolder || id == e.wastebasket || id == nidDeletedItems {
		return nil, fmt.Errorf("%w: %#x is part of every store", ErrFolderOperation, uint32(id))
	}
	return f, nil
}

// MoveFolder moves a folder, with what is in it, under another.
func (e *Editor) MoveFolder(id, to ndb.NID) error {
	f, err := e.movable(id)
	if err != nil {
		return err
	}
	if err := e.inPlace(id); err != nil {
		return err
	}
	dst, err := e.holder(to)
	if err != nil {
		return err
	}
	if to == ndb.NIDRootFolder {
		return fmt.Errorf("%w: nothing moves into the root", ErrFolderOperation)
	}
	seen := map[ndb.NID]bool{}
	for p := dst; p != nil && !seen[p.id]; p = e.folders[p.parent] {
		if p.id == id {
			return fmt.Errorf("%w: a folder cannot be under itself", ErrFolderOperation)
		}
		seen[p.id] = true
	}
	from := e.folders[f.parent]
	if from == dst {
		return nil
	}
	return e.atomically(func() error {
		var old *fields
		if from != nil {
			if c := from.hierarchy[id]; c != nil && c.old != nil {
				old = c.old
			} else if old, err = e.tableRow(sibling(from.id, ndb.NIDTypeHierarchyTable), uint32(id)); err != nil {
				return err
			}
		}
		if _, err := e.db.SetParent(id, to); err != nil {
			return err
		}
		if from != nil {
			from.children = slices.DeleteFunc(from.children, func(c ndb.NID) bool { return c == id })
			e.setChild(from, id, &childChange{removed: true})
		}
		dst.children = append(dst.children, id)
		f.parent, f.dirty = to, true
		e.setChild(dst, id, &childChange{old: old})
		return nil
	})
}

// folderNodes are the types of the nodes that go with a folder and share its
// index.
var folderNodes = []ndb.NIDType{ndb.NIDTypeSearchUpdateQueue, ndb.NIDTypeSearchCriteria, ndb.NIDTypeContentsTableIndex,
	ndb.NIDTypeHierarchyTable, ndb.NIDTypeContentsTable, ndb.NIDTypeAssocContentsTable, ndb.NIDTypeSearchContentsTable,
	ndb.NIDTypeSearchTableIndex}

// DeleteFolder removes a folder with its subfolders and messages. Which those
// are is taken from the node B-tree: a folder or message goes only if it names
// a removed folder as its parent.
func (e *Editor) DeleteFolder(id ndb.NID) error {
	f, err := e.movable(id)
	if err != nil {
		return err
	}
	return e.atomically(func() error {
		below := map[ndb.NID][]ndb.NID{}
		var messages []ndb.Node
		for n, err := range e.db.File().Nodes(0) {
			if err != nil {
				return err
			}
			switch n.NID.Type() {
			case ndb.NIDTypeNormalFolder, ndb.NIDTypeSearchFolder:
				below[n.Parent] = append(below[n.Parent], n.NID)
			case ndb.NIDTypeNormalMessage, ndb.NIDTypeAssocMessage:
				messages = append(messages, n)
			}
		}
		gone := map[ndb.NID]bool{id: true}
		folders := []ndb.NID{id}
		for i := 0; i < len(folders); i++ {
			for _, c := range below[folders[i]] {
				if !gone[c] {
					gone[c] = true
					folders = append(folders, c)
				}
			}
		}
		if gone[e.wastebasket] || gone[ndb.NIDRootFolder] {
			return fmt.Errorf("%w: %#x holds a folder every store has", ErrFolderOperation, uint32(id))
		}
		if err := e.noneAstray(gone); err != nil {
			return err
		}
		// A search folder and a folder with one node index have the same table
		// nodes (MS-PST section 2.4.4): they stay while either folder does.
		kept := map[uint32]bool{}
		for _, list := range below {
			for _, c := range list {
				if !gone[c] {
					kept[c.Index()] = true
				}
			}
		}
		for _, m := range messages {
			if gone[m.Parent] {
				if _, err := e.db.RemoveNode(m.NID); err != nil {
					return err
				}
			}
		}
		for _, d := range folders {
			if _, err := e.db.RemoveNode(d); err != nil {
				return err
			}
			for _, t := range folderNodes {
				if kept[d.Index()] {
					break
				}
				if _, err := e.db.RemoveNode(sibling(d, t)); err != nil {
					return err
				}
			}
		}
		for _, d := range folders {
			delete(e.folders, d)
		}
		if p := e.folders[f.parent]; p != nil {
			p.children = slices.DeleteFunc(p.children, func(c ndb.NID) bool { return c == id })
			e.setChild(p, id, &childChange{removed: true})
		}
		return nil
	})
}

// computed are the properties of a folder or message that the store keeps.
func computed(node ndb.NID, id uint16) bool {
	switch id {
	case ltp.ColumnRowID, ltp.ColumnRowVersion:
		return true
	case pidMessageSize:
		return node != ndb.NIDMessageStore
	case 0x3602, 0x3603, 0x360a, 0x3617:
		return node.Type() == ndb.NIDTypeNormalFolder || node.Type() == ndb.NIDTypeSearchFolder
	}
	return false
}

// SetProperties adds or replaces properties of a folder, a message or the
// store itself (node [ndb.NIDMessageStore]). Everything else of the object is
// kept exactly. Properties the store works out itself, such as sizes and
// counts, are refused.
func (e *Editor) SetProperties(id ndb.NID, props ...mapi.Property) error {
	return e.change(id, props, nil)
}

// DeleteProperties removes properties of a folder, a message or the store.
// Those that are not there are passed over.
func (e *Editor) DeleteProperties(id ndb.NID, keys ...mapi.Key) error {
	return e.change(id, nil, keys)
}

func (e *Editor) change(id ndb.NID, set []mapi.Property, remove []mapi.Key) error {
	var folder, holder *editFolder
	var err error
	switch id.Type() {
	case ndb.NIDTypeNormalFolder, ndb.NIDTypeSearchFolder:
		if folder, err = e.folder(id); err != nil {
			return err
		}
	case ndb.NIDTypeNormalMessage, ndb.NIDTypeAssocMessage:
		if _, holder, err = e.message(id); err != nil {
			return err
		}
	default:
		if id != ndb.NIDMessageStore {
			return fmt.Errorf("%w: %#x", ErrItemNotFound, uint32(id))
		}
	}
	return e.atomically(func() error {
		bag := mapi.NewBag(set...)
		o := &mapi.Object{Props: bag}
		values, err := e.items.convert(o, false)
		if err != nil {
			return err
		}
		if e.lossy || len(values.list) != len(set) {
			return fmt.Errorf("%w: a property that cannot be stored", ndb.ErrInvalid)
		}
		var gone []uint16
		for _, k := range remove {
			switch k := k.(type) {
			case mapi.ID:
				gone = append(gone, uint16(k))
			case mapi.PropertyName:
				if pid, ok := e.items.names.ids[k]; ok {
					gone = append(gone, pid)
				}
			}
		}
		for _, v := range values.list {
			if computed(id, v.id) {
				return fmt.Errorf("%w: property %#04x is the store's to set", ndb.ErrInvalid, v.id)
			}
		}
		if slices.ContainsFunc(gone, func(p uint16) bool { return computed(id, p) }) {
			return fmt.Errorf("%w: a property the store sets", ndb.ErrInvalid)
		}
		var row *fields
		var columns []ltp.Column
		if holder != nil {
			if columns, err = e.columns(holder, kindOf(id)); err != nil {
				return err
			}
			if row, err = e.rowFields(holder, kindOf(id), id); err != nil {
				return err
			}
		}
		err = e.properties(id, func(pe *ltp.PropertyEditor, _ *ltp.PropertyContext, _ ndb.Node) error {
			for _, pid := range gone {
				pe.Delete(pid)
			}
			for _, v := range values.list {
				if err := pe.Set(v.id, v.t, v.value); err != nil {
					return err
				}
			}
			if holder != nil && pe.Has(pidMessageSize) {
				below, err := e.below(pe.Kept())
				if err != nil {
					return err
				}
				pe.SetTotalSize(pidMessageSize, below)
			}
			return nil
		})
		if err != nil {
			return err
		}
		switch {
		case holder != nil:
			fresh, err := e.nodeFields(id, tagsOf(columns))
			if err != nil {
				return err
			}
			merged := newFields()
			for _, v := range row.list {
				if !slices.Contains(gone, v.id) {
					merged.set(v)
				}
			}
			for _, v := range fresh.list {
				merged.set(v)
			}
			cells, err := cells(columns, merged)
			if err != nil {
				return err
			}
			e.setRow(holder, kindOf(id), id, append([]ltp.Cell{}, cells...))
		case folder != nil:
			folder.dirty = true
			if p := e.folders[folder.parent]; p != nil && p != folder {
				c := &childChange{}
				if have := p.hierarchy[id]; have != nil {
					c.old = have.old
				}
				if len(gone) > 0 {
					if c.old == nil {
						if c.old, err = e.tableRow(sibling(p.id, ndb.NIDTypeHierarchyTable), uint32(id)); err != nil {
							return err
						}
					}
					kept := newFields()
					for _, v := range c.old.list {
						if !slices.Contains(gone, v.id) {
							kept.set(v)
						}
					}
					c.old = kept
				}
				e.setChild(p, id, c)
			}
		}
		return nil
	})
}

// below is the number of data bytes of subnodes and all under them, which the
// size of a message counts.
func (e *Editor) below(entries ndb.Subnodes) (int64, error) {
	var total int64
	f := e.db.File()
	stack := slices.Clone(entries)
	for steps := 0; len(stack) > 0; steps++ {
		if steps > 1<<20 {
			return 0, fmt.Errorf("%w: too many subnodes", ltp.ErrRewrite)
		}
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		d, err := f.Data(s.Data)
		if err != nil {
			return 0, err
		}
		total += d.Len()
		under, err := f.Subnodes(s.Sub)
		if err != nil {
			return 0, err
		}
		stack = append(stack, under...)
	}
	return total, nil
}

// Rollback drops every change since the last commit.
func (e *Editor) Rollback() error {
	if err := e.db.Rollback(); err != nil {
		return err
	}
	return e.reload()
}

// Close drops what is not committed and closes the file [OpenEditor] opened.
func (e *Editor) Close() error {
	e.closed = true
	return e.db.Close()
}

// Commit makes the changes the state of the file. An error matching
// [ErrCommitted] means it did, and that finishing failed. Any other error from
// writing leaves the old state, except that a failed flush of the header, the
// last step of the commit, leaves the old state or the new one.
func (e *Editor) Commit() error { return e.CommitContext(context.Background()) }

// CommitContext is Commit, given up if ctx is done before the writing that
// cannot be interrupted begins. The changes are then still pending, as they are
// after any error in gathering them or panic from a caller's content.
func (e *Editor) CommitContext(ctx context.Context) error {
	if !e.db.HasChanges() {
		if err := e.db.CommitContext(ctx); err != nil {
			return err
		}
		return e.reload()
	}
	mark := e.db.Mark()
	returned := false
	defer func() {
		if !returned {
			_ = e.db.RevertTo(mark) // a failure stops the editor
		}
	}()
	err := e.flush(ctx)
	returned = true
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if re := e.db.RevertTo(mark); re != nil {
			return errors.Join(err, re)
		}
		return err
	}
	if err := e.db.CommitContext(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	if err := e.reload(); err != nil {
		return fmt.Errorf("%w: %w", ErrCommitted, err)
	}
	return nil
}

// reload reads the store again after a commit or rollback. An editor that
// cannot is stopped, as it no longer knows what the file holds.
func (e *Editor) reload() error {
	if err := e.load(); err != nil {
		return ndbhook.Stop(e.db, err)
	}
	return nil
}

// flush writes the tables, folder properties and name map that the changes so
// far call for. It changes nothing of the editor but the database.
func (e *Editor) flush(ctx context.Context) error {
	ids := e.Folders()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f := e.folders[id]; f.dirty {
			if err := e.flushFolder(f); err != nil {
				return fmt.Errorf("pst: folder %#x: %w", uint32(id), err)
			}
		}
	}
	// The hierarchy rows repeat what the folders now say.
	parents := map[ndb.NID]map[ndb.NID]*childChange{}
	for _, id := range ids {
		f := e.folders[id]
		for c, change := range f.hierarchy {
			if parents[id] == nil {
				parents[id] = map[ndb.NID]*childChange{}
			}
			parents[id][c] = change
		}
		if f.dirty && f.parent != id && e.folders[f.parent] != nil {
			if parents[f.parent] == nil {
				parents[f.parent] = map[ndb.NID]*childChange{}
			}
			if parents[f.parent][id] == nil {
				parents[f.parent][id] = &childChange{}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(parents)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := e.flushHierarchy(id, parents[id]); err != nil {
			return fmt.Errorf("pst: folders of %#x: %w", uint32(id), err)
		}
	}
	return e.writeNames()
}

// editTable applies changes to a table and writes it.
func (e *Editor) editTable(id ndb.NID, apply func(*ltp.TableEditor) error) error {
	tc, n, err := e.table(id)
	if err != nil {
		return err
	}
	te, err := ltp.EditTable(tc, e.db.Blocks())
	if err != nil {
		return err
	}
	if err := apply(te); err != nil {
		return err
	}
	if !te.Changed() {
		return nil
	}
	s := &subnodes{w: &e.items}
	r, err := te.Finish(s.next)
	if err != nil {
		return err
	}
	return e.rewrite(n, r)
}

// unreadIn reports whether the cells of a contents row are of an unread
// message.
func unreadIn(columns []ltp.Column, row []ltp.Cell) (int, error) {
	f, err := fieldsOf(columns, row)
	if err != nil {
		return 0, err
	}
	v, ok := f.get(pidMessageFlags)
	if !ok {
		return 1, nil
	}
	b, _, err := v.short()
	if err != nil || len(b) == 0 || b[0]&flagRead == 0 {
		return 1, err
	}
	return 0, nil
}

func (e *Editor) flushFolder(f *editFolder) error {
	var counts [2]int
	var changed [2]bool
	unread := 0
	for kind := range f.rows {
		if len(f.rows[kind]) == 0 {
			continue
		}
		changed[kind] = true
		err := e.editTable(sibling(f.id, tableTypes[kind]), func(te *ltp.TableEditor) error {
			for _, id := range slices.Sorted(maps.Keys(f.rows[kind])) {
				row := f.rows[kind][id]
				old, had, err := te.Cells(id)
				if err != nil {
					return err
				}
				if had && kind == 0 {
					n, err := unreadIn(te.Columns(), old)
					if err != nil {
						return err
					}
					unread -= n
				}
				if row == nil {
					err = te.Remove(id)
				} else {
					if kind == 0 {
						n, err := unreadIn(te.Columns(), row)
						if err != nil {
							return err
						}
						unread += n
					}
					err = te.Upsert(id, slices.Clone(row))
				}
				if err != nil {
					return err
				}
			}
			counts[kind] = te.Len()
			return nil
		})
		if err != nil {
			return err
		}
	}
	return e.properties(f.id, func(pe *ltp.PropertyEditor, pc *ltp.PropertyContext, _ ndb.Node) error {
		set := func(v field) error { return pe.Set(v.id, v.t, v.value) }
		if changed[0] {
			have := int32(0)
			if p, ok, err := pc.Property(0x3603); err != nil {
				return err
			} else if ok {
				b, err := p.Value.Bytes()
				if err != nil {
					return err
				}
				if len(b) == 4 {
					have = int32(le.Uint32(b))
				}
			}
			now := max(0, min(int64(have)+int64(unread), int64(counts[0])))
			if err := set(int32Field(0x3602, int32(counts[0]))); err != nil {
				return err
			}
			if err := set(int32Field(0x3603, int32(now))); err != nil {
				return err
			}
		}
		if changed[1] && pe.Has(0x3617) {
			if err := set(int32Field(0x3617, int32(counts[1]))); err != nil {
				return err
			}
		}
		if f.hierarchy != nil {
			b := byte(0)
			if len(f.children) > 0 {
				b = 1
			}
			return set(bytesField(0x360a, mapi.TypeBoolean, []byte{b}))
		}
		return nil
	})
}

func (e *Editor) flushHierarchy(parent ndb.NID, changes map[ndb.NID]*childChange) error {
	return e.editTable(sibling(parent, ndb.NIDTypeHierarchyTable), func(te *ltp.TableEditor) error {
		columns := te.Columns()
		for _, id := range slices.Sorted(maps.Keys(changes)) {
			c := changes[id]
			// A folder that has since gone elsewhere has no row here.
			if f := e.folders[id]; c.removed || f == nil || f.parent != parent {
				if err := te.Remove(uint32(id)); err != nil {
					return err
				}
				continue
			}
			row := newFields()
			have, ok, err := te.Cells(uint32(id))
			if err != nil {
				return err
			}
			before := c.old
			if before == nil && ok {
				if before, err = fieldsOf(columns, have); err != nil {
					return err
				}
			}
			if before != nil {
				for _, v := range before.list {
					row.set(v)
				}
			}
			fresh, err := e.nodeFields(id, tagsOf(columns))
			if err != nil {
				return err
			}
			for _, v := range fresh.list {
				row.set(v)
			}
			out, err := cells(columns, row)
			if err != nil {
				return err
			}
			if err := te.Upsert(uint32(id), out); err != nil {
				return err
			}
		}
		return nil
	})
}
