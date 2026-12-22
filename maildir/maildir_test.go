package maildir_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
)

func files(t testing.TB, fsys fs.FS) []string {
	t.Helper()
	var out []string
	if err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func inbox(t testing.TB, fsys fs.FS, opts ...maildir.Option) (*maildir.Store, *maildir.Folder) {
	t.Helper()
	s, err := maildir.NewStore(fsys, opts...)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.CreateFolder("")
	if err != nil {
		t.Fatal(err)
	}
	return s, f
}

// A delivery that fails part way leaves nothing behind, listed or not.
func TestFailedDelivery(t *testing.T) {
	for _, fsys := range []maildir.FS{&maildir.MemFS{}, maildir.Dir(t.TempDir())} {
		_, f := inbox(t, fsys)
		broken := io.MultiReader(strings.NewReader("Subject: half\n"), iotest.ErrReader(io.ErrUnexpectedEOF))
		if _, err := f.Deliver(broken, item.FlagSeen); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal(err)
		}
		if got := files(t, fsys); len(got) != 0 {
			t.Errorf("left %q", got)
		}
	}
}

func TestNamesStayInside(t *testing.T) {
	root := t.TempDir()
	box := filepath.Join(root, "box")
	if err := os.WriteFile(filepath.Join(root, "outside"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(box, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "a/b", `a\b`, "..", ".a", "a.", "a..b", "a\x00"} {
		s, _ := inbox(t, maildir.Dir(box))
		if _, err := s.CreateFolder(name); !errors.Is(err, maildir.ErrName) {
			t.Errorf("folder %q: %v", name, err)
		}
	}
	for _, unique := range []string{"../../x", "a/b", ".hidden", "a:2,S", "a;2,S", ""} {
		_, f := inbox(t, maildir.Dir(box), maildir.WithUniqueNames(func() string { return unique }))
		if _, err := f.Deliver(strings.NewReader("x"), 0); !errors.Is(err, maildir.ErrName) {
			t.Errorf("unique %q: %v", unique, err)
		}
	}
	s, _ := inbox(t, maildir.Dir(box))
	for _, path := range []string{"../outside", "cur/../../outside", "tmp/x", "/etc/passwd", "../cur/x", "cur"} {
		if _, err := s.Message(path); !errors.Is(err, maildir.ErrName) {
			t.Errorf("path %q: %v", path, err)
		}
	}
	if _, err := s.SetFlags(&maildir.Message{Path: "../outside"}, 0); !errors.Is(err, maildir.ErrName) {
		t.Error(err)
	}
}

// A name that is taken is never replaced.
func TestTakenNames(t *testing.T) {
	for _, fsys := range []maildir.FS{&maildir.MemFS{}, maildir.Dir(t.TempDir())} {
		_, f := inbox(t, fsys, maildir.WithUniqueNames(func() string { return "same" }))
		if _, err := f.Deliver(strings.NewReader("first"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Deliver(strings.NewReader("second"), 0); !errors.Is(err, fs.ErrExist) {
			t.Fatal(err)
		}
		data, err := fs.ReadFile(fsys, "new/same")
		if got := files(t, fsys); err != nil || string(data) != "first" || !slices.Equal(got, []string{"new/same"}) {
			t.Errorf("%q %v %q", data, err, got)
		}
	}
}

func TestKeywordsFull(t *testing.T) {
	_, f := inbox(t, &maildir.MemFS{})
	var keywords []string
	for i := range 26 {
		keywords = append(keywords, string(rune('A'+i)))
	}
	if _, err := f.Deliver(strings.NewReader("x"), 0, keywords...); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Deliver(strings.NewReader("x"), 0, "more"); !errors.Is(err, maildir.ErrKeywords) {
		t.Fatal(err)
	}
}

func TestReadOnly(t *testing.T) {
	s, err := maildir.NewStore(fstest.MapFS{"cur/a": {Data: []byte("Subject: a\n\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateFolder("x"); !errors.Is(err, maildir.ErrReadOnly) {
		t.Error(err)
	}
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		it, err := m.Item()
		if err != nil {
			t.Fatal(err)
		}
		if subject, _ := it.Subject(); subject != "a" || it.Provenance().Format != item.FormatMaildir {
			t.Error(subject, it.Provenance())
		}
	}
}

func TestMemFS(t *testing.T) {
	fsys := &maildir.MemFS{}
	_, f := inbox(t, fsys)
	if _, err := f.Deliver(strings.NewReader("x"), 0); err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(fsys, files(t, fsys)...); err != nil {
		t.Error(err)
	}
}

// noColons is a file system on which a colon is no part of a name, as on Windows.
type noColons struct{ fs.FS }

func (f noColons) Open(name string) (fs.File, error) {
	if strings.Contains(name, ":") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	return f.FS.Open(name)
}

func TestNoColonsInNames(t *testing.T) {
	store, err := maildir.NewStore(noColons{fstest.MapFS{
		"cur/1.a":   {Data: []byte("Subject: x\r\n\r\n")},
		"new/2.b":   {Data: []byte("Subject: y\r\n\r\n")},
		"tmp/.keep": {},
	}})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range store.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != 2 {
		t.Errorf("%d messages, want 2", n)
	}
}

func FuzzNameAndControlFiles(f *testing.F) {
	f.Add("1.a,S=1:2,DFab,x", []byte("0 K\n"), []byte("A\n\n1.a,S=1:0\n"), []byte("3 V1\n4 W1 :1.a,S=1:2,S\n"))
	f.Fuzz(func(t *testing.T, name string, dovecot, courier, uids []byte) {
		n := maildir.ParseName(name)
		n.Format(':')
		if !fs.ValidPath("cur/"+name) || strings.Contains(name, "/") {
			return
		}
		store, err := maildir.NewStore(fstest.MapFS{
			"cur/" + name:               {},
			"dovecot-keywords":          {Data: dovecot},
			"courierimapkeywords/:list": {Data: courier},
			"dovecot-uidlist":           {Data: uids},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range store.Messages() {
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}
