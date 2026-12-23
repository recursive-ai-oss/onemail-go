package pst_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// recorded is a file in memory that keeps each write made to it.
type recorded struct {
	data   []byte
	writes []struct {
		at int64
		p  []byte
	}
}

func (r *recorded) WriteAt(p []byte, off int64) (int, error) {
	r.writes = append(r.writes, struct {
		at int64
		p  []byte
	}{off, bytes.Clone(p)})
	if n := off + int64(len(p)) - int64(len(r.data)); n > 0 {
		r.data = append(r.data, make([]byte, n)...)
	}
	return copy(r.data[off:], p), nil
}

func (r *recorded) Truncate(n int64) error {
	if n < int64(len(r.data)) {
		r.data = r.data[:n]
	} else {
		r.data = append(r.data, make([]byte, n-int64(len(r.data)))...)
	}
	return nil
}

func (r *recorded) Sync() error { return nil }

func long(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed + byte(i/251)
	}
	return b
}

var testSet = mapi.GUID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

// sample is a message with every kind of value, recipients, an attachment and an
// embedded message.
func sample(i int, big int) *mapi.Message {
	at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	m := mapi.NewMessage()
	m.Props.Add(
		mapi.String(mapi.ID(0x001a), "IPM.Note"),
		mapi.String(mapi.ID(0x0037), fmt.Sprintf("Message %05d é漢", i)),
		mapi.Time(mapi.ID(0x0039), at),
		mapi.Int16(mapi.ID(0x6600), -2),
		mapi.Bool(mapi.ID(0x6601), true),
		mapi.Int64(mapi.ID(0x6602), 1<<40),
		mapi.Float64(mapi.ID(0x6603), 2.5),
		mapi.GUIDValue(mapi.ID(0x6604), testSet),
		mapi.Binary(mapi.ID(0x6605), nil),
		mapi.Binary(mapi.ID(0x6606), long(3580, 1)),
		mapi.Binary(mapi.ID(0x6607), long(3581, 2)),
		mapi.Binary(mapi.ID(0x1013), long(big, 3)),
		mapi.Strings(mapi.ID(0x6608), "a", "", "ccc"),
		mapi.NewMultiProperty(mapi.ID(0x6609), mapi.TypeInt32, []byte{1, 0, 0, 0}, []byte{2, 0, 0, 0}),
		mapi.Int32(mapi.PropertyName{Set: testSet, LID: 7}, int32(i)),
		mapi.String(mapi.PropertyName{Set: mapi.PSPublicStrings, Name: "Keywords"}, "k"),
		mapi.String(mapi.PropertyName{Set: testSet, Name: "Ticket"}, "T"),
	)
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3001), "Ada"), mapi.Int32(mapi.ID(0x0c15), 1),
		mapi.String(mapi.ID(0x3003), "ada@example.com"), mapi.Binary(mapi.ID(0x6700), long(5000, 4))))
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3001), "Bo"), mapi.Int32(mapi.ID(0x0c15), 2)))
	m.AddAttachment(mapi.NewAttachment(mapi.String(mapi.ID(0x3704), "a.bin"), mapi.Binary(mapi.ID(0x3701), long(big+9000, 5))))
	inner := mapi.NewMessage()
	inner.Props.Add(mapi.String(mapi.ID(0x0037), "Inside"))
	inner.AddRecipient(mapi.NewRecipient(mapi.String(mapi.ID(0x3001), "Cy")))
	a := mapi.NewAttachment(mapi.String(mapi.ID(0x3001), "attached message"))
	a.SetMessage(inner)
	m.AddAttachment(a)
	return m
}

// sameProps fails unless every property of want is in got, type and bytes.
func sameProps(t *testing.T, where string, got, want *mapi.Object) {
	t.Helper()
	for w := range want.Props.All() {
		g, ok := got.Props.Get(w.Key())
		if !ok || g.Type() != w.Type() || g.Count() != w.Count() {
			t.Fatalf("%s: %v: got %v %v, want type %v", where, w.Key(), ok, g.Type(), w.Type())
		}
		for i := range w.Count() {
			x, err := g.BytesAt(i)
			if err != nil {
				t.Fatal(err)
			}
			y, _ := w.BytesAt(i)
			if !bytes.Equal(x, y) {
				t.Fatalf("%s: %v: %d bytes, want %d", where, w.Key(), len(x), len(y))
			}
		}
	}
}

func sameMessage(t *testing.T, where string, got, want *mapi.Message) {
	t.Helper()
	sameProps(t, where, &got.Object, &want.Object)
	gr, _ := got.RecipientTable()
	wr, _ := want.RecipientTable()
	if len(gr) != len(wr) {
		t.Fatalf("%s: %d recipients, want %d", where, len(gr), len(wr))
	}
	for i := range wr {
		sameProps(t, where+" recipient", &gr[i].Object, &wr[i].Object)
	}
	ga, _ := got.AttachmentTable()
	wa, _ := want.AttachmentTable()
	if len(ga) != len(wa) {
		t.Fatalf("%s: %d attachments, want %d", where, len(ga), len(wa))
	}
	for i := range wa {
		sameProps(t, where+" attachment", &ga[i].Object, &wa[i].Object)
		if !wa[i].HasMessage() {
			continue
		}
		x, err := ga[i].Message()
		if err != nil || x == nil {
			t.Fatalf("%s: embedded: %v %v", where, x, err)
		}
		y, _ := wa[i].Message()
		sameMessage(t, where+" embedded", x, y)
	}
}

// check reads a built store and compares every message with what was added.
func check(t *testing.T, data []byte, want map[ndb.NID]*mapi.Message) {
	t.Helper()
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		if w := want[m.ID]; w != nil {
			sameMessage(t, fmt.Sprintf("%#x", m.ID), m.Message, w)
			n++
		}
	}
	if n != len(want) {
		t.Fatalf("%d of %d messages read", n, len(want))
	}
	for _, f := range s.Folders() {
		listed := 0
		for _, err := range f.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			listed++
		}
		if listed != f.ContentCount() {
			t.Fatalf("%v lists %d of %d", f.Path(), listed, f.ContentCount())
		}
	}
	if d := s.Defects(); len(d) > 0 {
		t.Fatalf("defects: %v", d)
	}
	if d := s.Database().Defects(); len(d) > 0 {
		t.Fatalf("database defects: %v", d)
	}
	a, err := s.Database().Allocation()
	if err != nil || a.Invalid != 0 || a.Free != a.DeclaredFree {
		t.Fatalf("allocation: %+v %v", a, err)
	}
}

func build(t *testing.T, out ndb.Output, messages, big int, opts ...pst.WriteOption) map[ndb.NID]*mapi.Message {
	t.Helper()
	b, err := pst.NewBuilder(out, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	inbox, err := b.IPMSubtree().GetOrCreatePath("Mail/Inbox", "")
	if err != nil {
		t.Fatal(err)
	}
	added := map[ndb.NID]*mapi.Message{}
	for i := range messages {
		m := sample(i, big)
		nid, err := inbox.AddMessage(m)
		if err != nil {
			t.Fatal(err)
		}
		added[nid] = m
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	return added
}

func TestBuildReadsBack(t *testing.T) {
	for _, e := range []ndb.Encryption{ndb.EncryptionNone, ndb.EncryptionPermute, ndb.EncryptionCyclic} {
		var out recorded
		want := build(t, &out, 3, 20000, pst.WithEncryption(e))
		check(t, out.data, want)
	}
}

// Enough messages for the table, its index and both B-trees to have several
// levels and blocks, and the file several allocation ranges.
func TestBuildMany(t *testing.T) {
	var out recorded
	spooled := 0
	want := build(t, &out, 700, 100, pst.WithSpool(func() (ndb.Spool, error) {
		spooled++
		return ndb.NewMemorySpool(), nil
	}))
	if spooled == 0 {
		t.Error("nothing was spooled")
	}
	check(t, out.data, want)
}

func TestBuildSameBytes(t *testing.T) {
	opts := []pst.WriteOption{pst.WithStoreID(testSet), pst.WithTimestamp(time.Date(2002, 1, 1, 0, 0, 0, 0, time.UTC))}
	var a, b recorded
	build(t, &a, 5, 100, opts...)
	build(t, &b, 5, 100, opts...)
	if !bytes.Equal(a.data, b.data) {
		t.Fatal("two builds differ")
	}
}

// A build stopped after any write leaves a file that is not taken for a store,
// or the whole of it.
func TestBuildStoppedAtAnyWrite(t *testing.T) {
	var out recorded
	want := build(t, &out, 4, 60000)
	var disk recorded
	for i, w := range out.writes {
		// The file is grown to its length before the header, the last write.
		if i == len(out.writes)-1 {
			disk.Truncate(int64(len(out.data)))
		}
		disk.WriteAt(w.p, w.at)
		s, err := pst.NewFile(bytes.NewReader(disk.data), int64(len(disk.data)))
		if i < len(out.writes)-1 {
			if !errors.Is(err, ndb.ErrFormat) {
				t.Fatalf("after write %d of %d: %v %v", i, len(out.writes), s, err)
			}
			continue
		}
		check(t, disk.data, want)
	}
}

func TestBuildFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "new.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := pst.Open(name); !errors.Is(err, ndb.ErrLocked) && runtimeLocks {
		t.Errorf("reading a file being built: %v", err)
	}
	if _, err := b.SpamSearchFolder().AddMessage(mapi.NewMessage()); !errors.Is(err, ndb.ErrState) {
		t.Errorf("adding to a search folder: %v", err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Root().CreateFolder("late", ""); !errors.Is(err, ndb.ErrState) {
		t.Errorf("adding after Complete: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(name)
	if _, err := pst.Create(name); !errors.Is(err, fs.ErrExist) {
		t.Errorf("creating over a file: %v", err)
	}
	if after, _ := os.ReadFile(name); !bytes.Equal(before, after) {
		t.Error("the file was changed")
	}
}

type failing struct{ item.Content }

func (failing) Open() (io.ReadCloser, error) {
	return io.NopCloser(io.MultiReader(strings.NewReader(strings.Repeat("x", 9000)), errReader{})), nil
}
func (failing) Size() (int64, error) { return 20000, nil }

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("source failed") }

// A source that fails part way leaves blocks behind, so the build stops there.
func TestBuildSourceFails(t *testing.T) {
	var out recorded
	b, err := pst.NewBuilder(&out)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	m := mapi.NewMessage()
	m.Props.Add(mapi.NewLazyProperty(mapi.ID(0x1013), mapi.TypeBinary, failing{}))
	if _, err := b.IPMSubtree().AddMessage(m); err == nil {
		t.Fatal("no error")
	}
	if _, err := b.Complete(); err == nil {
		t.Fatal("completed after a failed write")
	}
}

// What is read from a store Outlook wrote, 8-bit strings and all, builds into a
// store that reads cleanly with the same items.
func TestBuildFromStore(t *testing.T) {
	source, err := pst.Open("testdata/outlook-ansi.pst")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	var out recorded
	b, err := pst.NewBuilder(&out)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var want []string
	describe := func(m *pst.Message) string {
		subject, _ := m.Subject()
		recipients, _ := m.RecipientTable()
		attachments, _ := m.AttachmentTable()
		s := fmt.Sprintf("%s|%d|%d", subject, len(recipients), len(attachments))
		for _, r := range recipients {
			s += "|" + r.DisplayName() + " " + r.EmailAddress()
		}
		return s
	}
	for m, err := range source.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.IPMSubtree().AddMessage(m.Message); err != nil {
			t.Fatal(err)
		}
		want = append(want, describe(m))
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	check(t, out.data, nil)
	s, err := pst.NewFile(bytes.NewReader(out.data), int64(len(out.data)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, describe(m))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Whatever a property holds, the build neither panics nor writes a store that
// does not read cleanly.
func FuzzBuild(f *testing.F) {
	f.Add(uint16(0x0037), uint16(mapi.TypeString8), []byte("abc"), false)
	f.Add(uint16(0x0e07), uint16(mapi.TypeInt32), []byte{1, 0, 0, 0}, true)
	f.Add(uint16(0x8000), uint16(mapi.TypeUnicode|mapi.TypeMulti), []byte{1, 2, 3}, false)
	f.Add(uint16(0x67f2), uint16(mapi.TypeBinary), bytes.Repeat([]byte{7}, 5000), true)
	f.Fuzz(func(t *testing.T, id, kind uint16, value []byte, named bool) {
		var key mapi.Key = mapi.ID(id)
		if named {
			key = mapi.PropertyName{Set: testSet, Name: string(value[:min(len(value), 40)])}
		}
		p := mapi.NewProperty(key, mapi.PropType(kind), value)
		m := mapi.NewMessage()
		m.Props.Add(p)
		m.AddRecipient(mapi.NewRecipient(p))
		a := mapi.NewAttachment(p)
		m.AddAttachment(a)
		var out recorded
		b, err := pst.NewBuilder(&out, pst.WithSpool(func() (ndb.Spool, error) { return ndb.NewMemorySpool(), nil }))
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		if _, err := b.IPMSubtree().AddMessage(m); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Complete(); err != nil {
			t.Fatal(err)
		}
		s, err := pst.NewFile(bytes.NewReader(out.data), int64(len(out.data)))
		if err != nil {
			t.Fatal(err)
		}
		for m, err := range s.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			m.RecipientTable()
			m.AttachmentTable()
		}
		if d := s.Database().Defects(); len(d) > 0 {
			t.Fatal(d)
		}
	})
}

// The builder is done with a message's bytes when AddMessage returns, so a
// caller may use the same buffers for the next one.
func TestBuildKeepsNoCallerBytes(t *testing.T) {
	opts := []pst.WriteOption{pst.WithStoreID(testSet), pst.WithTimestamp(time.Date(2002, 1, 1, 0, 0, 0, 0, time.UTC))}
	store := func(scribble bool) []byte {
		var out recorded
		b, err := pst.NewBuilder(&out, opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		for i := range 20 {
			m := sample(i, 100*i*i)
			if _, err := b.IPMSubtree().AddMessage(m); err != nil {
				t.Fatal(err)
			}
			if scribble {
				overwrite(t, m)
			}
		}
		if _, err := b.Complete(); err != nil {
			t.Fatal(err)
		}
		return out.data
	}
	if !bytes.Equal(store(false), store(true)) {
		t.Fatal("changing a message after it was added changed the store")
	}
}

// overwrite fills every value a message holds in memory.
func overwrite(t *testing.T, m *mapi.Message) {
	objects := []*mapi.Object{&m.Object}
	recipients, err := m.RecipientTable()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recipients {
		objects = append(objects, &r.Object)
	}
	attachments, err := m.AttachmentTable()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range attachments {
		objects = append(objects, &a.Object)
		if a.HasMessage() {
			inner, err := a.Message()
			if err != nil {
				t.Fatal(err)
			}
			overwrite(t, inner)
		}
	}
	for _, o := range objects {
		for p := range o.Props.All() {
			for i := range p.Count() {
				b, err := p.BytesAt(i)
				if err != nil {
					t.Fatal(err)
				}
				for j := range b {
					b[j] ^= 0xa5
				}
			}
		}
	}
}

// Builders share pools of buffers, so several at once must not disturb one
// another.
func TestBuildConcurrently(t *testing.T) {
	opts := []pst.WriteOption{pst.WithStoreID(testSet), pst.WithTimestamp(time.Date(2002, 1, 1, 0, 0, 0, 0, time.UTC))}
	var want recorded
	build(t, &want, 30, 5000, opts...)
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			var got recorded
			build(t, &got, 30, 5000, opts...)
			if !bytes.Equal(got.data, want.data) {
				t.Error("a store built beside others differs")
			}
		})
	}
}
