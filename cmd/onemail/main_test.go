package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"recursiveai.org/go/onemail/eml"
)

const message = "From: ann@example.org\r\nTo: bob@example.org\r\nSubject: Figures\r\n\r\nHello\r\n"

func write(t *testing.T, path, content string) {
	t.Helper()
	// Windows has no colon in file names: a Maildir there has ";" instead.
	if runtime.GOOS == "windows" {
		path = strings.ReplaceAll(path, ":2,", ";2,")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}

// tree gives every file below dir with its content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func tool(args ...string) (int, string) {
	var out, errs bytes.Buffer
	code := run(args, &out, &errs)
	return code, out.String() + errs.String()
}

// TestNothingIsReplaced runs every writing command against names that are
// taken and requires that each file keeps its content.
func TestNothingIsReplaced(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "one.eml", message)
	write(t, "md/cur/1.a:2,S", message)
	for _, name := range []string{"eml", "mbox", "msg", "pst", "tnef", "ics", "emlx"} {
		write(t, "old."+name, "already here")
	}
	write(t, "out/keep.txt", "already here")
	before := tree(t, ".")
	for _, args := range [][]string{
		{"convert", "--to", "eml", "one.eml", "old.eml"},
		{"convert", "one.eml", "one.eml"},
		{"convert", "one.eml", "old.mbox"},
		{"convert", "one.eml", "old.msg"},
		{"convert", "one.eml", "old.pst"},
		{"convert", "one.eml", "old.tnef"},
		{"convert", "--to", "emlx", "one.eml", "old.emlx"},
		{"convert", "--to", "maildir", "one.eml", "out"},
		{"export", "one.eml", "out"},
		{"export", "md", "md"},
		{"export", "md", "md/inside"},
		{"recover", "one.eml", "out"},
	} {
		if code, out := tool(args...); code != 1 {
			t.Errorf("%v: exit %d: %s", args, code, out)
		}
	}
	after := tree(t, ".")
	if len(after) != len(before) {
		t.Errorf("files %d, then %d", len(before), len(after))
	}
	for name, content := range before {
		if after[name] != content {
			t.Errorf("%s was changed", name)
		}
	}
}

// TestHostileNames exports a store whose folders and subjects try to leave the
// output directory.
func TestHostileNames(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for i, subject := range []string{"../../../up", `..\..\back`, "/abs", "CON", strings.Repeat("a", 300), "\x1b]0;title\x07"} {
		write(t, filepath.Join("store", "cur", string(rune('1'+i))+".a:2,S"),
			strings.Replace(message, "Figures", subject, 1))
	}
	if runtime.GOOS != "windows" { // which has no folder of dots
		write(t, "store/.../cur/9.a:2,S", message)
	}
	write(t, "store/.CON.LPT1/cur/9.a:2,S", message)
	for _, format := range []string{"eml", "mbox", "maildir"} {
		if code, out := tool("export", "--format", format, "store", "w/x/"+format); code != 0 {
			t.Errorf("%s: exit %d: %s", format, code, out)
		}
	}
	for name := range tree(t, ".") {
		if !strings.HasPrefix(name, "store/") && !strings.HasPrefix(name, "w/x/") {
			t.Errorf("written outside the output: %q", name)
		}
	}
	if _, out := tool("inspect", "store"); strings.ContainsAny(out, "\x1b\x07") {
		t.Errorf("a control sequence reaches the terminal: %q", out)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"x"}, {"inspect"}, {"inspect", "--no", "a"}, {"convert", "a"},
		{"convert", "a", "b", "--to"}, {"convert", "a", "b.unknown"}, {"export", "--format", "x", "a", "b"}} {
		if code, out := tool(args...); code != 2 || !strings.Contains(out, "usage:") {
			t.Errorf("%q: exit %d: %s", args, code, out)
		}
	}
}

// TestMessageWithNothing converts a record's view that has no sender,
// recipient or date: none is made up.
func TestMessageWithNothing(t *testing.T) {
	m, err := draftOf(mustParse(t, "Subject: bare\r\n\r\nx\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	m.WriteTo(&b)
	for _, field := range []string{"From:", "To:", "Date:", "Message-ID:", "invalid"} {
		if strings.Contains(b.String(), field) {
			t.Errorf("%s in %q", field, b.String())
		}
	}
}

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"..", "a/b", "CON.txt", " x. ", "\x00", strings.Repeat("é", 90)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n := safeName(s, 80)
		if n == "." || n == ".." || strings.ContainsAny(n, "/\\:\x00") || len(n) > 81 || !utf8.ValidString(n) || reserved(n) {
			t.Errorf("%q gives %q", s, n)
		}
	})
}

func mustParse(t *testing.T, s string) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestConvertStore converts stores with the options that only they take.
func TestConvertStore(t *testing.T) {
	t.Chdir(t.TempDir())
	dated := func(subject, envelope, date string) string {
		return "From ann@example.org " + envelope + "\nSubject: " + subject + "\nDate: " + date + "\n\nHello\n\n"
	}
	write(t, "in.mbox", dated("early", "Mon Jan  1 10:00:00 2024", "Mon, 1 Jan 2024 10:00:00 +0000")+dated("late", "Fri Mar  1 10:00:00 2024", "Fri, 1 Mar 2024 10:00:00 +0000"))
	must := func(want int, args ...string) string {
		t.Helper()
		code, out := tool(args...)
		if code != want {
			t.Fatalf("%v: exit %d: %s", args, code, out)
		}
		return out
	}
	out := must(0, "convert", "--json", "--progress", "in.mbox", "all.pst")
	for _, want := range []string{`"read":2,"written":2,"skipped":0`, `"subject":"late","outcome":"written"`, "2 written [] late"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
	if out = must(0, "convert", "--since", "2024-02-01", "--mbox-variant", "mboxo", "in.mbox", "new.mbox"); !strings.Contains(out, "read 2, written 1, skipped 1") {
		t.Error(out)
	}
	// A single message joins the store that the first run made.
	write(t, "one.eml", message)
	must(0, "convert", "--add-to-existing", "one.eml", "all.pst")
	if out = must(0, "inspect", "all.pst"); !strings.Contains(out, "Figures") || !strings.Contains(out, "early") {
		t.Error(out)
	}
	must(1, "convert", "in.mbox", "all.pst")
	must(1, "convert", "--add-to-existing", "in.mbox", "absent.pst")
	for _, args := range [][]string{
		{"--add-to-existing", "--to", "eml", "in.mbox", "x"},
		{"--mbox-variant", "mboxz", "in.mbox", "x.mbox"},
		{"--mbox-variant", "mboxo", "in.mbox", "x.pst"},
		{"--since", "yesterday", "in.mbox", "x.pst"},
		{"--since", "2024-01-01", "one.eml", "x.pst"},
	} {
		must(2, append([]string{"convert"}, args...)...)
	}
}

// convert takes --format as export and recover do, and vcard is vcf.
func TestFormatSpellings(t *testing.T) {
	t.Chdir(t.TempDir())
	card := "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann\r\nEND:VCARD\r\n"
	if err := os.WriteFile("a.vcf", []byte(card), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := run([]string{"convert", "--format", "vcard", "a.vcf", "b"}, &out, &errs); code != 0 {
		t.Fatalf("%d %s", code, errs.String())
	}
}
