package pst_test

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

func TestFindFolder(t *testing.T) {
	d := &disk{recorded: recorded{data: editable(t)}}
	e, err := pst.NewEditor(d, int64(len(d.data)))
	must(t, err)
	top := e.IPMSubtree()
	if top != folderByName(t, e, "Top of Personal Folders") {
		t.Fatalf("top %#x", uint32(top))
	}
	find := func(parent ndb.NID, want ndb.NID, names ...string) {
		t.Helper()
		if got, err := e.FindFolder(parent, names...); got != want || (want == 0) != errors.Is(err, pst.ErrFolderNotFound) {
			t.Errorf("%#x %q: %#x, %v", uint32(parent), names, uint32(got), err)
		}
	}
	old := folderByName(t, e, "Old")
	find(top, old, "Archive", "Old")
	find(ndb.NIDRootFolder, old, "Top of Personal Folders", "Archive", "Old")
	find(top, top)
	find(top, 0, "Old")
	find(top, 0, "archive")
	find(12345, 0)

	// Changes not yet committed are seen.
	made, err := e.CreateFolder(top, "a/b", "")
	must(t, err)
	find(top, made, "a/b")
	must(t, e.RenameFolder(old, "Older"))
	find(top, old, "Archive", "Older")
	find(top, 0, "Archive", "Old")
	must(t, e.MoveFolder(old, made))
	find(top, old, "a/b", "Older")
}

func ExampleEditor_FindFolder() {
	dir, err := os.MkdirTemp("", "pst")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "mail.pst")
	b, err := pst.Create(name)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := b.IPMSubtree().CreateFolder("Inbox", ""); err != nil {
		log.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		log.Fatal(err)
	}
	if err := b.Close(); err != nil {
		log.Fatal(err)
	}

	e, err := pst.OpenEditor(name)
	if err != nil {
		log.Fatal(err)
	}
	defer e.Close()
	inbox, err := e.FindFolder(e.IPMSubtree(), "Inbox")
	if err != nil {
		log.Fatal(err)
	}
	folder, err := e.Folder(inbox)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(folder.Name)
	// Output: Inbox
}
