package dbx_test

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"
	"time"

	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func open(t testing.TB, data []byte, opts ...dbx.Option) *dbx.File {
	t.Helper()
	f, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func messages(t testing.TB, seq func(func(*dbx.Message, error) bool)) []*dbx.Message {
	t.Helper()
	var out []*dbx.Message
	for m, err := range seq {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func codes(defects []item.Defect) string {
	var out []string
	for _, d := range defects {
		out = append(out, string(d.Code))
	}
	return strings.Join(out, " ")
}

func TestStore(t *testing.T) {
	store, err := dbx.NewStore(sampleStore())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range store.Folders() {
		parent := ""
		if p := f.Parent(); p != nil {
			parent = p.Name
		}
		line := strings.Join(f.Path, "/") + "|" + f.File() + "|" + parent
		for _, m := range messages(t, f.Messages()) {
			raw, err := m.Raw()
			if err != nil {
				t.Fatal(err)
			}
			subject, _, _ := strings.Cut(string(raw[strings.Index(string(raw), "Subject: ")+9:]), "\r\n")
			line += "|" + subject
			if !slices.Equal(m.Folder, f.Path) {
				t.Errorf("message folder %q, want %q", m.Folder, f.Path)
			}
		}
		got = append(got, line)
	}
	want := []string{
		"||",
		"Inbox|Inbox.dbx||Lunch",
		"Inbox/Café|Cafe.dbx|Inbox|Menu|Bill",
		"Old|Old.dbx||Kept",
	}
	if !slices.Equal(got, want) {
		t.Errorf("folders:\n%q\nwant\n%q", got, want)
	}
	wantDefect := item.Defect{Family: dbx.Family, Code: dbx.DefectUnlistedFile, Offset: -1, File: "Old.dbx"}
	if got := store.Defects(); !slices.Equal(got, []item.Defect{wantDefect}) {
		t.Errorf("defects %v", got)
	}
	// A message listed earlier is read by opening its file again.
	all := messages(t, store.Messages())
	if raw, err := all[0].Raw(); err != nil || string(raw) != mail("Lunch", 0) {
		t.Errorf("Raw = %q, %v", raw, err)
	}
}

// seekOnly hides ReadAt, as some file systems' files have none.
type seekOnly struct{ fstest.MapFS }

func (s seekOnly) Open(name string) (fs.File, error) {
	f, err := s.MapFS.Open(name)
	if err != nil || name == "." {
		return f, err
	}
	return struct {
		fs.File
		io.Seeker
	}{f, f.(io.Seeker)}, nil
}

func (s seekOnly) ReadDir(name string) ([]fs.DirEntry, error) { return s.MapFS.ReadDir(name) }

func TestStoreFilesThatOnlySeek(t *testing.T) {
	store, err := dbx.NewStore(seekOnly{sampleStore()})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(messages(t, store.Messages())); n != 4 {
		t.Errorf("%d messages, want 4", n)
	}
}

func TestStoreWithoutFolderList(t *testing.T) {
	fsys := sampleStore()
	delete(fsys, "Folders.dbx")
	store, err := dbx.NewStore(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range store.Folders() {
		if !f.Unlisted() {
			t.Errorf("%s is not unlisted", f.Name)
		}
		names = append(names, f.Name)
	}
	if want := []string{"Cafe", "Inbox", "Old"}; !slices.Equal(names, want) {
		t.Errorf("folders %q, want %q", names, want)
	}
	if _, err := dbx.NewStore(fstest.MapFS{"a.txt": {}}); !errors.Is(err, dbx.ErrFormat) {
		t.Errorf("no store: %v", err)
	}
}

func TestParentLoopAndLimits(t *testing.T) {
	d := newBuilder("folders")
	data := d.index(
		d.record(0, 1, 1, 2, 2, "One"),
		d.record(0, 2, 1, 1, 2, "Two"),
		d.record(0, 3, 1, 2, 2, "Below"),
		d.record(0, 4, 1, 4, 2, "Self"),
	)
	store, err := dbx.NewStore(fstest.MapFS{"Folders.dbx": {Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range store.Folders() {
		paths = append(paths, strings.Join(f.Path, "/"))
	}
	if want := []string{"One", "Two", "Two/Below", "Self"}; !slices.Equal(paths, want) {
		t.Errorf("paths %q, want %q", paths, want)
	}

	// A long chain keeps the nearest 64 names.
	d = newBuilder("folders")
	records := []uint32{d.record(0, 0, 1, []byte{0xff, 0xff, 0xff, 0xff})}
	for i := 1; i <= 100; i++ {
		records = append(records, d.record(0, i, 1, i-1, 2, "f"))
	}
	store, err = dbx.NewStore(fstest.MapFS{"Folders.dbx": {Data: d.index(records...)}}, dbx.WithLimits(dbx.Limits{MaxFolders: 90}))
	if err != nil {
		t.Fatal(err)
	}
	folders := store.Folders()
	if len(folders) != 90 || len(folders[89].Path) != 64 || codes(store.Defects()) != "dbx-folder-limit-exceeded" {
		t.Errorf("%d folders, path of %d, %q", len(folders), len(folders[len(folders)-1].Path), codes(store.Defects()))
	}
}

// A folder list that names one file many times must not list it many times.
func TestFileNamedTwice(t *testing.T) {
	d := newBuilder("folders")
	data := d.index(d.record(0, 1, 1, 0, 2, "One", 3, "a.dbx"), d.record(0, 2, 1, 0, 2, "Two", 3, "A.DBX"),
		d.record(0, 3, 1, 0, 2, "Itself", 3, "Folders.dbx"))
	store, err := dbx.NewStore(fstest.MapFS{"Folders.dbx": {Data: data}, "a.dbx": {Data: messagesFile(mail("x", 0))}})
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range store.Folders() {
		files = append(files, f.File())
	}
	if want := []string{"a.dbx", "", ""}; !slices.Equal(files, want) || len(messages(t, store.Messages())) != 1 {
		t.Errorf("files %q, %d messages", files, len(messages(t, store.Messages())))
	}
}

// An index that names one large record over and over would read far more than
// the file holds.
func TestRepeatedRecords(t *testing.T) {
	d := newBuilder("messages")
	big := d.record(0, 1, 8, strings.Repeat("s", 60000))
	var entries []uint32
	for range 51 {
		entries = append(entries, big)
	}
	data := d.index(entries...)
	f := open(t, data)
	got := messages(t, f.Messages())
	if len(got) != 1 || !strings.Contains(codes(f.Defects()), "dbx-tree-loop") {
		t.Errorf("%d messages, %q", len(got), codes(f.Defects()))
	}
}

// Children shared by many entries multiply the paths through the index.
func TestSharedNodes(t *testing.T) {
	d := newBuilder("messages")
	r := d.record(0, 1)
	child := d.node(0, [2]uint32{r, 0})
	for range 20 {
		var entries [][2]uint32
		for range 51 {
			entries = append(entries, [2]uint32{r, child})
		}
		child = d.node(child, entries...)
	}
	data := d.finish(child, 1)
	f := open(t, data)
	if n := len(messages(t, f.Messages())); n > len(data) {
		t.Errorf("%d messages from %d bytes", n, len(data))
	}
	if !strings.Contains(codes(f.Defects()), "dbx-tree-loop") {
		t.Errorf("%q", codes(f.Defects()))
	}
}

func TestRemovedLimits(t *testing.T) {
	d := newBuilder("messages")
	node := d.node(0, [2]uint32{d.record(0, 0), 0})
	for i := 1; i < 40; i++ {
		node = d.node(node, [2]uint32{d.record(0, i), 0})
	}
	data := d.finish(node, 40)
	if n := len(messages(t, open(t, data).Messages())); n != 32 {
		t.Errorf("default depth: %d messages, want 32", n)
	}
	f := open(t, data, dbx.WithLimits(dbx.Limits{MaxTreeDepth: -1, MaxRecordBytes: -1, MaxMessageBytes: -1}))
	if n := len(messages(t, f.Messages())); n != 40 || len(f.Defects()) != 40 { // each has no text
		t.Errorf("no depth limit: %d messages, %d defects", n, len(f.Defects()))
	}
}

func TestDefectLimit(t *testing.T) {
	d := newBuilder("messages")
	data := d.index(1, 2, 3, 4)
	f := open(t, data, dbx.WithLimits(dbx.Limits{MaxDefects: 2}))
	for range 2 {
		messages(t, f.Messages())
	}
	if got := codes(f.Defects()); got != "dbx-bad-pointer dbx-bad-pointer defect-limit-exceeded" {
		t.Errorf("%q", got)
	}
}

func TestTextReader(t *testing.T) {
	text := mail("long", 20000)
	data := messagesFile(text)
	m := messages(t, open(t, data).Messages())[0]
	r, err := m.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := iotest.TestReader(r, []byte(text)); err != nil {
		t.Error(err)
	}
	if c := r.(*dbx.TextReader).Chain(); c.Length != 20000 || c.Segments != 40 || len(c.Defects) != 0 {
		t.Errorf("chain %+v", c)
	}
	raw, err := io.ReadAll(dbx.NewTextReader(bytes.NewReader(data), int64(len(data)), m.TextOffset))
	if err != nil || string(raw) != text {
		t.Errorf("NewTextReader: %d bytes, %v", len(raw), err)
	}
	if n, err := m.Size(); n != 20000 || err != nil {
		t.Errorf("Size = %d, %v", n, err)
	}
}

type failing struct {
	io.ReaderAt
	after int64
}

var errDisk = errors.New("disk")

func (f failing) ReadAt(p []byte, off int64) (int, error) {
	if off+int64(len(p)) > f.after {
		return 0, errDisk
	}
	return f.ReaderAt.ReadAt(p, off)
}

func TestReadErrors(t *testing.T) {
	data := messagesFile(mail("x", 0))
	for _, after := range []int64{0, headerSize, int64(len(data)) - nodeSize - 1} {
		f, err := dbx.NewFile(failing{bytes.NewReader(data), after}, int64(len(data)))
		if err == nil {
			for _, e := range f.Messages() {
				err = e
			}
		}
		if !errors.Is(err, errDisk) {
			t.Errorf("after %d: %v", after, err)
		}
	}
	// A size larger than the input is an I/O error, not damage.
	f, err := dbx.NewFile(bytes.NewReader(data[:len(data)-1]), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Messages() {
		err = e
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short input: %v", err)
	}
}

func TestNotDBX(t *testing.T) {
	for _, in := range []string{"", "From: a\r\n\r\n", "\xcf\xad\x12\xfe\x00\x00\x00\x00"} {
		if _, err := dbx.NewFile(strings.NewReader(in), int64(len(in))); !errors.Is(err, dbx.ErrFormat) {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestItem(t *testing.T) {
	// Item depends on the MIME parser.
	if _, err := eml.Parse([]byte("A: b\r\n\r\n")); err != nil {
		t.Skip("eml.Parse: ", err)
	}
	d := newBuilder("messages")
	sent := []byte{0x00, 0x80, 0x3e, 0xd5, 0xde, 0xb1, 0x9d, 0x01} // the Unix epoch as a FILETIME
	data := d.index(d.record(0, 7, 2, sent, 4, d.chain(mail("Lunch", 0))))
	m, err := messages(t, open(t, data).Messages())[0].Item()
	if err != nil {
		t.Fatal(err)
	}
	p := m.Provenance()
	if p.Format != item.FormatDBX || p.Index != 0 || p.Offset != -1 || p.Length != -1 {
		t.Errorf("provenance %+v", p)
	}
	if date, ok := m.Date(item.DateClientSubmit); !ok || !date.Time.Equal(time.Unix(0, 0)) || !date.ZoneKnown {
		t.Errorf("client submit date %v %v", date, ok)
	}
}

// The parsed message of a damaged record says so.
func TestItemDefects(t *testing.T) {
	d := newBuilder("messages")
	data := d.index(d.record(0, 7, 4, d.chain(mail("Lunch", 0)), 0x11, 999999))
	m, err := messages(t, open(t, data).Messages())[0].Item()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(m.Defects(), func(d item.Defect) bool { return d.Code == dbx.DefectAmbiguousDeclaredLength }) {
		t.Errorf("defects %v", m.Defects())
	}
}

func drain(t *testing.T, f *dbx.File, size int) {
	for m, err := range f.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		raw, err := m.Raw()
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > size {
			t.Fatalf("%d bytes of text from a file of %d", len(raw), size)
		}
		m.Record.Fields()
		break
	}
	n := 0
	for m, err := range f.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		if n++; n > 8 {
			break
		}
		if _, err := m.Raw(); err != nil {
			t.Fatal(err)
		}
	}
	for _, err := range f.Folders() {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzFile(f *testing.F) {
	f.Add(messagesFile(mail("a", 0), mail("b", 1200)))
	f.Add(foldersFile())
	f.Add(newBuilder("messages").finish(0, 0)[:100])
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		drain(t, file, len(data))
	})
}

// FuzzObjects puts arbitrary bytes where the objects of a file are, so that
// mutation does not have to carry a whole header.
func FuzzObjects(f *testing.F) {
	whole := messagesFile(mail("a", 0), mail("b", 1200))
	f.Add(whole[headerSize:], uint32(len(whole)-nodeSize))
	f.Fuzz(func(t *testing.T, objects []byte, root uint32) {
		data := append(newBuilder("messages").finish(root, 1), objects...)
		file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		drain(t, file, len(data))
	})
}

// FuzzStore varies the objects of a folder list and of one message file, and
// where each index starts.
func FuzzStore(f *testing.F) {
	folders, other := foldersFile(), messagesFile(mail("a", 0))
	f.Add(folders[headerSize:], uint32(len(folders)-nodeSize), other[headerSize:], uint32(len(other)-nodeSize))
	f.Fuzz(func(t *testing.T, folderObjects []byte, folderRoot uint32, messageObjects []byte, messageRoot uint32) {
		store, err := dbx.NewStore(fstest.MapFS{
			"Folders.dbx": {Data: append(newBuilder("folders").finish(folderRoot, 1), folderObjects...)},
			"Inbox.dbx":   {Data: append(newBuilder("messages").finish(messageRoot, 1), messageObjects...)},
		})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for m, err := range store.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.Raw(); err != nil {
				t.Fatal(err)
			}
			if n++; n > 8 {
				break
			}
		}
	})
}

func FuzzParseRecord(f *testing.F) {
	d := newBuilder("messages")
	at := d.record(0, 1, 8, "x", 2, []byte("12345678"))
	f.Add(d.b[at:], int64(at))
	f.Fuzz(func(t *testing.T, data []byte, offset int64) {
		r, ok := dbx.ParseRecord(data, offset)
		if !ok {
			return
		}
		for _, n := range r.Fields() {
			r.Int(n)
			r.Text(n)
			r.Bytes(n)
			r.Time(n)
		}
	})
}

func FuzzParseSegment(f *testing.F) {
	d := newBuilder("messages")
	at := d.segment("hello", 0)
	f.Add(d.b[at:], int64(at))
	f.Fuzz(func(t *testing.T, data []byte, offset int64) {
		s, ok := dbx.ParseSegment(data, offset)
		if ok && (s.TextStart+s.TextLength > dbx.SegmentSize || s.TextLength < 0) {
			t.Fatalf("%+v", s)
		}
	})
}

// A store's defects name the file their offset is in, so that the same damage in
// two files is two defects.
func TestStoreDefectFiles(t *testing.T) {
	d := newBuilder("messages")
	data := d.index(d.record(0, 1, 1, 0x80))
	store, err := dbx.NewStore(fstest.MapFS{"a.dbx": {Data: data}, "b.dbx": {Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, m := range messages(t, store.Messages()) {
		if m.Flags != item.FlagSeen || m.Status != dbx.StatusRead {
			t.Errorf("flags %v, status %v", m.Flags, m.Status)
		}
		files = append(files, m.Defects[0].File)
	}
	for _, d := range store.Defects() {
		if d.Code == dbx.DefectAmbiguousNoMessageText {
			files = append(files, d.File)
		}
	}
	if want := []string{"a.dbx", "b.dbx", "a.dbx", "b.dbx"}; !slices.Equal(files, want) {
		t.Errorf("files %q, want %q", files, want)
	}
}
