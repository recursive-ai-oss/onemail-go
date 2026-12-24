package pst_test

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// counts are the message and unread counts a committed folder states.
func counts(t *testing.T, data []byte, id ndb.NID) (content, unread int32) {
	t.Helper()
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	f, ok := s.Folder(id)
	if !ok {
		t.Fatalf("no folder %#x", uint32(id))
	}
	content, _ = f.Properties().Int32(mapi.ID(0x3602))
	unread, _ = f.Properties().Int32(mapi.ID(0x3603))
	return
}

func flagged(i int, flags int32) *mapi.Message {
	m := sample(i, 10)
	m.Props.Set(mapi.Int32(mapi.ID(0x0e07), flags))
	return m
}

func TestEditUnreadMovedThenReplaced(t *testing.T) {
	for _, c := range []struct {
		flags, unread int32
	}{{0, 1}, {1, 0}} {
		d := &disk{recorded: recorded{data: editable(t)}}
		e, err := pst.NewEditor(d, int64(len(d.data)))
		must(t, err)
		from := folderByName(t, e, "Inbox")
		to := folderByName(t, e, "Archive")
		id, err := e.AddMessage(from, flagged(30, 0))
		must(t, err)
		must(t, e.Commit())
		_, before := counts(t, d.data, from)
		_, there := counts(t, d.data, to)

		must(t, e.MoveMessage(id, to))
		must(t, e.ReplaceMessage(id, flagged(31, c.flags)))
		must(t, e.Commit())
		if n, u := counts(t, d.data, from); u != before-1 || n != 3 {
			t.Errorf("flags %d, source: %d messages, %d unread, %d before", c.flags, n, u, before)
		}
		if n, u := counts(t, d.data, to); u != there+c.unread || n != 1 {
			t.Errorf("flags %d, target: %d messages, %d unread", c.flags, n, u)
		}
	}
}

// A folder name held as a PT_STRING8 value stays one, byte for byte, when the
// folder or what it holds is edited.
func TestEditKeepsNarrowFolderName(t *testing.T) {
	d := &disk{recorded: recorded{data: editable(t)}}
	e, err := pst.NewEditor(d, int64(len(d.data)))
	must(t, err)
	top := e.IPMSubtree()
	id := folderByName(t, e, "Archive")
	name := mapi.NewProperty(mapi.ID(0x3001), mapi.TypeString8, []byte("Caf\xe9"))
	must(t, e.SetProperties(id, name))
	must(t, e.Commit())

	check := func(step string) {
		t.Helper()
		s, err := pst.NewFile(bytes.NewReader(d.data), int64(len(d.data)))
		must(t, err)
		f, ok := s.Folder(id)
		if !ok {
			t.Fatal(step, "folder lost")
		}
		p, ok := f.Properties().Props.Get(mapi.ID(0x3001))
		var stored []byte
		if ok {
			stored, err = p.Bytes()
			must(t, err)
		}
		if !ok || p.Type() != mapi.TypeString8 || !bytes.Equal(stored, []byte("Caf\xe9")) || f.Name != "Café" {
			t.Errorf("%s: %v %v %q, name %q", step, ok, p.Type(), stored, f.Name)
		}
		if got, err := e.FindFolder(top, "Café"); got != id {
			t.Errorf("%s: find %#x %v", step, uint32(got), err)
		}
	}
	check("set")
	_, err = e.AddMessage(id, sample(40, 10))
	must(t, err)
	must(t, e.Commit())
	check("message added")
	must(t, e.SetProperties(id, mapi.String(mapi.ID(0x3613), "IPF.Note")))
	must(t, e.Commit())
	check("another property set")
	_, err = e.CreateFolder(id, "Sub", "")
	must(t, err)
	must(t, e.Commit())
	check("subfolder made")
	must(t, e.MoveFolder(id, folderByName(t, e, "Inbox")))
	must(t, e.Commit())
	top = folderByName(t, e, "Inbox")
	check("moved")
}

func TestEditKeepsDeletedItems(t *testing.T) {
	d := &disk{recorded: recorded{data: editable(t)}}
	e, err := pst.NewEditor(d, int64(len(d.data)))
	must(t, err)
	id := folderByName(t, e, "Deleted Items")
	if err := e.DeleteFolder(id); !errors.Is(err, pst.ErrFolderOperation) {
		t.Error("delete:", err)
	}
	if err := e.MoveFolder(id, folderByName(t, e, "Inbox")); !errors.Is(err, pst.ErrFolderOperation) {
		t.Error("move:", err)
	}
	// Under another name it is still the folder the store names.
	must(t, e.RenameFolder(id, "Papierkorb"))
	if err := e.DeleteFolder(id); !errors.Is(err, pst.ErrFolderOperation) {
		t.Error("renamed:", err)
	}
	if e.HasChanges() != true {
		t.Error("the rename is lost")
	}
}
