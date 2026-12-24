package pst_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// damage changes a copy of a store through the node database.
func damage(t *testing.T, data []byte, change func(db *ndb.Editor)) []byte {
	t.Helper()
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	db, err := ndb.NewEditor(d, int64(len(data)))
	must(t, err)
	change(db)
	must(t, db.Commit())
	must(t, db.Close())
	return d.data
}

// stamped makes the same changes give the same bytes of content.
var stamped = pst.WithItemOptions(pst.WithTimestamp(time.Unix(1e9, 0)))

func edit(t *testing.T, data []byte, opts ...pst.EditOption) (*pst.Editor, *disk) {
	t.Helper()
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	e, err := pst.NewEditor(d, int64(len(data)), opts...)
	must(t, err)
	return e, d
}

func refusedFor(t *testing.T, data []byte, reason ndb.Reason) *ndb.RefusedError {
	t.Helper()
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	_, err := pst.NewEditor(d, int64(len(data)))
	var refused *ndb.RefusedError
	if !errors.As(err, &refused) || !slices.ContainsFunc(refused.Refusals, func(r ndb.Refusal) bool { return r.Reason == reason }) {
		t.Fatalf("not refused for %s: %v", reason, err)
	}
	if len(d.log) != 0 {
		t.Fatal("written to")
	}
	return refused
}

// Where a node and the folder tables place something differently, nothing that
// could take what another folder lists is done.
func TestEditMembershipDisagrees(t *testing.T) {
	base := editable(t)
	e, d := edit(t, base)
	inbox, archive, old := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive"), folderByName(t, e, "Old")
	empty, err := e.CreateFolder(archive, "Empty", "")
	must(t, err)
	associated, err := e.AddAssociatedMessage(inbox, sample(30, 1))
	must(t, err)
	must(t, e.Commit())
	message := messages(t, e, inbox)[0]
	base = d.data

	parent := func(id, to ndb.NID) []byte {
		return damage(t, base, func(db *ndb.Editor) {
			_, err := db.SetParent(id, to)
			must(t, err)
		})
	}
	cases := []struct {
		name  string
		data  []byte
		id    ndb.NID
		folds []ndb.NID // deleting each of these is refused
	}{
		{"message", parent(message, empty), message, []ndb.NID{empty, inbox}},
		{"associated", parent(associated, empty), associated, []ndb.NID{empty, inbox}},
		{"no such parent", parent(message, 0x99982), message, []ndb.NID{inbox}},
		{"folder", parent(old, empty), old, []ndb.NID{empty, archive}},
		{"unlisted", damage(t, base, func(db *ndb.Editor) {
			n, _, err := db.Node(message)
			must(t, err)
			n.NID, n.Parent = 0x7ffff<<5|4, empty
			must(t, db.AddRef(n.Data))
			must(t, db.AddRef(n.Sub))
			must(t, db.SetNode(n))
		}), 0x7ffff<<5 | 4, []ndb.NID{empty}},
		{"row without node", damage(t, base, func(db *ndb.Editor) {
			_, err := db.RemoveNode(message)
			must(t, err)
		}), message, []ndb.NID{inbox}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			refusedFor(t, c.data, ndb.ReasonDamage)
			e, d := edit(t, c.data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
			if !slices.ContainsFunc(e.Defects(), func(x item.Defect) bool { return x.Code == pst.DefectMembershipMismatch }) {
				t.Error("not reported:", e.Defects())
			}
			refuses := func(what string, err error) {
				if !errors.Is(err, pst.ErrMembership) {
					t.Errorf("%s: %v", what, err)
				}
			}
			for _, f := range c.folds {
				refuses("DeleteFolder", e.DeleteFolder(f))
			}
			switch c.id.Type() {
			case ndb.NIDTypeNormalFolder:
				refuses("MoveFolder", e.MoveFolder(c.id, inbox))
			default:
				refuses("DeleteMessage", e.DeleteMessage(c.id))
				refuses("MoveMessage", e.MoveMessage(c.id, archive))
				refuses("ReplaceMessage", e.ReplaceMessage(c.id, sample(1, 1)))
			}
			if e.HasChanges() || !bytes.Equal(d.data, c.data) {
				t.Error("a refused operation changed something")
			}
		})
	}
}

// A folder that a second table lists too stays where it says it is, also when
// the walk over the tables comes to the other listing first.
func TestEditFolderListedTwice(t *testing.T) {
	base := editable(t)
	e, _ := edit(t, base)
	inbox, archive, old := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive"), folderByName(t, e, "Old")
	hierarchy := func(id ndb.NID) ndb.NID { return id&^31 | ndb.NID(ndb.NIDTypeHierarchyTable) }
	data := damage(t, base, func(db *ndb.Editor) {
		a, _, err := db.Node(hierarchy(archive))
		must(t, err)
		b, _, err := db.Node(hierarchy(inbox))
		must(t, err)
		must(t, db.AddRef(a.Data))
		if a.Sub != 0 {
			must(t, db.AddRef(a.Sub))
		}
		must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
	})
	e, d := edit(t, data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	check := func(when string) {
		t.Helper()
		f, err := e.Folder(old)
		must(t, err)
		if f.Parent != archive {
			t.Fatalf("%s: under %#x, not %#x", when, f.Parent, archive)
		}
		if err := e.MoveFolder(archive, old); !errors.Is(err, pst.ErrFolderOperation) {
			t.Fatalf("%s: moved a folder under its own subfolder: %v", when, err)
		}
	}
	check("opened")
	before := take(t, data)
	must(t, e.RenameFolder(old, "Renamed"))
	must(t, e.Commit())
	check("committed")
	after := take(t, d.data)
	if got := after.rows[hierarchy(archive)][uint32(old)]; got == before.rows[hierarchy(archive)][uint32(old)] {
		t.Error("the row of the folder is as it was:", got)
	}
	if got, was := after.rows[hierarchy(inbox)][uint32(old)], before.rows[hierarchy(inbox)][uint32(old)]; got != was {
		t.Errorf("the other row changed: %s, was %s", got, was)
	}
}

// Two folders that each name the other as their parent, and list each other,
// do not take themselves out of the tree.
func TestEditFolderNamesOneBelowIt(t *testing.T) {
	base := editable(t)
	e, _ := edit(t, base)
	archive, old := folderByName(t, e, "Archive"), folderByName(t, e, "Old")
	f, err := e.Folder(archive)
	must(t, err)
	hierarchy := func(id ndb.NID) ndb.NID { return id&^31 | ndb.NID(ndb.NIDTypeHierarchyTable) }
	data := damage(t, base, func(db *ndb.Editor) {
		a, _, err := db.Node(hierarchy(f.Parent))
		must(t, err)
		b, _, err := db.Node(hierarchy(old))
		must(t, err)
		must(t, db.AddRef(a.Data))
		if a.Sub != 0 {
			must(t, db.AddRef(a.Sub))
		}
		must(t, db.SetNode(ndb.Node{NID: b.NID, Data: a.Data, Sub: a.Sub, Parent: b.Parent}))
		n, _, err := db.Node(archive)
		must(t, err)
		n.Parent = old
		must(t, db.SetNode(n))
	})
	e, _ = edit(t, data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	check := func(when string) {
		t.Helper()
		for _, id := range []ndb.NID{archive, old} {
			at := id
			for range 20 {
				f, err := e.Folder(at)
				must(t, err)
				if at = f.Parent; at == ndb.NIDRootFolder {
					break
				}
			}
			if at != ndb.NIDRootFolder {
				t.Errorf("%s: %#x is not under the root folder", when, id)
			}
		}
	}
	check("opened")
	must(t, e.RenameFolder(old, "Renamed"))
	must(t, e.Commit())
	check("committed")
}

// Two properties on one subnode: rewriting either would take the other's data.
func TestEditSharedSubnode(t *testing.T) {
	big := item.Bytes(long(5000, 1))
	object := func(nid ndb.NID) item.Content {
		return item.Bytes(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, uint32(nid)), 5000))
	}
	// Without a source of identifiers the first subnode gets this one.
	const first ndb.NID = 1<<5 | 31
	for name, c := range map[string]struct {
		refer ndb.NID
		as    ndb.NID // the identifier the subnode is given
		want  error
	}{
		"object and binary": {first, first, ltp.ErrRewrite},
		"object elsewhere":  {0x999f, first, nil},
		"attachment table":  {0x671, 0x671, ltp.ErrRewrite},
		"attachment":        {0x8025, 0x8025, ltp.ErrRewrite},
	} {
		e, _ := edit(t, editable(t))
		db := e.Database()
		used := false
		b := ltp.NewPropertyBuilder(db.Blocks(), func() ndb.NID {
			if used {
				t.Fatal("a second subnode")
			}
			used = true
			return c.as
		})
		must(t, b.Set(0x6607, mapi.TypeBinary, big))
		must(t, b.Set(0x6608, mapi.TypeObject, object(c.refer)))
		n, err := b.Finish()
		must(t, err)
		sub, err := db.Blocks().Subnodes(n.Subnodes)
		must(t, err)
		h, err := ltp.OpenHeap(db.File(), n.Data, sub)
		must(t, err)
		if _, err := ltp.EditProperties(h, db.Blocks()); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		e.Close()
	}
}

// failReads fails every read once a number of flushes has been done.
type failReads struct {
	*disk
	after, syncs int
}

func (f *failReads) Sync() error {
	f.syncs++
	return f.disk.Sync()
}

func (f *failReads) ReadAt(p []byte, off int64) (int, error) {
	if f.after > 0 && f.syncs >= f.after {
		return 0, errDisk
	}
	return f.disk.ReadAt(p, off)
}

// An error says whether the changes are in the file, where that is known.
func TestEditCommittedError(t *testing.T) {
	base := editable(t)
	run := func(d *disk) (id ndb.NID, err error) {
		e, _ := pst.NewEditor(d, int64(len(d.data)), pst.WithAutoCommit(1))
		if e == nil {
			t.Fatal("no editor")
		}
		defer e.Close()
		return e.AddMessage(folderByName(t, e, "Inbox"), sample(20, 30000))
	}
	count := func(data []byte) int {
		s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
		must(t, err)
		n := 0
		for _, f := range s.Folders() {
			n += f.ContentCount()
		}
		return n
	}
	whole := &disk{recorded: recorded{data: bytes.Clone(base)}}
	_, err := run(whole)
	must(t, err)
	before, committed, unknown := count(base), 0, 0
	for fail := 1; fail <= whole.count; fail++ {
		d := &disk{recorded: recorded{data: bytes.Clone(base)}, fail: fail}
		id, err := run(d)
		if !errors.Is(err, errDisk) {
			t.Fatalf("write %d: %v", fail, err)
		}
		stored := count(d.data) > before
		switch {
		case errors.Is(err, pst.ErrCommitted):
			committed++
			if !stored || id == 0 {
				t.Fatalf("write %d: committed, stored %v, id %#x", fail, stored, id)
			}
		case stored:
			// Only the flush of the header leaves it in doubt.
			unknown++
			if id == 0 {
				t.Fatalf("write %d: no identifier", fail)
			}
		}
	}
	if committed == 0 || unknown > 1 {
		t.Fatalf("%d committed, %d stored without saying so", committed, unknown)
	}
	// The changes are in, and the store cannot be read again.
	d := &failReads{disk: &disk{recorded: recorded{data: bytes.Clone(base)}}, after: 4}
	e, err := pst.NewEditor(d, int64(len(base)), pst.WithEditorOptions(ndb.KeepFreedData()))
	must(t, err)
	_, err = e.AddMessage(folderByName(t, e, "Inbox"), sample(20, 10))
	must(t, err)
	if err := e.Commit(); !errors.Is(err, pst.ErrCommitted) || !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	if err := e.Commit(); err == nil || errors.Is(err, pst.ErrCommitted) {
		t.Fatal("after it:", err)
	}
}

// A node that names a block that is not there is damage, and its identifier is
// not given to a new block.
func TestEditMissingBlock(t *testing.T) {
	var missing ndb.BID
	base := editable(t)
	e, _ := edit(t, base)
	message := messages(t, e, folderByName(t, e, "Inbox"))[0]
	e.Close()
	data := damage(t, base, func(db *ndb.Editor) {
		n, _, err := db.Node(message)
		must(t, err)
		missing = db.NextBlockBID(false) + 400
		n.Data = missing
		must(t, db.SetNode(n))
	})
	refusedFor(t, data, ndb.ReasonDamage)
	e, d := edit(t, data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	for range 120 {
		_, err := e.CreateFolder(folderByName(t, e, "Archive"), "x", "")
		must(t, err)
	}
	must(t, e.Commit())
	f, err := ndb.NewFile(bytes.NewReader(d.data), int64(len(d.data)))
	must(t, err)
	if _, ok, err := f.Block(missing); ok || err != nil {
		t.Fatal("a new block took the missing identifier", err)
	}
}

type panics struct{}

func (panics) Size() (int64, error)         { return 100_000, nil }
func (panics) Open() (io.ReadCloser, error) { panic("source") }

func recovered(f func()) (v any) {
	defer func() { v = recover() }()
	f()
	return nil
}

func TestEditPanickingContent(t *testing.T) {
	base := editable(t)
	e, d := edit(t, base)
	bad := sample(1, 9000)
	bad.AddAttachment(mapi.NewAttachment()).Props.Add(mapi.NewLazyProperty(mapi.ID(0x3701), mapi.TypeBinary, panics{}))
	if recovered(func() { e.AddMessage(folderByName(t, e, "Inbox"), bad) }) == nil {
		t.Fatal("no panic")
	}
	if e.HasChanges() {
		t.Fatal("the operation left changes")
	}
	must(t, e.Commit())
	if !bytes.Equal(d.data[:1024], base[:1024]) {
		t.Fatal("committed something")
	}
}

// panicDisk panics at one flush.
type panicDisk struct {
	*disk
	at, syncs int
}

func (p *panicDisk) Sync() error {
	if p.syncs++; p.syncs == p.at {
		panic("storage")
	}
	return p.disk.Sync()
}

// After a panic of the storage half-way through a commit, the editor does not
// go on, and closing it does not zero what the new state uses.
func TestEditPanickingStorage(t *testing.T) {
	base := editable(t)
	for at := 1; at <= 5; at++ {
		for _, retry := range []bool{false, true} {
			d := &panicDisk{disk: &disk{recorded: recorded{data: bytes.Clone(base)}}, at: at}
			e, err := pst.NewEditor(d, int64(len(base)))
			must(t, err)
			_, err = e.AddMessage(folderByName(t, e, "Inbox"), sample(20, 30000))
			must(t, err)
			if recovered(func() { e.Commit() }) == nil {
				t.Fatalf("flush %d: no panic", at)
			}
			if retry && e.Commit() == nil {
				t.Fatalf("flush %d: the editor went on", at)
			}
			e.Close()
			snapshot(t, d.data)
		}
	}
}

type shortDisk struct {
	*disk
	at, writes int
}

func (s *shortDisk) WriteAt(p []byte, off int64) (int, error) {
	if s.writes++; s.writes == s.at {
		n, _ := s.disk.WriteAt(p[:len(p)/2], off)
		return n, nil
	}
	return s.disk.WriteAt(p, off)
}

// A short write that reports no error is still a failure.
func TestEditShortWrite(t *testing.T) {
	base := editable(t)
	old := snapshot(t, base)
	var changed string
	run := func(d *shortDisk) error {
		e, err := pst.NewEditor(d, int64(len(base)), stamped)
		must(t, err)
		defer e.Close()
		if _, err := e.AddMessage(folderByName(t, e, "Inbox"), sample(20, 30000)); err != nil {
			return err
		}
		return e.Commit()
	}
	whole := &shortDisk{disk: &disk{recorded: recorded{data: bytes.Clone(base)}}}
	must(t, run(whole))
	changed = snapshot(t, whole.data)
	for at := 1; at <= whole.writes; at++ {
		d := &shortDisk{disk: &disk{recorded: recorded{data: bytes.Clone(base)}}, at: at}
		if err := run(d); !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("write %d: %v", at, err)
		}
		// A half-written header is the one write the format cannot survive
		// whole; it shows as a bad checksum.
		s, err := pst.NewFile(bytes.NewReader(d.data), int64(len(d.data)))
		must(t, err)
		if h := s.Database().Header(); h.PartialCRCValid && h.FullCRCValid {
			if got := snapshot(t, d.data); got != old && got != changed {
				t.Fatalf("write %d: neither state", at)
			}
		}
	}
	if _, err := pst.NewBuilder(&shortDisk{disk: &disk{}, at: 1}); err != nil {
		if !errors.Is(err, io.ErrShortWrite) {
			t.Fatal("builder:", err)
		}
		return
	}
	b, err := pst.NewBuilder(&shortDisk{disk: &disk{}, at: 1})
	must(t, err)
	if _, err := b.Complete(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("builder:", err)
	}
}

// countdown is a context that is done from its nth look on.
type countdown struct {
	context.Context
	left int
}

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// A commit cancelled at any look at the context leaves the file and the changes
// as they were, to be committed later.
func TestEditCancelMidFlush(t *testing.T) {
	base := editable(t)
	changes := func(e *pst.Editor) {
		inbox, archive := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
		ids := messages(t, e, inbox)
		must(t, e.MoveMessage(ids[0], archive))
		made, err := e.CreateFolder(inbox, "New", "")
		must(t, err)
		id, err := e.AddMessage(made, sample(22, 5))
		must(t, err)
		must(t, e.SetProperties(id, mapi.String(mapi.PropertyName{Set: testSet, Name: "Later"}, "v")))
		must(t, e.MoveFolder(folderByName(t, e, "Old"), made))
	}
	e, d := edit(t, base, stamped)
	changes(e)
	must(t, e.Commit())
	want := snapshot(t, d.data)
	for looks := 0; ; looks++ {
		e, d := edit(t, base, stamped)
		changes(e)
		err := e.CommitContext(&countdown{context.Background(), looks})
		if err == nil {
			if looks < 3 {
				t.Fatal("the context is hardly looked at")
			}
			break
		}
		if !errors.Is(err, context.Canceled) || errors.Is(err, pst.ErrCommitted) || !e.HasChanges() {
			t.Fatalf("look %d: %v", looks, err)
		}
		if snapshot(t, d.data) != snapshot(t, base) {
			t.Fatalf("look %d: the file changed", looks)
		}
		must(t, e.Commit())
		if snapshot(t, d.data) != want {
			t.Fatalf("look %d: the changes did not survive", looks)
		}
		sound(t, d.data)
	}
}

// ANSI files and offline stores are only read, whatever is allowed.
func TestEditRefusesANSIAndOST(t *testing.T) {
	ansi, err := os.ReadFile("testdata/outlook-ansi.pst")
	must(t, err)
	ost := bytes.Clone(editable(t))
	ost[8], ost[9] = 'S', 'O'
	binary.LittleEndian.PutUint32(ost[4:], ndb.CRC(0, ost[8:479]))
	binary.LittleEndian.PutUint32(ost[524:], ndb.CRC(0, ost[8:524]))
	large := bytes.Clone(ost)
	large[10] = 36 // the version of the offline stores with 4 KiB pages
	binary.LittleEndian.PutUint32(large[4:], ndb.CRC(0, large[8:479]))
	binary.LittleEndian.PutUint32(large[524:], ndb.CRC(0, large[8:524]))
	for name, c := range map[string]struct {
		data   []byte
		reason ndb.Reason
	}{"ansi": {ansi, ndb.ReasonANSI}, "ost": {ost, ndb.ReasonOfflineStore}, "4k ost": {large, ndb.ReasonLargePages}} {
		d := &disk{recorded: recorded{data: bytes.Clone(c.data)}}
		_, err := pst.NewEditor(d, int64(len(c.data)), pst.WithEditorOptions(ndb.AllowRisks(
			ndb.RiskHeaderChecksum, ndb.RiskAllocationMaps, ndb.RiskDensityList, ndb.RiskDamage)))
		var refused *ndb.RefusedError
		if !errors.As(err, &refused) || !slices.ContainsFunc(refused.Refusals, func(r ndb.Refusal) bool {
			return r.Reason == c.reason && !r.CanAllow
		}) {
			t.Errorf("%s: %v", name, err)
		}
		if len(d.log) != 0 || !bytes.Equal(d.data, c.data) {
			t.Errorf("%s: written to", name)
		}
	}
}
