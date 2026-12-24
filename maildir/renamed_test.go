package maildir_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
)

// Another program renames a message to set its flags, at any time: it is
// found by its unique name.
func TestRenamedAfterListing(t *testing.T) {
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	dir := t.TempDir()
	write := func(name, data string) {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(from, to string) {
		if err := os.Rename(filepath.Join(dir, filepath.FromSlash(from)), filepath.Join(dir, filepath.FromSlash(to))); err != nil {
			t.Fatal(err)
		}
	}
	write("cur/1.a.h"+sep+"2,", "one")
	write("cur/2.b.h"+sep+"2,", "two")
	write("cur/3.c.h"+sep+"2,", "three")
	write("new/4.d.h", "four")
	s, err := maildir.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var first *maildir.Message
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = m
			// While the folder is listed: two renamed, one of them from new.
			rename("cur/2.b.h"+sep+"2,", "cur/2.b.h"+sep+"2,S")
			rename("new/4.d.h", "cur/4.d.h"+sep+"2,F")
		}
		data, err := m.Raw()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(data))
	}
	if !slices.Equal(got, []string{"one", "two", "three", "four"}) {
		t.Fatalf("%q", got)
	}

	// After the listing.
	rename("cur/1.a.h"+sep+"2,", "cur/1.a.h"+sep+"2,RS")
	r, err := first.Open()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(data) != "one" {
		t.Fatal(string(data), err)
	}
	if m, err := first.Item(); err != nil || m == nil {
		t.Fatal(err)
	}
	if n, err := s.Copy(maildir.Dir(t.TempDir())); n != 4 || err != nil {
		t.Fatal(n, err)
	}
	m, err := s.SetFlags(first, item.FlagFlagged)
	if err != nil || !strings.HasSuffix(m.FileName, sep+"2,F") {
		t.Fatal(err)
	}
	// The message as first listed still leads to it, and not once it is gone.
	if data, err := first.Raw(); err != nil || string(data) != "one" {
		t.Fatal(string(data), err)
	}
	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(m.Path))); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Open(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

// A keyword file that cannot be read costs the names, not the messages.
func TestUnreadableControlFile(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"cur", "new", "dovecot-keywords"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "new", "1.a.h"), []byte("one"), 0o666); err != nil {
		t.Fatal(err)
	}
	s, err := maildir.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	// The directory stands for a file that cannot be read; Windows reads it
	// as an empty one.
	d := s.Defects()
	if n != 1 || runtime.GOOS != "windows" && (len(d) != 1 || d[0].Code != maildir.DefectMalformedControlFile || d[0].File != "dovecot-keywords") {
		t.Fatal(n, d)
	}
}
