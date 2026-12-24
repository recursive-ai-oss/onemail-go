package convert_test

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
)

// One file that cannot be read is named in the report, and the rest of a
// Maildir is converted.
func TestStoreUnreadableMaildirFile(t *testing.T) {
	source := tree(t, map[string]string{
		"cur/1.a.h:2,S": stored("One"), "new/3.c.h": stored("Three"), ".Sent/cur/4.d.h:2,S": stored("Four"),
		"dovecot-keywords/x": "",
	})
	// A link to nothing is a file that cannot be read on any system.
	if err := os.Symlink(filepath.Join(source, "nowhere"), filepath.Join(source, "new", "2.b.h")); err != nil {
		t.Skip(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	report, err := convert.Store(context.Background(), source, dst, item.FormatEML)
	if err != nil || report.Read != 4 || report.Written != 3 || len(report.Errors) != 1 ||
		!strings.Contains(report.Errors[0].Error(), "2.b.h") ||
		runtime.GOOS != "windows" && !slices.ContainsFunc(report.Defects, func(d item.Defect) bool { return d.File == "dovecot-keywords" }) {
		t.Errorf("%+v, %v", report, err)
	}
}

// A Maildir folder has letters for 26 keywords, and a name has a limit.
func TestStoreKeywordLimits(t *testing.T) {
	var words []string
	for i := range 30 {
		words = append(words, fmt.Sprintf("k%02d", i))
	}
	source := tree(t, map[string]string{
		"a.eml": "X-Keywords: " + strings.Repeat("x", 300) + " u\u00a0v " + strings.Join(words, " ") + "\r\n" + stored("One"),
	})
	dst := filepath.Join(t.TempDir(), "out")
	report, err := convert.Store(context.Background(), source, dst, item.FormatMaildir)
	if err != nil || report.Written != 1 {
		t.Fatalf("%+v, %v", report, err)
	}
	keywords, err := os.ReadFile(filepath.Join(dst, "dovecot-keywords"))
	if err != nil || strings.Count(string(keywords), "\n") != 26 ||
		!slices.ContainsFunc(report.Losses, func(l convert.LossTotal) bool { return l.Code == convert.CodeKeywordsNotCarried }) {
		t.Errorf("%q, %+v, %v", keywords, report.Losses, err)
	}
}

// Folder names too long for a file system are shortened, stay distinct and
// are reported. No path element is over 255 bytes, which is what Linux, macOS
// and Windows all take.
func TestStoreLongFolderNames(t *testing.T) {
	stem := strings.Repeat("\u00e9\u65e5", 60) // 300 bytes, 120 UTF-16 units
	var names []string
	// A PST holds names of any length.
	pstName := longFolders(t, []string{stem + "A", stem + "B", stem + "b", strings.Repeat("a.", 200)})
	for _, to := range []item.Format{item.FormatEML, item.FormatMbox, item.FormatMaildir, item.FormatEMLX, item.FormatMSG} {
		dst := filepath.Join(t.TempDir(), "out")
		changed := 0
		report, err := convert.Store(context.Background(), pstName, dst, to, convert.WithProgress(func(r convert.StoreResult) {
			if slices.ContainsFunc(r.Losses, func(l item.Loss) bool { return l.Code == convert.CodeFolderNameChanged }) {
				changed++
			}
		}))
		if err != nil || report.Written != 4 || changed != 4 {
			t.Fatalf("%s: %d changed, %+v, %v", to, changed, report, err)
		}
		names = names[:0]
		for name := range files(t, dst) {
			for _, part := range strings.Split(name, "/") {
				if len(part) > 255 {
					t.Errorf("%s: an element of %d bytes", to, len(part))
				}
			}
			if base := path.Base(name); base != "dovecot-keywords" && base != "maildirfolder" {
				names = append(names, name)
			}
		}
		if len(names) != 4 {
			t.Errorf("%s: %d files for 4 folders", to, len(names))
		}
	}
}

func longFolders(t *testing.T, names []string) string {
	name := filepath.Join(t.TempDir(), "long.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		f, err := b.IPMSubtree().CreateFolder(n, "")
		if err != nil {
			t.Fatal(err)
		}
		m := mapi.NewMessage()
		m.Props.Set(mapi.String(mapi.PidTagSubject, "s"))
		if _, err := f.AddMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}
