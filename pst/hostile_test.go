package pst_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/internal/psttest"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// attached is a message with one attachment per size.
func attached(subject string, sizes ...int) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Note"), mapi.String(mapi.PidTagSubject, subject))
	for i, n := range sizes {
		m.AddAttachment(mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 1),
			mapi.String(mapi.PidTagAttachLongFilename, fmt.Sprintf("%d.bin", i)),
			mapi.Binary(mapi.PidTagAttachDataBinary, long(n, byte(i+1)))))
	}
	return m
}

// storeOf builds a store with an Inbox holding the messages.
func storeOf(t testing.TB, list ...*mapi.Message) ([]byte, []ndb.NID) {
	t.Helper()
	var out recorded
	b, err := pst.NewBuilder(&out)
	must(t, err)
	defer b.Close()
	inbox, err := b.IPMSubtree().CreateFolder("Inbox", "")
	must(t, err)
	var ids []ndb.NID
	for _, m := range list {
		id, err := inbox.AddMessage(m)
		must(t, err)
		ids = append(ids, id)
	}
	_, err = b.Complete()
	must(t, err)
	return out.data, ids
}

// loseBlock makes the first data tree of the store name a block that is not
// there, in place of one of its children. The store must have one.
func loseBlock(t testing.TB, data []byte) []byte {
	t.Helper()
	out, ok := loseBlockIfAny(t, data)
	if !ok {
		t.Fatal("no data tree")
	}
	return out
}

// loseBlockIfAny is loseBlock for a store that may hold no data tree, which it
// returns as it is.
func loseBlockIfAny(t testing.TB, data []byte) ([]byte, bool) {
	t.Helper()
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	out := bytes.Clone(data)
	for b, err := range f.Blocks(0) {
		must(t, err)
		if !b.BID.IsInternal() {
			continue
		}
		raw, err := f.ReadBlock(b)
		must(t, err)
		if raw[0] != 1 {
			continue
		}
		binary.LittleEndian.PutUint64(out[b.Offset+8+8:], 0xffff00)
		trailer := b.Offset + int64(ndb.Unicode.BlockExtent(b.Size)) - 16
		binary.LittleEndian.PutUint32(out[trailer+4:], ndb.CRC(0, out[b.Offset:b.Offset+int64(b.Size)]))
		return out, true
	}
	return data, false
}

func has(list []item.Defect, c item.Code) bool {
	return slices.ContainsFunc(list, func(d item.Defect) bool { return d.Code == c })
}

func firstOf(t testing.TB, s *pst.Store) *pst.Message {
	t.Helper()
	for m, err := range s.Messages() {
		must(t, err)
		return m
	}
	t.Fatal("no message")
	return nil
}

// An attachment that lost a block says that it is not whole, and is never
// taken for the file.
func TestAttachmentMissingBlock(t *testing.T) {
	data, _ := storeOf(t, attached("cut", 40_000))
	s := open(t, loseBlock(t, data))
	list, err := firstOf(t, s).Attachments()
	must(t, err)
	a := list[0]
	if !a.Missing && !(a.Content != nil && item.Incomplete(a.Content)) {
		t.Errorf("taken as whole: missing=%v content=%v", a.Missing, a.Content != nil)
	}
	if len(s.Defects()) == 0 {
		t.Error("not reported")
	}
	// The same store, whole.
	list, err = firstOf(t, open(t, data)).Attachments()
	must(t, err)
	if list[0].Missing || item.Incomplete(list[0].Content) {
		t.Error("a whole attachment taken as cut")
	}
}

// Replacing a message frees what it held, so one that cannot be read whole is
// not replaced.
func TestEditReplaceNotReadWhole(t *testing.T) {
	data, ids := storeOf(t, attached("big", 40_000, 40_000))
	for name, c := range map[string]struct {
		data []byte
		opts []pst.EditOption
	}{
		"missing block": {loseBlock(t, data), []pst.EditOption{pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage))}},
		"over a limit":  {data, []pst.EditOption{pst.WithStoreOptions(pst.WithLimits(pst.Limits{MaxExpandedBytes: 50_000}))}},
	} {
		e, d := edit(t, c.data, c.opts...)
		m, err := e.Message(ids[0])
		must(t, err)
		m.Props.Set(mapi.String(mapi.PidTagSubject, "renamed"))
		if err := e.ReplaceMessage(ids[0], m.Message); !errors.Is(err, pst.ErrLossy) {
			t.Errorf("%s: %v", name, err)
		}
		if e.HasChanges() || !bytes.Equal(d.data, c.data) {
			t.Errorf("%s: something was changed", name)
		}
		must(t, e.DeleteMessage(ids[0]))
	}
}

// A subnode list cut by a limit is not written back: what it leaves out would
// be freed.
func TestEditCutSubnodeList(t *testing.T) {
	data, ids := storeOf(t, attached("three", 10_000, 10_000, 10_000))
	e, _ := edit(t, data, pst.WithEditorOptions(ndb.WithReadOptions(ndb.WithLimits(ndb.Limits{MaxSubnodes: 2}))),
		pst.WithStoreOptions(pst.WithLimits(pst.Limits{Database: ndb.Limits{MaxSubnodes: 2}})))
	err := e.SetProperties(ids[0], mapi.String(mapi.PidTagSubject, "renamed"))
	if !errors.Is(err, ltp.ErrRewrite) {
		t.Fatal(err)
	}
	if e.HasChanges() {
		t.Error("something was changed")
	}
}

// blocksOf lists the blocks of a node's data and subnode trees.
func blocksOf(t testing.TB, f *ndb.File, data, sub ndb.BID) []ndb.BID {
	t.Helper()
	var out []ndb.BID
	d, err := f.Data(data)
	must(t, err)
	out = append(out, data)
	for i := range d.Blocks() {
		id, _ := d.BlockID(i)
		out = append(out, id)
	}
	if sub != 0 {
		out = append(out, sub)
		list, err := f.Subnodes(sub)
		must(t, err)
		for _, s := range list {
			out = append(out, blocksOf(t, f, s.Data, s.Sub)...)
		}
	}
	return out
}

func stillThere(t testing.TB, data []byte, ids []ndb.BID) {
	t.Helper()
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	for _, id := range ids {
		if _, ok, err := f.Block(id); err != nil || !ok {
			t.Errorf("block %#x was freed: %v", uint64(id), err)
		}
	}
}

// Blocks that two messages name are kept for the other when one is deleted,
// whatever their reference counts say.
func TestEditSharedBlocks(t *testing.T) {
	data, ids := storeOf(t, attached("one", 20_000), attached("two", 20_000))
	for name, addRef := range map[string]bool{"true count": true, "count too low": false} {
		var shared []ndb.BID
		crafted := damage(t, data, func(db *ndb.Editor) {
			one, _, err := db.Node(ids[0])
			must(t, err)
			two, _, err := db.Node(ids[1])
			must(t, err)
			shared = blocksOf(t, db.File(), one.Data, one.Sub)
			// The second message takes the blocks of the first.
			if addRef {
				must(t, db.AddRef(one.Data))
				must(t, db.AddRef(one.Sub))
			}
			two.Data, two.Sub = one.Data, one.Sub
			must(t, db.SetNode(two))
		})
		e, d := edit(t, crafted, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
		must(t, e.DeleteMessage(ids[0]))
		must(t, e.Commit())
		t.Log(name)
		stillThere(t, d.data, shared)
	}
}

// A subnode tree rooted in a block that does not say it is internal is followed
// by readers, but what it names is not counted: nothing is then freed.
func TestEditUncountedReferences(t *testing.T) {
	data, ids := storeOf(t, attached("one", 20_000), attached("two", 10))
	var shared []ndb.BID
	crafted := damage(t, data, func(db *ndb.Editor) {
		one, _, err := db.Node(ids[0])
		must(t, err)
		two, _, err := db.Node(ids[1])
		must(t, err)
		list, err := db.File().Subnodes(one.Sub)
		must(t, err)
		raw := []byte{2, 0, byte(len(list)), 0, 0, 0, 0, 0}
		for _, s := range list {
			shared = append(shared, blocksOf(t, db.File(), s.Data, s.Sub)...)
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.NID))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.Data))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.Sub))
		}
		two.Sub, err = db.Blocks().Block(raw)
		must(t, err)
		must(t, db.SetNode(two))
	})
	refusedFor(t, crafted, ndb.ReasonDamage)
	e, d := edit(t, crafted, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	must(t, e.DeleteMessage(ids[0]))
	must(t, e.Commit())
	stillThere(t, d.data, shared)
}

// A contents table that lists a message twice is not rewritten, as what the two
// rows mean cannot be told.
func TestEditRowTwice(t *testing.T) {
	data, ids := storeOf(t, attached("one", 10))
	e, _ := edit(t, data)
	inbox := folderByName(t, e, "Inbox")
	crafted := damage(t, data, func(db *ndb.Editor) {
		n, _, err := db.Node(inbox&^0x1f | 0x0e)
		must(t, err)
		row := psttest.Row{ID: uint32(ids[0])}
		n.Data, err = db.Blocks().Block(psttest.Table(row, row))
		must(t, err)
		n.Sub = 0
		must(t, db.SetNode(n))
	})
	e, d := edit(t, crafted, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	must(t, e.DeleteMessage(ids[0]))
	if err := e.Commit(); !errors.Is(err, ltp.ErrRewrite) {
		t.Fatal(err)
	}
	f, err := ndb.NewFile(bytes.NewReader(d.data), int64(len(d.data)))
	must(t, err)
	if _, ok, err := f.Node(ids[0]); !ok || err != nil {
		t.Error("the message is gone:", err)
	}
}

// A search folder has the table nodes of the folder with its node index:
// deleting it must leave that folder its tables.
func TestEditDeleteSearchFolderSharingIndex(t *testing.T) {
	data := editable(t)
	e, _ := edit(t, data)
	inbox, archive := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
	info, err := e.Folder(archive)
	must(t, err)
	old, search := folderByName(t, e, "Old"), inbox&^0x1f|3
	crafted := damage(t, data, func(db *ndb.Editor) {
		// The folder under Archive becomes a search folder with the index of
		// Inbox.
		n, _, err := db.Node(old)
		must(t, err)
		must(t, db.AddRef(n.Data))
		must(t, db.AddRef(n.Sub))
		_, err = db.RemoveNode(old)
		must(t, err)
		n.NID, n.Parent = search, archive
		must(t, db.SetNode(n))
		table, _, err := db.Node(info.ID&^0x1f | 0x0d)
		must(t, err)
		h, err := ltp.OpenHeap(db.File(), table.Data, table.Sub)
		must(t, err)
		tc, err := h.TableContext()
		must(t, err)
		te, err := ltp.EditTable(tc, db.Blocks())
		must(t, err)
		cells, ok, err := te.Cells(uint32(old))
		if err != nil || !ok {
			t.Fatal("no row", err)
		}
		must(t, te.Remove(uint32(old)))
		must(t, te.Upsert(uint32(search), cells))
		out, err := te.Finish(nil)
		must(t, err)
		table.Data = out.Data
		table.Sub, err = db.Blocks().Subnodes(out.Subnodes)
		must(t, err)
		must(t, db.SetNode(table))
	})
	e, d := edit(t, crafted, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)))
	before := messages(t, e, inbox)
	must(t, e.DeleteFolder(search))
	must(t, e.Commit())
	f, err := ndb.NewFile(bytes.NewReader(d.data), int64(len(d.data)))
	must(t, err)
	for _, kind := range []ndb.NID{0x0d, 0x0e, 0x0f} {
		if _, ok, err := f.Node(inbox&^0x1f | kind); !ok || err != nil {
			t.Errorf("table %#x of Inbox is gone: %v", uint32(kind), err)
		}
	}
	if got := subjects(t, folderOf(t, open(t, d.data), inbox).Messages()); len(got) != len(before) {
		t.Errorf("Inbox lists %d of %d", len(got), len(before))
	}
}

func folderOf(t testing.TB, s *pst.Store, id ndb.NID) *pst.Folder {
	t.Helper()
	f, ok := s.Folder(id)
	if !ok {
		t.Fatal("no folder")
	}
	return f
}

// A message that no longer fits what a walk may load is listed from its row.
func TestListedFromRow(t *testing.T) {
	data, _ := storeOf(t, attached("first", 10), attached("second", 10), attached("third", 10))
	s := open(t, data, pst.WithLimits(pst.Limits{MaxWalkBytes: 1}))
	var got []string
	for m, err := range s.Messages() {
		must(t, err)
		subject, _ := m.Subject()
		got = append(got, subject+" "+m.Class())
		if list, err := m.Attachments(); err != nil || len(list) != 0 || !has(m.Defects(), pst.DefectLimitReached) {
			t.Error("not marked as cut:", len(list), err, m.Defects())
		}
	}
	if want := []string{"first IPM.Note", "second IPM.Note", "third IPM.Note"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// Recipients, attachments and embedded messages of all messages together are
// bounded, and the rows of folders do not count among them.
func TestWalkObjects(t *testing.T) {
	data, _ := storeOf(t, attached("a", 1, 1, 1), attached("b", 1, 1, 1))
	count := func(most int) (n int, s *pst.Store) {
		s = open(t, data, pst.WithLimits(pst.Limits{MaxWalkObjects: most}))
		for m, err := range s.Messages() {
			must(t, err)
			list, err := m.Attachments()
			must(t, err)
			n += len(list)
		}
		return n, s
	}
	if n, s := count(6); n != 6 || has(s.Defects(), pst.DefectLimitReached) {
		t.Error("at the limit:", n, s.Defects())
	}
	if n, s := count(4); n > 4 || !has(s.Defects(), pst.DefectLimitReached) {
		t.Error("over the limit:", n, s.Defects())
	}
}

// Folders that share a contents table have one listing of it in recovery, and
// many items naming one tree of blocks do not each list all of it.
func TestRecoverSharedTable(t *testing.T) {
	const folders, rows = 1000, 400
	b := &psttest.Builder{Layout: ndb.Unicode}
	node := func(id, parent ndb.NID, data ndb.BID) {
		b.Node(ndb.Node{NID: id, Data: data, Parent: parent})
	}
	name := func(s string) ndb.BID { return b.Block(psttest.PropertyContext(text(mapi.PidTagDisplayName, s))) }
	var hierarchy, listed []psttest.Row
	for i := range rows {
		listed = append(listed, psttest.Row{ID: uint32(0x10000+i)<<5 | 4})
	}
	table := b.Block(psttest.Table(listed...))
	message := b.Block(psttest.PropertyContext(text(mapi.PidTagMessageClass, "IPM.Note")))
	for i := range folders {
		id := ndb.NID(0x1000+i)<<5 | 2
		hierarchy = append(hierarchy, psttest.Row{ID: uint32(id)})
		node(id, ndb.NIDRootFolder, name("f"))
		node(id&^0x1f|0x0e, 0, table)
		node(ndb.NID(0x10000+i)<<5|4, id, message)
	}
	node(ndb.NIDRootFolder, ndb.NIDRootFolder, name(""))
	node(ndb.NIDRootFolder&^0x1f|0x0d, 0, b.Block(psttest.Table(hierarchy...)))
	data := b.Build()

	r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	defer r.Close()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	n := 0
	for _, err := range r.Items() {
		must(t, err)
		n++
	}
	runtime.ReadMemStats(&after)
	if n != rows {
		t.Fatal(n, "items")
	}
	// A listing for each folder would hold 400,000 rows.
	used := after.TotalAlloc - before.TotalAlloc
	if used > 8<<20 {
		t.Errorf("%d bytes allocated", used)
	}
}

// Many items naming one tree of scattered blocks do not each list all its
// places.
func TestRecoverSharedRanges(t *testing.T) {
	const items, blocks = 600, 300
	b := &psttest.Builder{Layout: ndb.Unicode}
	var subs []ndb.Subnode
	for i := range blocks {
		subs = append(subs, ndb.Subnode{NID: ndb.NID(i+1)<<5 | 31, Data: b.Block([]byte("named"))})
		b.Block([]byte("between"))
	}
	tree := b.Subnodes(subs...)
	message := b.Block(psttest.PropertyContext(text(mapi.PidTagMessageClass, "IPM.Note")))
	for i := range items {
		b.Node(ndb.Node{NID: ndb.NID(0x10000+i)<<5 | 4, Data: message, Sub: tree, Parent: ndb.NIDRootFolder})
	}
	data := b.Build()
	r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	defer r.Close()
	total, cut := 0, 0
	for it, err := range r.Items() {
		must(t, err)
		total += len(it.Ranges)
		if has(it.Defects, pst.DefectLimitReached) {
			cut++
		}
	}
	if most := len(data)/16 + 1<<16 + 16*items; total > most || cut == 0 || cut == items {
		t.Errorf("%d ranges listed, %d items cut, of a file of %d bytes", total, cut, len(data))
	}
}

// A repair copies a bounded number of bytes of values, keeping small ones.
func TestRepairBytes(t *testing.T) {
	data, _ := storeOf(t, attached("a", 100_000), attached("b", 100_000))
	for most, want := range map[int64]int{0: 2, 120_000: 1, 1000: 0} {
		r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)), pst.WithMaxRepairBytes(most))
		must(t, err)
		var out recorded
		report, err := r.Repair(&out)
		must(t, err)
		r.Close()
		copied := 0
		var subjects []string
		for m, err := range open(t, out.data).Messages() {
			must(t, err)
			s, _ := m.Subject()
			subjects = append(subjects, s)
			list, err := m.Attachments()
			must(t, err)
			for _, a := range list {
				if a.Content == nil {
					continue
				}
				rc, err := a.Content.Open()
				must(t, err)
				n, err := io.Copy(io.Discard, rc)
				must(t, err)
				rc.Close()
				if n == 100_000 {
					copied++
				}
			}
		}
		dropped := 0
		for _, it := range report.Items {
			dropped += len(it.DroppedProperties)
		}
		if copied != want || len(subjects) != 2 || dropped != 2-want || has(report.Defects, pst.DefectLimitReached) != (want < 2) {
			t.Errorf("at %d: %d copied, %d dropped, %q, %v", most, copied, dropped, subjects, report.Defects)
		}
	}
}

// A folder listed again elsewhere is a duplicate; one under itself is a loop.
func TestFolderListedTwice(t *testing.T) {
	b := &psttest.Builder{Layout: ndb.Unicode}
	const a, c ndb.NID = 0x1000<<5 | 2, 0x1001<<5 | 2
	rows := func(ids ...ndb.NID) ndb.BID {
		var out []psttest.Row
		for _, id := range ids {
			out = append(out, psttest.Row{ID: uint32(id)})
		}
		return b.Block(psttest.Table(out...))
	}
	folder := func(id, parent ndb.NID, below ...ndb.NID) {
		b.Node(ndb.Node{NID: id, Parent: parent, Data: b.Block(psttest.PropertyContext(text(mapi.PidTagDisplayName, "f")))})
		b.Node(ndb.Node{NID: id&^0x1f | 0x0d, Data: rows(below...)})
	}
	folder(ndb.NIDRootFolder, ndb.NIDRootFolder, a, c)
	folder(a, ndb.NIDRootFolder, c)
	folder(c, a, c)
	s := open(t, b.Build())
	var got []item.Code
	for _, d := range s.Defects() {
		if d.Code == pst.DefectDuplicateListing || d.Code == pst.DefectFolderLoop {
			got = append(got, d.Code)
		}
	}
	slices.Sort(got)
	if want := []item.Code{pst.DefectDuplicateListing, pst.DefectFolderLoop}; !slices.Equal(got, want) || len(s.Folders()) != 3 {
		t.Error(got, len(s.Folders()))
	}
}

// A large sound store is cut nowhere, by the default limits and by ones close to
// what it holds: many folders and messages, more recipients and attachments
// than the floor of the walk limit, and attachments of megabytes.
func TestLargeSoundStore(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a store of 30 MB")
	}
	const folders, each, recipients = 100, 30, 25
	var out recorded
	b, err := pst.NewBuilder(&out)
	must(t, err)
	defer b.Close()
	for i := range folders {
		f, err := b.IPMSubtree().CreateFolder(fmt.Sprintf("Folder %d", i), "")
		must(t, err)
		for j := range each {
			size := 500
			if j == 0 && i%10 == 0 {
				size = 2 << 20
			}
			m := attached(fmt.Sprintf("message %d.%d", i, j), size)
			for k := range recipients {
				m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.PidTagDisplayName, fmt.Sprintf("Person %d", k)),
					mapi.String(mapi.PidTagEmailAddress, "person@example.org")))
			}
			_, err := f.AddMessage(m)
			must(t, err)
		}
	}
	_, err = b.Complete()
	must(t, err)
	size := int64(len(out.data))
	if objects := int64(folders * each * (recipients + 1)); objects <= 1<<16 {
		t.Fatal("under the floor:", objects)
	}
	for name, l := range map[string]pst.Limits{
		"default": {},
		"close":   {MaxWalkBytes: 4 * size, MaxExpandedBytes: 3 << 20, MaxWalkObjects: folders * each * (recipients + 1)},
	} {
		s := open(t, out.data, pst.WithLimits(l))
		count := 0
		for m, err := range s.Messages() {
			must(t, err)
			to, err := m.RecipientTable()
			must(t, err)
			list, err := m.AttachmentTable()
			must(t, err)
			if len(to) != recipients || len(list) != 1 || list[0].Missing {
				t.Fatal(name, len(to), len(list))
			}
			count++
		}
		if count != folders*each || has(s.Defects(), pst.DefectLimitReached) {
			t.Error(name, count, s.Defects())
		}
	}
	r, err := pst.NewRecovery(bytes.NewReader(out.data), size, pst.WithForensic())
	must(t, err)
	defer r.Close()
	var repaired recorded
	report, err := r.Repair(&repaired)
	must(t, err)
	if report.Written != folders*each || report.Failed != 0 || has(report.Defects, pst.DefectLimitReached) {
		t.Error("repair:", report.Written, report.Failed, report.Defects)
	}
	for _, it := range report.Items {
		if len(it.DroppedProperties) != 0 || slices.Contains(it.Defect, pst.DefectLimitReached) {
			t.Fatal("cut:", it)
		}
	}
}

// What is found wrong in reading a message is said by that message, not only
// by the store, and by no other.
func TestMessageSaysItsOwnDamage(t *testing.T) {
	data, _ := storeOf(t, attached("whole"), attached("cut", 40_000))
	s := open(t, loseBlock(t, data))
	n := 0
	for m, err := range s.Messages() {
		must(t, err)
		n++
		_, err = m.Attachments()
		must(t, err)
		subject, _ := m.Subject()
		if said := m.Defects(); (len(said) > 0) != (subject == "cut") {
			t.Errorf("%s says %v", subject, said)
		}
	}
	if n != 2 {
		t.Fatal(n, "messages")
	}
}
