package pst_test

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// built is a store of three messages in Mail/Inbox, unencoded so that tests can
// see what is where.
func built(t testing.TB, big int) []byte {
	t.Helper()
	var out recorded
	b, err := pst.NewBuilder(&out, pst.WithEncryption(ndb.EncryptionNone))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	inbox, err := b.IPMSubtree().GetOrCreatePath("Mail/Inbox", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := inbox.AddMessage(sample(i, big)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	return out.data
}

func recoverAll(t testing.TB, data []byte, opts ...pst.RecoveryOption) (*pst.Recovery, []*pst.Recovered) {
	t.Helper()
	before := bytes.Clone(data)
	r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	var items []*pst.Recovered
	for it, err := range r.Items() {
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, it)
	}
	if !bytes.Equal(before, data) {
		t.Fatal("recovery wrote to its source")
	}
	return r, items
}

func statuses(items []*pst.Recovered) []item.RecoveryStatus {
	var out []item.RecoveryStatus
	for _, it := range items {
		out = append(out, it.Status)
	}
	return out
}

func TestRecoverDamagedStore(t *testing.T) {
	data := built(t, 20000)
	header, _, err := ndb.ParseHeader(data[:564])
	if err != nil {
		t.Fatal(err)
	}
	zero := func(spans ...[2]int64) []byte {
		out := bytes.Clone(data)
		for _, s := range spans {
			clear(out[s[0] : s[0]+s[1]])
		}
		return out
	}
	nodes := [2]int64{header.Root.NodeBTree.Offset, 512}
	blocks := [2]int64{header.Root.BlockTree.Offset, 512}
	live, orphaned := item.RecoveredLive, item.RecoveredOrphaned
	for name, c := range map[string]struct {
		data []byte
		want item.RecoveryStatus
	}{
		"intact":     {data, live},
		"header":     {zero([2]int64{0, 564}), orphaned},
		"node tree":  {zero(nodes), orphaned},
		"block tree": {zero(blocks), live},
		"both trees": {zero(nodes, blocks), orphaned},
	} {
		_, items := recoverAll(t, c.data)
		if len(items) != 3 {
			t.Fatalf("%s: %d items, %v", name, len(items), statuses(items))
		}
		for i, it := range items {
			if it.Status != c.want || len(it.Lost) != 0 || len(it.Missing) != 0 || !it.PlaceInFolder {
				t.Errorf("%s: item %d: %s %v lost %v missing %v", name, i, it.Status, it.Defects, it.Lost, it.Missing)
			}
			sameMessage(t, name, it.Message.Message, sample(i, 20000))
		}
	}
}

// noNewer fails when a value holds bytes written over the store later, and
// reports whether anything is left out of or cut in got.
func noNewer(t *testing.T, got, want *mapi.Object) (short bool) {
	t.Helper()
	for p := range got.Props.All() {
		for i := range p.Count() {
			b, err := p.BytesAt(i)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte("NEWER-BYTES")) {
				t.Fatalf("%v holds newer bytes", p.Key())
			}
		}
	}
	for w := range want.Props.All() {
		p, ok := got.Props.Get(w.Key())
		if !ok || pst.Incomplete(p) {
			short = true
		}
	}
	return short
}

// Newer bytes over any one block of a message never come back as its content,
// and the item says what it lacks.
func TestRecoverOverwrittenBlock(t *testing.T) {
	data := built(t, 20000)
	_, intact := recoverAll(t, data)
	mine := intact[0].Ranges
	var targets []ndb.Found
	for f, err := range ndb.Scan(bytes.NewReader(data), int64(len(data)), ndb.Unicode) {
		if err != nil {
			t.Fatal(err)
		}
		in := slices.ContainsFunc(mine, func(r item.Range) bool { return f.Offset >= r.Offset && f.Offset < r.Offset+r.Length })
		if f.Kind == ndb.FoundBlock && in {
			targets = append(targets, f)
		}
	}
	if len(targets) < 8 {
		t.Fatalf("only %d blocks", len(targets))
	}
	for _, target := range targets {
		damaged := bytes.Clone(data)
		copy(damaged[target.Offset:target.Offset+int64(target.DataSize)], bytes.Repeat([]byte("NEWER-BYTES "), 700))
		r, items := recoverAll(t, damaged)
		for _, it := range items {
			subject, _ := it.Message.Subject()
			if subject != "" && subject != "Message 00000 é漢" {
				continue
			}
			if it.Status != item.RecoveredPartial || len(it.Lost) == 0 {
				t.Errorf("block at %d: %s, lost %v", target.Offset, it.Status, it.Lost)
			}
			noNewer(t, &it.Message.Object, &sample(0, 20000).Object)
			list, err := it.Message.AttachmentTable()
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range list {
				noNewer(t, &a.Object, &mapi.NewAttachment().Object)
			}
		}
		// A message whose properties are gone is listed, not dropped in silence.
		if len(items)+len(r.Unreadable()) != 3 {
			t.Errorf("block at %d: %d items and %d unreadable", target.Offset, len(items), len(r.Unreadable()))
		}
		var out recorded
		report, err := r.Repair(&out)
		if err != nil {
			t.Fatalf("block at %d: %v", target.Offset, err)
		}
		if report.Failed != 0 || report.Written != len(items) || bytes.Contains(out.data, []byte("NEWER-BYTES")) {
			t.Fatalf("block at %d: written %d, failed %d", target.Offset, report.Written, report.Failed)
		}
		if report.Blocks == 0 || report.Nodes == 0 || report.AllocationMaps != 1 || report.FreeBytes == 0 {
			t.Errorf("block at %d: the new store is counted as %+v", target.Offset, report)
		}
		if _, again := recoverAll(t, out.data); len(again) != len(items) {
			t.Fatalf("block at %d: %d items in the repaired store", target.Offset, len(again))
		}
	}
}

func TestRecoverDeleted(t *testing.T) {
	for _, keep := range []bool{true, false} {
		file := &recorded{data: built(t, 20000)}
		_, items := recoverAll(t, file.data)
		var opts []pst.EditOption
		if keep {
			opts = append(opts, pst.WithEditorOptions(ndb.KeepFreedData()))
		}
		e, err := pst.NewEditor(readWrite{file}, int64(len(file.data)), opts...)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.DeleteMessage(items[1].NID); err != nil {
			t.Fatal(err)
		}
		if err := e.Commit(); err != nil {
			t.Fatal(err)
		}
		e.Close()

		if _, got := recoverAll(t, file.data); len(got) != 2 {
			t.Fatalf("keep %v: %d items without forensic", keep, len(got))
		}
		_, got := recoverAll(t, file.data, pst.WithForensic())
		if !keep {
			if len(got) != 2 {
				t.Fatalf("zeroed: %v", statuses(got))
			}
			continue
		}
		if len(got) != 3 || got[1].Status != item.RecoveredOrphaned || got[1].PlaceInFolder {
			t.Fatalf("kept: %v", statuses(got))
		}
		sameMessage(t, "deleted", got[1].Message.Message, sample(1, 20000))
	}
}

// readWrite makes a recorded file storage an editor can use.
type readWrite struct{ *recorded }

func (f readWrite) ReadAt(p []byte, off int64) (int, error) {
	return bytes.NewReader(f.data).ReadAt(p, off)
}

func TestRecoverMaxItems(t *testing.T) {
	_, items := recoverAll(t, built(t, 100), pst.WithMaxItems(2))
	if len(items) != 2 {
		t.Fatalf("%d items", len(items))
	}
}

func TestRecoverNothing(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("not a store"), make([]byte, 65536)} {
		if _, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data))); !errors.Is(err, pst.ErrFormat) {
			t.Errorf("%d bytes: %v", len(data), err)
		}
	}
}

func TestRepairRefusesSource(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	b.Close()
	r, err := pst.OpenRecovery(name)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.RepairTo(name); !errors.Is(err, pst.ErrRepairSource) {
		t.Fatal(err)
	}
}

func FuzzRecover(f *testing.F) {
	data := built(f, 9000)
	header, _, err := ndb.ParseHeader(data[:564])
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data, true)
	for _, at := range []int64{0, header.Root.NodeBTree.Offset, header.Root.BlockTree.Offset} {
		damaged := bytes.Clone(data)
		clear(damaged[at : at+512])
		f.Add(damaged, false)
		f.Add(damaged, true)
	}
	f.Add(data[:len(data)/2], true)
	f.Fuzz(func(t *testing.T, data []byte, forensic bool) {
		opts := []pst.RecoveryOption{pst.WithSuperseded(), pst.WithMaxItems(200)}
		if forensic {
			opts = append(opts, pst.WithForensic())
		}
		r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)), opts...)
		if err != nil {
			return
		}
		for it, err := range r.Items() {
			if err != nil {
				return
			}
			for p := range it.Message.Props.All() {
				if v := p.Value(0); v != nil {
					if rc, err := v.Open(); err == nil {
						io.Copy(io.Discard, io.LimitReader(rc, 1<<20))
						rc.Close()
					}
				}
			}
		}
		var out recorded
		r.Repair(&out)
	})
}
