package convert_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/convert"
	meml "recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
)

func stored(subject string) string {
	return "From: Ada <ada@example.org>\r\nTo: Grace <grace@example.net>\r\nSubject: " + subject +
		"\r\nDate: Tue, 5 Mar 2024 10:00:00 +0000\r\nMessage-ID: <" + strings.ReplaceAll(subject, " ", "") +
		"@example.org>\r\nContent-Type: text/plain\r\n\r\nBody of " + subject + "\r\n"
}

const card = "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann Example\r\nN:Example;Ann;;;\r\nEND:VCARD\r\n"

const event = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTAMP:20240305T100000Z\r\n" +
	"DTSTART:20240306T100000Z\r\nSUMMARY:Planning\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// tree writes files under a new directory.
func tree(t testing.TB, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		// Windows has no colon in file names: a Maildir there has ";" instead.
		if runtime.GOOS == "windows" {
			name = strings.ReplaceAll(name, ":2,", ";2,")
		}
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// files lists what is under a directory, with contents.
func files(t testing.TB, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

// mailbox is a Maildir with a read, flagged message in a nested folder.
func mailbox(t testing.TB) string {
	root := tree(t, map[string]string{
		"cur/1.a.host:2,S":          stored("Read one"),
		"new/2.b.host":              stored("New one"),
		".Work.Plans/cur/3.c:2,FRS": stored("Flagged one"),
		".Work.Plans/tmp/.keep":     "",
		".Work.Plans/new/.keep":     "",
		"tmp/.keep":                 "",
	})
	os.Remove(filepath.Join(root, ".Work.Plans", "new", ".keep"))
	return root
}

// subjects maps each folder of the items in a destination to their subjects,
// by converting it once more into a sink that only looks.
func subjects(t *testing.T, source string) map[string][]string {
	t.Helper()
	s := &look{found: map[string][]string{}, flags: map[string]item.Flags{}}
	if _, err := convert.StoreTo(context.Background(), source, s, item.FormatEML); err != nil {
		t.Fatal(err)
	}
	return s.found
}

type look struct {
	found map[string][]string
	flags map[string]item.Flags
	skip  string
}

func (s *look) Write(_ context.Context, e *convert.StoreEntry) (string, error) {
	if e.Subject == s.skip && s.skip != "" {
		return "", fmt.Errorf("%w: not wanted", convert.ErrSkipItem)
	}
	k := strings.Join(e.Folder, "/")
	s.found[k] = append(s.found[k], e.Subject)
	slices.Sort(s.found[k])
	s.flags[e.Subject] = e.Flags &^ item.FlagRecent
	return "", nil
}
func (s *look) Commit() error { return nil }
func (s *look) Close() error  { return nil }

func TestStoreRoundTrips(t *testing.T) {
	source := mailbox(t)
	want := "map[:[New one Read one] Work/Plans:[Flagged one]]"
	for _, to := range []item.Format{item.FormatEML, item.FormatMbox, item.FormatMaildir,
		item.FormatEMLX, item.FormatMSG, item.FormatPST, item.FormatTNEF} {
		t.Run(string(to), func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out")
			report, err := convert.Store(context.Background(), source, dst, to)
			if err != nil || !report.Complete || report.Read != 3 || report.Written != 3 {
				t.Fatalf("%+v, %v", report, err)
			}
			if to == item.FormatTNEF {
				return
			}
			s := &look{found: map[string][]string{}, flags: map[string]item.Flags{}}
			if _, err := convert.StoreTo(context.Background(), dst, s, item.FormatEML); err != nil {
				t.Fatal(err)
			}
			got := s.found
			if to == item.FormatPST {
				// A PST's folders are below its subtree of user folders.
				got = map[string][]string{}
				for k, v := range s.found {
					_, rest, _ := strings.Cut(k, "/")
					got[rest] = v
				}
			}
			if fmt.Sprint(got) != want {
				t.Errorf("got %v", got)
			}
			// MSG files have no place for what a new PST keeps in the same
			// properties, and EML files none at all.
			if to != item.FormatEML {
				if f := s.flags["Flagged one"]; f != item.FlagSeen|item.FlagAnswered|item.FlagFlagged {
					t.Errorf("flags %v", f)
				}
			}
		})
	}
}

// What was put aside comes back from the same folders.
func TestStoreReadsItsSideItems(t *testing.T) {
	source := tree(t, map[string]string{"Work/a.eml": stored("Mail"), "Work/e.ics": event})
	for _, to := range []item.Format{item.FormatEML, item.FormatMaildir, item.FormatMbox, item.FormatEMLX} {
		dst := filepath.Join(t.TempDir(), "out")
		if _, err := convert.Store(context.Background(), source, dst, to); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(subjects(t, dst)); got != "map[Work:[Mail Planning]]" {
			t.Errorf("%s: %s", to, got)
		}
	}
}

func TestStoreNeverOverwrites(t *testing.T) {
	source := mailbox(t)
	for _, to := range everyTarget {
		dir := tree(t, map[string]string{"out/old": "old", "file": "old"})
		for _, dst := range []string{"out", "file"} {
			_, err := convert.Store(context.Background(), source, filepath.Join(dir, dst), to)
			if !errors.Is(err, convert.ErrDestination) || !errors.Is(err, fs.ErrExist) {
				t.Errorf("%s over %s: %v", to, dst, err)
			}
		}
		if got := files(t, dir); len(got) != 2 || got["out/old"] != "old" || got["file"] != "old" {
			t.Errorf("%s: %v", to, got)
		}
	}
	_, err := convert.Store(context.Background(), source, filepath.Join(source, "out"), item.FormatEML)
	if !errors.Is(err, convert.ErrDestination) {
		t.Errorf("into the source: %v", err)
	}
}

func TestStoreCancelled(t *testing.T) {
	source := mailbox(t)
	for _, c := range []struct {
		to   item.Format
		name string
		left int
	}{{item.FormatPST, "out.pst", 0}, {item.FormatMbox, "out.mbox", 0}, {item.FormatEML, "out", 2}} {
		ctx, cancel := context.WithCancel(context.Background())
		dir := t.TempDir()
		report, err := convert.Store(ctx, source, filepath.Join(dir, c.name), c.to,
			convert.WithProgress(func(r convert.StoreResult) {
				if r.Index == 1 {
					cancel()
				}
			}))
		if !errors.Is(err, context.Canceled) || report.Complete || report.Read != 2 {
			t.Errorf("%s: %+v, %v", c.to, report, err)
		}
		if got := files(t, dir); len(got) != c.left {
			t.Errorf("%s left %d files", c.to, len(got))
		}
	}
}

func TestStoreCountsEveryItem(t *testing.T) {
	source := tree(t, map[string]string{
		"a.eml": stored("Good"), "b.bin": "\x00\x01\x02", "c.eml": "", "d.msg": "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1junk",
		"e.pst": "!BDNjunk", "People/ann.vcf": card, "Events/e.ics": event, "f.eml": stored("Unwanted"),
	})
	s := &look{found: map[string][]string{}, flags: map[string]item.Flags{}, skip: "Unwanted"}
	report, err := convert.StoreTo(context.Background(), source, s, item.FormatEML, convert.WithMaxErrors(2))
	if err != nil {
		t.Fatal(err)
	}
	if report.Read != 8 || report.Written != 3 || report.SkippedBy[convert.SkipUnreadable] != 4 ||
		report.SkippedBy[convert.SkipFailed] != 1 || len(report.Errors) != 2 {
		t.Errorf("%+v", report)
	}

	dst := filepath.Join(t.TempDir(), "out")
	report, err = convert.Store(context.Background(), source, dst, item.FormatVCard)
	if err != nil || report.Written != 1 || report.SkippedBy[convert.SkipNotContactItem] != 3 {
		t.Errorf("%+v, %v", report, err)
	}
	if got := files(t, dst); got["People/1-Ann Example.vcf"] != card {
		t.Errorf("%v", got)
	}
}

// hostile is a PST with folder names that must not become paths.
func hostile(t *testing.T) (string, []string) {
	name := filepath.Join(t.TempDir(), "h.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"..", "../../up", `a\b:c`, "CON", "Twin", "twin", "_items", "x.mbox", ".hidden", "end. ",
		strings.Repeat("long", 60)}
	for _, n := range names {
		f, err := b.IPMSubtree().CreateFolder(n, "")
		if err != nil {
			t.Fatal(err)
		}
		m := mapi.NewMessage()
		m.Props.Set(mapi.String(mapi.PidTagSubject, "../"+n))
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
	return name, names
}

func TestStoreHostileNames(t *testing.T) {
	source, names := hostile(t)
	for _, to := range []item.Format{item.FormatEML, item.FormatMbox, item.FormatMaildir,
		item.FormatEMLX, item.FormatMSG} {
		base := t.TempDir()
		dst := filepath.Join(base, "a", "b", "out")
		report, err := convert.Store(context.Background(), source, dst, to)
		if err != nil || report.Written != len(names) {
			t.Fatalf("%s: %+v, %v", to, report, err)
		}
		for name := range files(t, base) {
			if !strings.HasPrefix(name, "a/b/out/") {
				t.Errorf("%s wrote %s", to, name)
			}
		}
		got := subjects(t, dst)
		n := 0
		for _, v := range got {
			n += len(v)
		}
		if n != len(names) {
			t.Errorf("%s: %d read back of %d: %v", to, n, len(names), got)
		}
	}
}

func TestCompactPST(t *testing.T) {
	source, names := hostile(t)
	dst := filepath.Join(t.TempDir(), "c.pst")
	report, err := convert.CompactPST(context.Background(), source, dst)
	if err != nil || report.Written != len(names) {
		t.Fatalf("%+v, %v", report, err)
	}
	if a, b := subjects(t, source), subjects(t, dst); fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("%v\nbecame\n%v", a, b)
	}
}

func TestStoreDates(t *testing.T) {
	source := tree(t, map[string]string{"a.eml": stored("In"), "b.eml": "Subject: undated\r\n\r\n"})
	report, err := convert.Store(context.Background(), source, filepath.Join(t.TempDir(), "o"), item.FormatEML,
		convert.WithDateRange(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{}))
	if err != nil || report.Written != 1 || report.SkippedBy[convert.SkipOutsideDates] != 1 {
		t.Errorf("%+v, %v", report, err)
	}
}

// Every loss a conversion reports is one its fidelity cell lists.
func TestFidelityListsWhatIsLost(t *testing.T) {
	if n := len(convert.FidelityMatrix()); n != 10*len(everyTarget) {
		t.Fatalf("%d cells", n)
	}
	source := mailbox(t)
	for _, to := range everyTarget {
		cell, _ := convert.Fidelity(convert.SourceMIME, to)
		convert.Store(context.Background(), source, filepath.Join(t.TempDir(), "o"), to,
			convert.WithProgress(func(r convert.StoreResult) {
				if r.Skipped != cell.Skip {
					t.Errorf("%s: skipped as %q, not %q", to, r.Skipped, cell.Skip)
				}
				for _, l := range r.Losses {
					if l.Kind != item.LossInternal && !slices.Contains(cell.Codes, l.Code) {
						t.Errorf("%s does not list %s", to, l.Code)
					}
				}
			}))
	}
}

func FuzzStore(f *testing.F) {
	for _, s := range []string{stored("seed"), card, event, "From a@b Tue Mar  5 10:00:00 2024\nStatus: RO\n\nx\n",
		"12\nSubject: x\n\n", "[\"vcard\",[[\"fn\",{},\"text\",\"a\"]]]", "!BDN", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		source := filepath.Join(tree(t, map[string]string{"x": string(data)}))
		for _, to := range []item.Format{item.FormatMbox, item.FormatPST, item.FormatVCard} {
			report, err := convert.Store(context.Background(), source, filepath.Join(t.TempDir(), "o"), to)
			if err == nil && report.Read != report.Written+report.Skipped {
				t.Fatalf("%+v", report)
			}
		}
	})
}

func ExampleStore() {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	mbox := filepath.Join(dir, "inbox.mbox")
	if err := os.WriteFile(mbox, []byte("From ada@example.org Tue Mar  5 10:00:00 2024\n"+
		"From: ada@example.org\nSubject: Hello\nStatus: RO\n\nHi.\n\n"), 0o600); err != nil {
		panic(err)
	}

	report, err := convert.Store(context.Background(), mbox, filepath.Join(dir, "mail.pst"), item.FormatPST)
	if err != nil {
		panic(err)
	}
	fmt.Println(report.Read, "read,", report.Written, "written,", report.Skipped, "skipped")
	// Output: 1 read, 1 written, 0 skipped
}

func TestStoreAddsToExisting(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "mail.pst")
	if _, err := convert.Store(context.Background(), mailbox(t), dst, item.FormatPST); err != nil {
		t.Fatal(err)
	}
	before := files(t, dir)
	more := tree(t, map[string]string{"work/plans/d.eml": stored("Added"), "e.eml": stored("Also added")})

	ctx, cancel := context.WithCancel(context.Background())
	_, err := convert.Store(ctx, more, dst, item.FormatPST, convert.WithAddToExisting(),
		convert.WithProgress(func(convert.StoreResult) { cancel() }))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := files(t, dir); len(got) != 1 || got["mail.pst"] != before["mail.pst"] {
		t.Fatalf("a cancelled run changed the store or left %d files", len(got))
	}

	report, err := convert.Store(context.Background(), more, dst, item.FormatPST, convert.WithAddToExisting())
	if err != nil || report.Written != 2 {
		t.Fatalf("%+v, %v", report, err)
	}
	want := "map[Top of Personal Folders:[Also added New one Read one] Top of Personal Folders/Work/Plans:[Added Flagged one]]"
	if got := fmt.Sprint(subjects(t, dst)); got != want {
		t.Errorf("got %s", got)
	}

	for _, bad := range []string{filepath.Join(dir, "none.pst"), filepath.Join(more, "e.eml")} {
		if _, err := convert.Store(context.Background(), mailbox(t), bad, item.FormatPST, convert.WithAddToExisting()); err == nil {
			t.Errorf("added to %s", bad)
		}
	}
	if got := files(t, more); got["e.eml"] != stored("Also added") {
		t.Error("a file that is no store was changed")
	}
}

func TestStoreReportsWhatLimitsCut(t *testing.T) {
	source := tree(t, map[string]string{"a.eml": stored(strings.Repeat("long ", 50))})
	limits := meml.DefaultLimits()
	limits.MaxTotalBytes = 400
	report, err := convert.Store(context.Background(), source, filepath.Join(t.TempDir(), "o.pst"), item.FormatPST,
		convert.WithMIMEOptions(meml.WithLimits(limits)))
	if err != nil || report.WithContentLoss != 1 ||
		!slices.ContainsFunc(report.Losses, func(l convert.LossTotal) bool { return l.Code == convert.CodeLimitExceeded }) {
		t.Errorf("%+v, %v", report, err)
	}
}

// everyTarget is every format a store conversion writes.
var everyTarget = []item.Format{item.FormatEML, item.FormatMbox, item.FormatMaildir, item.FormatEMLX,
	item.FormatICS, item.FormatVCard, item.FormatJCal, item.FormatJCard, item.FormatXCal, item.FormatXCard,
	item.FormatTNEF, item.FormatMSG, item.FormatPST}
