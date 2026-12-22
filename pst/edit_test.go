package pst_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// disk is a file in memory that keeps the order of writes, changes of length
// and flushes.
type disk struct {
	recorded
	log []event
	// fail makes the write with this number, from 1, and all after it fail.
	fail, count int
}

type event struct {
	at   int64
	p    []byte // nil for a change of length (at >= 0) or a flush (at < 0)
	sync bool
}

var errDisk = errors.New("disk failed")

func (d *disk) ReadAt(p []byte, off int64) (int, error) {
	return bytes.NewReader(d.data).ReadAt(p, off)
}

func (d *disk) WriteAt(p []byte, off int64) (int, error) {
	if d.count++; d.fail > 0 && d.count >= d.fail {
		return 0, errDisk
	}
	d.log = append(d.log, event{at: off, p: bytes.Clone(p)})
	return d.recorded.WriteAt(p, off)
}

func (d *disk) Truncate(n int64) error {
	d.log = append(d.log, event{at: n})
	return d.recorded.Truncate(n)
}

func (d *disk) Sync() error {
	d.log = append(d.log, event{sync: true})
	return nil
}

func apply(f *recorded, e event) {
	switch {
	case e.sync:
	case e.p == nil:
		f.Truncate(e.at)
	default:
		f.WriteAt(e.p, e.at)
		f.writes = f.writes[:0]
	}
}

// store is a small built store: Inbox with messages and Archive with one.
func editable(t testing.TB) []byte {
	var out recorded
	b, err := pst.NewBuilder(&out)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	inbox, _ := b.IPMSubtree().CreateFolder("Inbox", "")
	for i := range 3 {
		if _, err := inbox.AddMessage(sample(i, 100+i*9000)); err != nil {
			t.Fatal(err)
		}
	}
	archive, _ := b.IPMSubtree().CreateFolder("Archive", "")
	sub, _ := archive.CreateFolder("Old", "")
	if _, err := sub.AddMessage(sample(9, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	return out.data
}

func dumpObject(b *strings.Builder, o *mapi.Object) {
	var lines []string
	for p := range o.Props.All() {
		h := sha256.New()
		for i := range p.Count() {
			v, err := p.BytesAt(i)
			if err != nil {
				lines = append(lines, err.Error())
			}
			fmt.Fprintf(h, "%d:", len(v))
			h.Write(v)
		}
		lines = append(lines, fmt.Sprintf("%v %v %x", p.Key(), p.Type(), h.Sum(nil)[:6]))
	}
	slices.Sort(lines)
	b.WriteString("{" + strings.Join(lines, ";") + "}")
}

func dumpMessage(b *strings.Builder, m *mapi.Message) {
	dumpObject(b, &m.Object)
	r, err := m.RecipientTable()
	for _, x := range r {
		b.WriteString(" to")
		dumpObject(b, &x.Object)
	}
	a, err2 := m.AttachmentTable()
	for _, x := range a {
		b.WriteString(" with")
		dumpObject(b, &x.Object)
		if x.HasMessage() {
			inner, err := x.Message()
			if err != nil || inner == nil {
				b.WriteString("unreadable")
				continue
			}
			dumpMessage(b, inner)
		}
	}
	if err != nil || err2 != nil {
		fmt.Fprint(b, err, err2)
	}
}

// snapshot describes everything a reader sees of a store, and fails on any
// damage.
func snapshot(t testing.TB, data []byte) string {
	t.Helper()
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, f := range s.Folders() {
		fmt.Fprintf(&b, "folder %#x %q", f.ID, f.Path())
		dumpObject(&b, f.Properties())
		n := 0
		for m, err := range f.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "\n  %#x ", m.ID)
			dumpMessage(&b, m.Message)
			n++
		}
		if n != f.ContentCount() {
			t.Fatalf("%q lists %d of %d", f.Path(), n, f.ContentCount())
		}
		b.WriteString("\n")
	}
	for _, x := range slices.Concat(s.Defects(), s.Database().Defects()) {
		// A stopped edit may leave the maps marked invalid, or the file longer.
		if x.Code != ndb.DefectAMapFlagInvalid && x.Code != ndb.DefectFileSizeMismatch {
			t.Fatalf("defects: %v", x)
		}
	}
	return b.String()
}

// sound opens a copy for editing, which checks the trees, the references and the
// allocation maps against them.
func sound(t testing.TB, data []byte, allow ...ndb.Risk) {
	t.Helper()
	d := &disk{recorded: recorded{data: bytes.Clone(data)}}
	e, err := pst.NewEditor(d, int64(len(data)), pst.WithEditorOptions(ndb.AllowRisks(allow...)))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.log) != 0 {
		t.Fatal("opening wrote to the file")
	}
	e.Close()
}

func folderByName(t testing.TB, e *pst.Editor, name string) ndb.NID {
	t.Helper()
	for _, id := range e.Folders() {
		f, err := e.Folder(id)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == name {
			return id
		}
	}
	t.Fatalf("no folder %q", name)
	return 0
}

func messages(t testing.TB, e *pst.Editor, folder ndb.NID) []ndb.NID {
	t.Helper()
	ids, err := e.Messages(folder, false)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// everything makes each kind of change in two commits.
func everything(t testing.TB, e *pst.Editor, commit func()) {
	t.Helper()
	inbox, archive := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
	ids := messages(t, e, inbox)
	added, err := e.AddMessage(inbox, sample(20, 30000))
	must(t, err)
	must(t, e.DeleteMessage(ids[0]))
	must(t, e.MoveMessage(ids[1], archive))
	must(t, e.ReplaceMessage(ids[2], sample(21, 10)))
	made, err := e.CreateFolder(inbox, "New", "")
	must(t, err)
	_, err = e.AddMessage(made, sample(22, 5))
	must(t, err)
	commit()
	must(t, e.MoveFolder(folderByName(t, e, "Old"), made))
	must(t, e.RenameFolder(archive, "Kept"))
	must(t, e.SetProperties(added, mapi.String(mapi.ID(0x0037), "Changed"),
		mapi.Binary(mapi.PropertyName{Set: testSet, Name: "Fresh"}, long(9000, 8))))
	must(t, e.DeleteProperties(added, mapi.ID(0x6606)))
	must(t, e.SetProperties(ndb.NIDMessageStore, mapi.String(mapi.ID(0x3001), "Renamed store")))
	must(t, e.DeleteFolder(made))
	commit()
}

func TestEditEverything(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.pst")
	must(t, os.WriteFile(name, editable(t), 0o600))
	e, err := pst.OpenEditor(name)
	must(t, err)
	defer e.Close()
	inbox := folderByName(t, e, "Inbox")
	ids := messages(t, e, inbox)

	if _, err := pst.OpenEditor(name); !errors.Is(err, ndb.ErrLocked) && runtimeLocks {
		t.Fatalf("second editor: %v", err)
	}
	added, err := e.AddMessage(inbox, sample(20, 30000))
	must(t, err)
	got, err := e.Message(added)
	must(t, err)
	sameMessage(t, "before commit", got.Message, sample(20, 30000))
	must(t, e.DeleteMessage(ids[0]))
	must(t, e.MoveMessage(ids[1], folderByName(t, e, "Archive")))

	// Read, change the recipients and attachments, write back.
	m, err := e.Message(ids[2])
	must(t, err)
	want := sample(2, 18100)
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3001), "Dee"), mapi.Int32(mapi.ID(0x0c15), 1)))
	want.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3001), "Dee")))
	must(t, e.ReplaceMessage(ids[2], m.Message))
	must(t, e.Commit())
	got, err = e.Message(ids[2])
	must(t, err)
	// The size is the store's to state.
	want.Props.Delete(mapi.ID(0x0e08))
	sameMessage(t, "replaced", got.Message, want)

	if !slices.Equal(messages(t, e, inbox), []ndb.NID{ids[2], added}) {
		t.Fatalf("inbox: %x", messages(t, e, inbox))
	}
	must(t, e.Close())
	data, err := os.ReadFile(name)
	must(t, err)
	snapshot(t, data)
	sound(t, data)
}

func TestEditEveryOperation(t *testing.T) {
	d := &disk{recorded: recorded{data: editable(t)}}
	e, err := pst.NewEditor(d, int64(len(d.data)))
	must(t, err)
	everything(t, e, func() {
		must(t, e.Commit())
		snapshot(t, d.data)
		sound(t, d.data)
	})
	if d := e.Database().File().Defects(); len(d) > 0 {
		t.Fatal(d)
	}
	s := snapshot(t, d.data)
	for _, gone := range []string{`"New"`, `"Old"`} {
		if strings.Contains(s, gone) {
			t.Errorf("%s is still there", gone)
		}
	}
	// The size a message states is what its row and its blocks say.
	for _, id := range e.Folders() {
		for _, m := range messages(t, e, id) {
			msg, err := e.Message(m)
			must(t, err)
			stated, _ := msg.Int32(mapi.ID(0x0e08))
			n, _, err := e.Database().Node(m)
			must(t, err)
			if actual := dataUnder(t, e.Database().File(), n.Data, n.Sub); int64(stated) != actual {
				t.Errorf("message %#x states %d bytes and has %d", m, stated, actual)
			}
		}
	}
}

func dataUnder(t testing.TB, f *ndb.File, data, sub ndb.BID) int64 {
	d, err := f.Data(data)
	must(t, err)
	total := d.Len()
	entries, err := f.Subnodes(sub)
	must(t, err)
	for _, s := range entries {
		total += dataUnder(t, f, s.Data, s.Sub)
	}
	return total
}

// TestEditStoppedAtAnyWrite cuts the power after every write, with any of the
// writes not yet flushed lost.
func TestEditStoppedAtAnyWrite(t *testing.T) {
	base := editable(t)
	d := &disk{recorded: recorded{data: bytes.Clone(base)}}
	e, err := pst.NewEditor(d, int64(len(base)))
	must(t, err)
	states := []string{snapshot(t, base)}
	var ends []int // of the log at each commit
	everything(t, e, func() {
		must(t, e.Commit())
		states = append(states, snapshot(t, d.data))
		ends = append(ends, len(d.log))
	})
	seen := map[[32]byte]bool{}
	durable := &recorded{data: bytes.Clone(base)}
	commits, from, checked := 0, 0, 0
	try := func(events []event) {
		state := &recorded{data: bytes.Clone(durable.data)}
		for _, ev := range events {
			apply(state, ev)
		}
		sum := sha256.Sum256(state.data)
		if seen[sum] {
			return
		}
		seen[sum] = true
		checked++
		got := snapshot(t, state.data)
		if got != states[commits] && (commits+1 >= len(states) || got != states[commits+1]) {
			t.Fatalf("after %d commits, events from %d: neither the old state nor the new", commits, from)
		}
		if state.data[248] == 0 {
			sound(t, state.data, ndb.RiskAllocationMaps)
		} else {
			sound(t, state.data)
		}
	}
	for i := 0; i <= len(d.log); i++ {
		if i < len(d.log) && !d.log[i].sync {
			continue
		}
		epoch := d.log[from:i]
		for k := range epoch {
			try(epoch[:k+1])
			try(epoch[k : k+1])
			try(slices.Concat(epoch[:k], epoch[k+1:]))
			// Torn in the middle, at a sector boundary; the header is one sector.
			if ev := epoch[k]; ev.p != nil && ev.at != 0 && len(ev.p) > 512 {
				ev.p = ev.p[:512]
				try(slices.Concat(epoch[:k], []event{ev}))
			}
		}
		for _, ev := range epoch {
			apply(durable, ev)
		}
		for commits < len(ends) && ends[commits] <= i+1 {
			commits++
		}
		from = i + 1
	}
	if commits != 2 || checked < 100 {
		t.Fatalf("%d commits, %d states", commits, checked)
	}
	t.Logf("%d states", checked)
}

func TestEditFailsAtAnyWrite(t *testing.T) {
	base := editable(t)
	states := []string{snapshot(t, base)}
	run := func(d *disk) (err error) {
		e, err := pst.NewEditor(d, int64(len(d.data)), pst.WithItemOptions(pst.WithTimestamp(time.Unix(1e9, 0))))
		if err != nil {
			return err
		}
		defer e.Close()
		inbox := folderByName(t, e, "Inbox")
		if _, err := e.AddMessage(inbox, sample(20, 30000)); err != nil {
			return err
		}
		if err := e.DeleteMessage(messages(t, e, inbox)[0]); err != nil {
			return err
		}
		return e.Commit()
	}
	d := &disk{recorded: recorded{data: bytes.Clone(base)}}
	must(t, run(d))
	states = append(states, snapshot(t, d.data))
	writes := d.count
	for fail := 1; fail <= writes; fail++ {
		d := &disk{recorded: recorded{data: bytes.Clone(base)}, fail: fail}
		if err := run(d); !errors.Is(err, errDisk) {
			t.Fatalf("write %d: %v", fail, err)
		}
		got := snapshot(t, d.data)
		if got != states[0] && got != states[1] {
			t.Fatalf("write %d: neither state", fail)
		}
	}
}

func TestEditRollbackAndRefusals(t *testing.T) {
	base := editable(t)
	d := &disk{recorded: recorded{data: bytes.Clone(base)}}
	e, err := pst.NewEditor(d, int64(len(base)))
	must(t, err)
	inbox, archive := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
	for i := range 40 {
		_, err := e.AddMessage(inbox, sample(i, 20000))
		must(t, err)
	}
	must(t, e.Rollback())
	if !bytes.Equal(d.data, base) {
		t.Fatal("a rollback did not give back the file as it was")
	}
	for name, got := range map[string]error{
		"root":   e.DeleteFolder(ndb.NIDRootFolder),
		"top":    e.DeleteFolder(0x8022),
		"trash":  e.DeleteFolder(0x8062),
		"itself": e.MoveFolder(archive, folderByName(t, e, "Old")),
	} {
		if !errors.Is(got, pst.ErrFolderOperation) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if err := e.DeleteMessage(inbox); !errors.Is(err, pst.ErrItemNotFound) {
		t.Error(err)
	}
	if _, err := e.AddMessage(0x4444, sample(1, 1)); !errors.Is(err, pst.ErrFolderNotFound) {
		t.Error(err)
	}
	// A source that fails leaves nothing of the message.
	bad := sample(1, 1)
	bad.AddAttachment(mapi.NewAttachment()).Props.Add(mapi.NewLazyProperty(mapi.ID(0x3701), mapi.TypeBinary, failing{}))
	if _, err := e.AddMessage(inbox, bad); err == nil {
		t.Fatal("no error")
	}
	if e.HasChanges() {
		t.Error("a failed operation left changes")
	}
	_, err = e.AddMessage(inbox, sample(1, 1))
	must(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.CommitContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if snapshot(t, d.data) != snapshot(t, base) || !e.HasChanges() {
		t.Fatal("a cancelled commit changed the file or dropped the changes")
	}
	must(t, e.Close())
	if !bytes.Equal(d.data, base) {
		t.Fatal("closing without a commit changed the file")
	}
}

func TestEditRefuses(t *testing.T) {
	base := editable(t)
	for name, c := range map[string]struct {
		at     int
		value  byte
		reason ndb.Reason
		risk   ndb.Risk
	}{
		"checksum": {300, 0, ndb.ReasonHeaderChecksum, ndb.RiskHeaderChecksum},
		"ost":      {9, 0x4f, ndb.ReasonOfflineStore, 0},
		"wip":      {513, 0x10, ndb.ReasonProtectedContent, 0},
		"map page": {0x4400 + 500, 1, ndb.ReasonAllocationMaps, ndb.RiskAllocationMaps},
	} {
		data := bytes.Clone(base)
		data[c.at] = c.value
		if name == "ost" {
			data[8] = 0x53
		}
		d := &disk{recorded: recorded{data: bytes.Clone(data)}}
		_, err := pst.NewEditor(d, int64(len(data)))
		var refused *ndb.RefusedError
		if !errors.As(err, &refused) || !slices.ContainsFunc(refused.Refusals, func(r ndb.Refusal) bool {
			return r.Reason == c.reason && r.CanAllow == (c.risk != 0)
		}) {
			t.Errorf("%s: %v", name, err)
		}
		if len(d.log) != 0 {
			t.Errorf("%s: written to", name)
		}
		if c.risk == 0 {
			continue
		}
		e, err := pst.NewEditor(d, int64(len(data)), pst.WithEditorOptions(ndb.AllowRisks(c.risk)))
		must(t, err)
		_, err = e.AddMessage(folderByName(t, e, "Inbox"), sample(5, 5))
		must(t, err)
		must(t, e.Commit())
		must(t, e.Close())
		snapshot(t, d.data)
		sound(t, d.data)
	}
}

// FuzzEdit applies changes chosen by the input to a store and to a plain model
// of it, and compares the two after each commit and rollback.
func FuzzEdit(f *testing.F) {
	base := editable(f)
	f.Add([]byte{0, 1, 0, 2, 2, 3, 4, 1, 6, 0, 5, 0, 0, 0, 7, 0})
	r := rand.New(rand.NewPCG(1, 2))
	for range 6 {
		seed := make([]byte, 120)
		for i := range seed {
			seed[i] = byte(r.Uint32())
		}
		f.Add(seed)
	}
	type folder struct {
		parent ndb.NID
		items  map[ndb.NID]string // subjects
	}
	f.Fuzz(func(t *testing.T, script []byte) {
		d := &disk{recorded: recorded{data: bytes.Clone(base)}}
		e, err := pst.NewEditor(d, int64(len(base)), pst.WithAutoCommit(-1))
		must(t, err)
		defer e.Close()
		read := func() map[ndb.NID]folder {
			out := map[ndb.NID]folder{}
			for _, id := range e.Folders() {
				info, err := e.Folder(id)
				must(t, err)
				v := folder{info.Parent, map[ndb.NID]string{}}
				for _, m := range messages(t, e, id) {
					msg, err := e.Message(m)
					must(t, err)
					v.items[m], _ = msg.String(mapi.ID(0x0037))
				}
				out[id] = v
			}
			return out
		}
		clone := func(m map[ndb.NID]folder) map[ndb.NID]folder {
			out := map[ndb.NID]folder{}
			for k, v := range m {
				out[k] = folder{v.parent, maps.Clone(v.items)}
			}
			return out
		}
		model := read()
		committed := clone(model)
		within := func(id, under ndb.NID) bool {
			for range len(model) {
				if id == under {
					return true
				}
				id = model[id].parent
			}
			return false
		}
		script = script[:min(len(script), 200)]
		for n := 0; n+1 < len(script); n += 2 {
			op, arg := script[n]%10, int(script[n+1])
			ids := slices.Sorted(maps.Keys(model))
			at := ids[arg%len(ids)]
			var all []ndb.NID
			owner := map[ndb.NID]ndb.NID{}
			for _, id := range ids {
				for m := range model[id].items {
					all, owner[m] = append(all, m), id
				}
			}
			slices.Sort(all)
			var item ndb.NID
			if len(all) > 0 {
				item = all[(arg/3)%len(all)]
			}
			subject := fmt.Sprintf("made %d", n)
			msg := sample(n, arg*50)
			msg.Props.Set(mapi.String(mapi.ID(0x0037), subject))
			refused := func(err error) bool {
				if err != nil && !errors.Is(err, pst.ErrFolderOperation) && !errors.Is(err, pst.ErrItemNotFound) {
					t.Fatalf("step %d, op %d: %v", n/2, op, err)
				}
				return err != nil
			}
			switch op {
			case 0:
				if id, err := e.AddMessage(at, msg); !refused(err) {
					model[at].items[id] = subject
				}
			case 1:
				if err := e.DeleteMessage(item); !refused(err) {
					delete(model[owner[item]].items, item)
				}
			case 2:
				if to := ids[(arg/7)%len(ids)]; !refused(e.MoveMessage(item, to)) {
					s := model[owner[item]].items[item]
					delete(model[owner[item]].items, item)
					model[to].items[item] = s
				}
			case 3:
				if !refused(e.ReplaceMessage(item, msg)) {
					model[owner[item]].items[item] = subject
				}
			case 4:
				if id, err := e.CreateFolder(at, subject, ""); !refused(err) {
					model[id] = folder{at, map[ndb.NID]string{}}
				}
			case 5:
				if to := ids[(arg/5)%len(ids)]; !refused(e.MoveFolder(at, to)) {
					v := model[at]
					v.parent = to
					model[at] = v
				}
			case 6:
				if !refused(e.DeleteFolder(at)) {
					for _, id := range slices.DeleteFunc(ids, func(id ndb.NID) bool { return !within(id, at) }) {
						delete(model, id)
					}
				}
			case 7:
				must(t, e.Commit())
				committed = clone(model)
				snapshot(t, d.data)
				sound(t, d.data)
			case 8:
				must(t, e.Rollback())
				model = clone(committed)
			case 9:
				if !refused(e.SetProperties(item, mapi.String(mapi.ID(0x0037), subject))) {
					model[owner[item]].items[item] = subject
				}
			}
		}
		compare := func(when string) {
			got := read()
			if fmt.Sprint(got) != fmt.Sprint(model) {
				t.Fatalf("%s:\n got %v\nwant %v", when, got, model)
			}
		}
		compare("before the commit")
		must(t, e.Commit())
		compare("after the commit")
		snapshot(t, d.data)
		sound(t, d.data)
	})
}

func ExampleOpenEditor() {
	dir, _ := os.MkdirTemp("", "edit")
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "mail.pst")
	b, err := pst.Create(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	b.Complete()
	b.Close()

	e, err := pst.OpenEditor(name)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer e.Close()
	const ipmSubtree = ndb.NID(0x8022) // "Top of Personal Folders"
	inbox, err := e.CreateFolder(ipmSubtree, "Inbox", "")
	if err != nil {
		fmt.Println(err)
		return
	}
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagSubject, "Hello"))
	id, err := e.AddMessage(inbox, m)
	if err != nil {
		fmt.Println(err)
		return
	}
	// Nothing is the file's state until this.
	if err := e.Commit(); err != nil {
		fmt.Println(err)
		return
	}
	got, err := e.Message(id)
	if err != nil {
		fmt.Println(err)
		return
	}
	subject, _ := got.String(mapi.PidTagSubject)
	fmt.Println(subject)
	// Output: Hello
}
