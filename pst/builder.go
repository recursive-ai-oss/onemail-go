package pst

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// WriteOption sets how a store is written.
type WriteOption func(*writeConfig)

type writeConfig struct {
	displayName string
	encryption  ndb.Encryption
	storeID     mapi.GUID
	timestamp   time.Time
	required    bool
	depth       int
	spool       func() (ndb.Spool, error)
}

// WithDisplayName names the store. The default is "Personal Folders".
func WithDisplayName(name string) WriteOption {
	return func(c *writeConfig) { c.displayName = name }
}

// WithEncryption sets how data blocks are obfuscated: ndb.EncryptionPermute,
// the default and what Outlook writes, ndb.EncryptionCyclic or
// ndb.EncryptionNone. It protects nothing.
func WithEncryption(e ndb.Encryption) WriteOption {
	return func(c *writeConfig) { c.encryption = e }
}

// WithStoreID sets the store's identifier, its record key and the provider of
// its entry identifiers. The default is a random one; a fixed one, with
// [WithTimestamp], makes the same items give the same bytes.
func WithStoreID(id mapi.GUID) WriteOption {
	return func(c *writeConfig) { c.storeID = id }
}

// WithTimestamp sets the time given to items that carry neither a modification
// nor a submit time. The default is when the writer was made.
func WithTimestamp(t time.Time) WriteOption {
	return func(c *writeConfig) { c.timestamp = t }
}

// WithoutRequiredProperties writes items with only the properties they have.
// By default those MS-PST says every message and attachment has are added, as
// Outlook expects them.
func WithoutRequiredProperties() WriteOption {
	return func(c *writeConfig) { c.required = false }
}

// WithMaxEmbeddingDepth sets the levels of embedded messages written. The
// default, and what 0 keeps, is 32; a negative value raises it to the most
// there is, 1,000.
func WithMaxEmbeddingDepth(n int) WriteOption {
	return func(c *writeConfig) {
		switch {
		case n > 0:
			c.depth = min(n, maxDepth)
		case n < 0:
			c.depth = maxDepth
		}
	}
}

// WithSpool sets where a writer puts what it cannot keep in memory. The default
// is temporary files.
func WithSpool(open func() (ndb.Spool, error)) WriteOption {
	return func(c *writeConfig) { c.spool = open }
}

func newWriteConfig(opts []WriteOption) writeConfig {
	c := writeConfig{displayName: "Personal Folders", encryption: ndb.EncryptionPermute, required: true, depth: 32}
	for _, o := range opts {
		o(&c)
	}
	if c.storeID == (mapi.GUID{}) {
		rand.Read(c.storeID[:])
	}
	if c.timestamp.IsZero() {
		c.timestamp = time.Now()
	}
	return c
}

// Builder writes a new Unicode store: folders, then in them messages, each
// written as it is added. Its memory does not grow with the number of
// messages beyond the row index of the folder being finished.
//
// The file is written from front to back and its header last, so a build that
// stops early leaves a file that no reader takes for a store. A Builder is not
// safe for concurrent use.
type Builder struct {
	w     *ndb.Writer
	cfg   writeConfig
	items itemWriter

	folders []*FolderWriter // in the order made
	root    *FolderWriter
	ipm     *FolderWriter
	deleted *FolderWriter
	search  *FolderWriter
	spam    *FolderWriter

	next [32]uint32 // the next node index by type
	sub  uint32     // the highest value subnode index used

	spool    ndb.Spool
	spoolEnd int64

	defects []item.Defect
	done    bool
	err     error
}

// Create creates the named file and returns a builder of a store in it, which
// holds it open exclusively. A file that exists is not replaced: the error then
// matches fs.ErrExist.
func Create(name string, opts ...WriteOption) (*Builder, error) {
	cfg := newWriteConfig(opts)
	w, err := ndb.CreateFile(name, cfg.writerOptions()...)
	if err != nil {
		return nil, err
	}
	return newBuilder(w, cfg), nil
}

// NewBuilder returns a builder of a store on out, which it cuts to nothing.
func NewBuilder(out ndb.Output, opts ...WriteOption) (*Builder, error) {
	cfg := newWriteConfig(opts)
	w, err := ndb.NewWriter(out, cfg.writerOptions()...)
	if err != nil {
		return nil, err
	}
	return newBuilder(w, cfg), nil
}

func (c *writeConfig) writerOptions() []ndb.WriterOption {
	return []ndb.WriterOption{ndb.WithEncryption(c.encryption), ndb.WithSpool(c.spool)}
}

func newBuilder(w *ndb.Writer, cfg writeConfig) *Builder {
	b := &Builder{w: w, cfg: cfg}
	b.items = itemWriter{
		blocks:     w.Blocks(),
		newNID:     b.newNID,
		useSubnode: func(id ndb.NID) { b.sub = max(b.sub, id.Index()) },
		required:   cfg.required,
		timestamp:  cfg.timestamp,
		depth:      cfg.depth,
		report:     b.report,
	}
	b.next[ndb.NIDTypeNormalFolder] = 0x404
	b.next[ndb.NIDTypeNormalMessage] = 0x10000
	b.next[ndb.NIDTypeAssocMessage] = 0x8000
	b.next[ndb.NIDTypeAttachment] = 0x401
	b.root = b.folder(nil, ndb.NIDRootFolder, "", "")
	b.ipm = b.folder(b.root, nidIPMSubtree, "Top of Personal Folders", "")
	b.search = b.folder(b.root, nidSearchRoot, "Search Root", "")
	b.spam = b.folder(b.root, nidSpamSearch, "SPAM Search Folder 2", "")
	b.deleted = b.folder(b.ipm, nidDeletedItems, "Deleted Items", "")
	return b
}

func (b *Builder) newNID(t ndb.NIDType) ndb.NID {
	n := b.next[t&31]
	b.next[t&31]++
	return ndb.NID(n<<5) | ndb.NID(t)
}

func (b *Builder) report(c item.Code) {
	d := defect(c)
	if !slices.Contains(b.defects, d) {
		b.defects = append(b.defects, d)
	}
}

// Defects returns what of the items written so far was added, changed or left
// out, each kind once.
func (b *Builder) Defects() []item.Defect { return slices.Clone(b.defects) }

// BlockCount returns the number of blocks written so far.
func (b *Builder) BlockCount() int { return b.w.BlockCount() }

// Root returns the root folder, above the folders a mail program shows.
func (b *Builder) Root() *FolderWriter { return b.root }

// IPMSubtree returns "Top of Personal Folders", where a user's folders belong.
func (b *Builder) IPMSubtree() *FolderWriter { return b.ipm }

// DeletedItems returns the Deleted Items folder.
func (b *Builder) DeletedItems() *FolderWriter { return b.deleted }

// SearchRoot returns the folder search folders belong in.
func (b *Builder) SearchRoot() *FolderWriter { return b.search }

// SpamSearchFolder returns the search folder every store has. It takes no
// folders and no messages.
func (b *Builder) SpamSearchFolder() *FolderWriter { return b.spam }

func (b *Builder) usable() error {
	if b.done {
		return ndb.ErrState
	}
	return b.err
}

// guard runs an operation that writes blocks. One that fails after writing some
// leaves blocks nothing refers to, so the build cannot go on.
func (b *Builder) guard(write func() error) error {
	before := b.w.BlockCount()
	err := write()
	if err != nil && b.w.BlockCount() != before && b.err == nil {
		b.err = err
	}
	return err
}

// FolderWriter is a folder of a store being built.
type FolderWriter struct {
	b           *Builder
	nid         ndb.NID
	name, class string
	parent      *FolderWriter
	children    []*FolderWriter

	// The rows of the contents and associated contents tables, spooled.
	contents, associated rowStore
	unread               int
}

func (b *Builder) folder(parent *FolderWriter, nid ndb.NID, name, class string) *FolderWriter {
	f := &FolderWriter{b: b, nid: nid, name: name, class: class, parent: parent}
	if parent != nil {
		parent.children = append(parent.children, f)
	}
	b.folders = append(b.folders, f)
	return f
}

// NID returns the folder's node identifier.
func (f *FolderWriter) NID() ndb.NID { return f.nid }

// Name returns the folder's name; the root's is empty.
func (f *FolderWriter) Name() string { return f.name }

// Path returns the names from below the root to the folder, joined by slashes.
func (f *FolderWriter) Path() string {
	var names []string
	for ; f.parent != nil; f = f.parent {
		names = append(names, f.name)
	}
	slices.Reverse(names)
	return strings.Join(names, "/")
}

// ContainerClass returns the class of item the folder is for, or "".
func (f *FolderWriter) ContainerClass() string { return f.class }

// IsSearch reports whether this is a search folder.
func (f *FolderWriter) IsSearch() bool { return f.nid.Type() == ndb.NIDTypeSearchFolder }

// Parent returns the folder above, nil for the root.
func (f *FolderWriter) Parent() *FolderWriter { return f.parent }

// Folders returns the folders directly below, in the order made.
func (f *FolderWriter) Folders() []*FolderWriter { return slices.Clone(f.children) }

// MessageCount returns the number of messages added to the folder.
func (f *FolderWriter) MessageCount() int { return f.contents.count }

// AssociatedCount returns the number of folder associated messages added.
func (f *FolderWriter) AssociatedCount() int { return f.associated.count }

// Folder returns the first folder directly below with the name, or nil.
func (f *FolderWriter) Folder(name string) *FolderWriter {
	for _, c := range f.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

// CreateFolder makes a folder below this one. class is the message class its
// items start with, as "IPF.Appointment"; "" is "IPF.Note". A name may be
// repeated.
func (f *FolderWriter) CreateFolder(name, class string) (*FolderWriter, error) {
	if err := f.b.usable(); err != nil {
		return nil, err
	}
	if f.IsSearch() {
		return nil, fmt.Errorf("%w: a search folder holds no folders", ndb.ErrState)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: a folder needs a name", ndb.ErrInvalid)
	}
	if class == "" {
		class = "IPF.Note"
	}
	return f.b.folder(f, f.b.newNID(ndb.NIDTypeNormalFolder), name, class), nil
}

// GetOrCreateFolder returns the folder below with the name, making it when
// there is none.
func (f *FolderWriter) GetOrCreateFolder(name, class string) (*FolderWriter, error) {
	if c := f.Folder(name); c != nil && f.b.usable() == nil {
		return c, nil
	}
	return f.CreateFolder(name, class)
}

// GetOrCreatePath makes the folders of a path of names joined by slashes, as
// far as they are not there, and returns the last.
func (f *FolderWriter) GetOrCreatePath(path, class string) (*FolderWriter, error) {
	for _, name := range strings.Split(path, "/") {
		if name == "" {
			continue
		}
		c, err := f.GetOrCreateFolder(name, class)
		if err != nil {
			return nil, err
		}
		f = c
	}
	return f, nil
}

// AddMessage writes a message into the folder and returns its node identifier.
// What of it cannot be stored is reported by [Builder.Defects].
func (f *FolderWriter) AddMessage(m *mapi.Message) (ndb.NID, error) {
	return f.addMessage(m, &f.contents, ndb.NIDTypeNormalMessage)
}

// AddAssociatedMessage writes a folder associated message, the kind a program
// keeps its settings in.
func (f *FolderWriter) AddAssociatedMessage(m *mapi.Message) (ndb.NID, error) {
	return f.addMessage(m, &f.associated, ndb.NIDTypeAssocMessage)
}

func (f *FolderWriter) addMessage(m *mapi.Message, rows *rowStore, kind ndb.NIDType) (nid ndb.NID, err error) {
	b := f.b
	if err := b.usable(); err != nil {
		return 0, err
	}
	if f.IsSearch() {
		return 0, fmt.Errorf("%w: a search folder holds no messages of its own", ndb.ErrState)
	}
	if m == nil {
		return 0, fmt.Errorf("%w: no message", ndb.ErrInvalid)
	}
	columns := contentsColumns
	if kind == ndb.NIDTypeAssocMessage {
		columns = associatedColumns
	}
	nid = b.newNID(kind)
	err = b.guard(func() error {
		out, err := b.items.message(m, nid, 0)
		if err != nil {
			return err
		}
		if err := b.w.AddNode(ndb.Node{NID: nid, Data: out.data, Sub: out.sub, Parent: f.nid}); err != nil {
			return err
		}
		if err := b.addRow(rows, columns, nid, out.fields); err != nil {
			return err
		}
		if kind == ndb.NIDTypeNormalMessage {
			flags, ok := out.fields.get(pidMessageFlags)
			v, _, err := flags.short()
			if err != nil {
				return err
			}
			if !ok || len(v) == 0 || v[0]&flagRead == 0 {
				f.unread++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return nid, nil
}

// Complete writes the folders, the name map and the rest of the store and then
// its header. Nothing can be added afterwards.
//
// The file is a store once Complete has returned nil. A power cut or failed
// write during Complete can leave the header half written, and [Open] may then
// give a damaged store with little or nothing readable in it rather than [ErrFormat].
func (b *Builder) Complete() (ndb.Summary, error) {
	return b.CompleteContext(context.Background())
}

// CompleteContext is [Builder.Complete], stopping with the error of ctx when
// ctx is done, which is looked for between folders and before the header is
// written. A builder stopped that way has failed, and its output is not a
// store.
func (b *Builder) CompleteContext(ctx context.Context) (ndb.Summary, error) {
	if err := b.usable(); err != nil {
		return ndb.Summary{}, err
	}
	var s ndb.Summary
	err := b.complete(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		s, err = b.w.Complete()
	}
	if err != nil {
		b.err = err
		return ndb.Summary{}, err
	}
	b.done = true
	return s, nil
}

// node writes a node from a builder's result.
func (b *Builder) node(nid, parent ndb.NID, n ltp.Node) error {
	sub, err := b.w.Blocks().Subnodes(n.Subnodes)
	if err != nil {
		return err
	}
	return b.w.AddNode(ndb.Node{NID: nid, Data: n.Data, Sub: sub, Parent: parent})
}

func (b *Builder) propertyNode(nid, parent ndb.NID, list ...field) error {
	s := &subnodes{w: &b.items}
	pc := ltp.NewPropertyBuilder(b.w.Blocks(), s.next)
	for _, v := range list {
		if err := pc.Set(v.id, v.t, v.value); err != nil {
			return err
		}
	}
	n, err := pc.Finish()
	if err != nil {
		return err
	}
	return b.node(nid, parent, n)
}

// table writes a table node with the rows add gives it.
func (b *Builder) table(nid ndb.NID, columns []mapi.Tag, add func(*ltp.TableBuilder) error) error {
	s := &subnodes{w: &b.items}
	t, err := ltp.NewTableBuilder(b.w.Blocks(), columns, ltp.TableOptions{Ascending: true, NextSubnode: s.next})
	if err != nil {
		return err
	}
	if add != nil {
		if err := add(t); err != nil {
			return err
		}
	}
	n, err := t.Finish()
	if err != nil {
		return err
	}
	return b.node(nid, 0, n)
}

// folderFields are the properties of a folder, which its row in the table of
// its parent repeats.
func (f *FolderWriter) folderFields() *fields {
	out := newFields()
	out.set(textField(pidDisplayName, f.name))
	out.set(int32Field(0x3602, int32(f.contents.count)))
	out.set(int32Field(0x3603, int32(f.unread)))
	subfolders := byte(0)
	if len(f.children) > 0 {
		subfolders = 1
	}
	out.set(bytesField(0x360a, mapi.TypeBoolean, []byte{subfolders}))
	if f.class != "" {
		out.set(textField(0x3613, f.class))
	}
	return out
}

func (b *Builder) complete(ctx context.Context) error {
	// Children come after their parents in the order made.
	for _, f := range slices.Backward(b.folders) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := b.writeFolder(f); err != nil {
			return err
		}
	}
	for _, t := range templates {
		if err := b.table(t.nid, t.columns, nil); err != nil {
			return err
		}
	}
	// The folder new mail of every class is delivered to is the root.
	err := b.table(nidReceiveFolders, receiveColumns, func(t *ltp.TableBuilder) error {
		f := newFields()
		f.set(textField(pidMessageClass, ""))
		f.set(int32Field(0x6605, int32(ndb.NIDRootFolder)))
		row, err := cells(t.Columns(), f)
		if err != nil {
			return err
		}
		return t.AddRow(1, row)
	})
	if err != nil {
		return err
	}
	if err := b.table(nidOutgoingQueue, outgoingColumns, nil); err != nil {
		return err
	}
	// The search activity list names the search folders of the store, as
	// four-byte node identifiers (MS-PST section 2.4.8).
	active, err := b.w.Blocks().Data(le.AppendUint32(nil, uint32(nidSpamSearch)))
	if err != nil {
		return err
	}
	if err := b.w.AddNode(ndb.Node{NID: nidSearchActivity, Data: active.Root}); err != nil {
		return err
	}
	for _, n := range []ndb.NID{nidSearchQueue, nidUnnamedEmpty} {
		if err := b.w.AddNode(ndb.Node{NID: n}); err != nil {
			return err
		}
	}
	if err := b.unnamedMap(); err != nil {
		return err
	}
	if err := b.messageStore(); err != nil {
		return err
	}
	if err := b.nameMap(); err != nil {
		return err
	}
	// Embedded messages, attachments and value subnodes are not nodes of the
	// node B-tree, and the header counts them too.
	for _, t := range []ndb.NIDType{ndb.NIDTypeNormalMessage, ndb.NIDTypeAssocMessage, ndb.NIDTypeAttachment} {
		b.w.SetCounter(t, max(b.w.Counter(t), b.next[t]))
	}
	b.w.SetCounter(ndb.NIDTypeLTP, max(b.w.Counter(ndb.NIDTypeLTP), b.sub))
	return nil
}

func (b *Builder) writeFolder(f *FolderWriter) error {
	parent := f.nid // the root is its own parent
	if f.parent != nil {
		parent = f.parent.nid
	}
	if err := b.propertyNode(f.nid, parent, f.folderFields().list...); err != nil {
		return err
	}
	if f.IsSearch() {
		// The update queue, the criteria and the contents of an empty search.
		if err := b.w.AddNode(ndb.Node{NID: sibling(f.nid, ndb.NIDTypeSearchUpdateQueue)}); err != nil {
			return err
		}
		if err := b.propertyNode(sibling(f.nid, ndb.NIDTypeSearchCriteria), 0, int32Field(0x660b, 0)); err != nil {
			return err
		}
		return b.table(sibling(f.nid, ndb.NIDTypeSearchContentsTable), searchColumns, nil)
	}
	err := b.table(sibling(f.nid, ndb.NIDTypeHierarchyTable), hierarchyColumns, func(t *ltp.TableBuilder) error {
		children := slices.Clone(f.children)
		slices.SortFunc(children, func(x, y *FolderWriter) int { return compareNID(x.nid, y.nid) })
		for _, c := range children {
			row, err := cells(t.Columns(), c.folderFields())
			if err != nil {
				return err
			}
			if err := t.AddRow(uint32(c.nid), row); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, c := range []struct {
		t       ndb.NIDType
		columns []mapi.Tag
		rows    *rowStore
	}{
		{ndb.NIDTypeContentsTable, contentsColumns, &f.contents},
		{ndb.NIDTypeAssocContentsTable, associatedColumns, &f.associated},
	} {
		err := b.table(sibling(f.nid, c.t), c.columns, func(t *ltp.TableBuilder) error {
			return b.rows(c.rows, t)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// unnamedMap writes a node Outlook's stores have and its repair tool asks for:
// an empty tree on a heap of a client type MS-PST does not name.
func (b *Builder) unnamedMap() error {
	h := ltp.NewHeapBuilder(b.w.Blocks(), 0x9c)
	root, p, err := h.Pin(4)
	if err != nil {
		return err
	}
	t, err := ltp.NewBTHBuilder(h, 16, 4)
	if err != nil {
		return err
	}
	le.PutUint32(p, uint32(t.HID()))
	h.SetRoot(root)
	if err := t.Finish(); err != nil {
		return err
	}
	info, err := h.Finish()
	if err != nil {
		return err
	}
	return b.w.AddNode(ndb.Node{NID: nidUnnamedMap, Data: info.Root})
}

// entryID returns the entry identifier of a node of this store (MS-PST section
// 2.4.3.2).
func (b *Builder) entryID(n ndb.NID) []byte {
	out := append(make([]byte, 4, 24), b.cfg.storeID[:]...)
	return le.AppendUint32(out, uint32(n))
}

func (b *Builder) messageStore() error {
	binary := func(id uint16, v []byte) field { return bytesField(id, mapi.TypeBinary, v) }
	return b.propertyNode(ndb.NIDMessageStore, 0,
		int32Field(0x0e38, 0),
		binary(0x0ff9, b.cfg.storeID[:]),
		textField(pidDisplayName, b.cfg.displayName),
		// The top folder, Deleted Items and the search root are there.
		int32Field(0x35df, 0x89),
		binary(0x35e0, b.entryID(nidIPMSubtree)),
		binary(0x35e3, b.entryID(nidDeletedItems)),
		binary(0x35e7, b.entryID(nidSearchRoot)),
		int32Field(0x67ff, 0), // no password
	)
}

// Close releases the builder's files. Without a Complete before it, the file
// stays without a header.
func (b *Builder) Close() error {
	b.done = true
	var err error
	if b.spool != nil {
		err = b.spool.Close()
		b.spool = nil
	}
	if e := b.w.Close(); err == nil {
		err = e
	}
	return err
}
