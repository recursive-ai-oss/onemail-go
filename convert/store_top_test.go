package convert_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
)

// topNamed is a store whose top folder is called top, with a message in
// Inbox/Sub and one in a folder beside the top that has beside as its name.
func topNamed(t *testing.T, top, beside string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "s.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	add := func(f *pst.FolderWriter, err error, subject string) {
		t.Helper()
		check(err)
		m := mapi.NewMessage()
		m.Props.Add(mapi.String(mapi.ID(0x001a), "IPM.Note"), mapi.String(mapi.ID(0x0037), subject))
		_, err = f.AddMessage(m)
		check(err)
	}
	sub, err := b.IPMSubtree().GetOrCreatePath("Inbox/Sub", "")
	add(sub, err, "in sub")
	if beside != "" {
		other, err := b.Root().CreateFolder("beside", "")
		add(other, err, "beside the top")
	}
	_, err = b.Complete()
	check(err)
	check(b.Close())

	e, err := pst.OpenEditor(name)
	check(err)
	ipm := e.IPMSubtree()
	if beside != "" {
		other, err := e.FindFolder(0x122, "beside")
		check(err)
		check(e.SetProperties(other, mapi.String(mapi.ID(0x3001), beside)))
	}
	check(e.SetProperties(ipm, mapi.String(mapi.ID(0x3001), top)))
	check(e.Commit())
	check(e.Close())
	return name
}

func TestTopFolderByAnyName(t *testing.T) {
	source := topNamed(t, "Outlook data file", "")
	dst := filepath.Join(t.TempDir(), "c.pst")
	if _, err := convert.CompactPST(context.Background(), source, dst); err != nil {
		t.Fatal(err)
	}
	const want = "map[Top of Personal Folders/Inbox/Sub:[in sub]]"
	if got := fmt.Sprint(subjects(t, dst)); got != want {
		t.Error("compacted:", got)
	}

	added := topNamed(t, "Persönliche Ordner", "")
	if _, err := convert.Store(context.Background(), source, added, item.FormatPST, convert.WithAddToExisting()); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(subjects(t, added)); got != "map[Persönliche Ordner/Inbox/Sub:[in sub in sub]]" {
		t.Error("added:", got)
	}
}

// A folder beside the top that shares its name is not the top.
func TestTopFolderNameTwice(t *testing.T) {
	source := topNamed(t, "Mail", "Mail")
	dst := filepath.Join(t.TempDir(), "c.pst")
	if _, err := convert.CompactPST(context.Background(), source, dst); err != nil {
		t.Fatal(err)
	}
	const want = "map[Mail:[beside the top] Top of Personal Folders/Inbox/Sub:[in sub]]"
	if got := fmt.Sprint(subjects(t, dst)); got != want {
		t.Error(got)
	}
}
