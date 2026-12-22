package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"recursiveai.org/go/onemail/eml"
)

const message = "From: ann@example.org\r\nTo: bob@example.org\r\nSubject: Figures\r\n\r\nHello\r\n"

func write(t *testing.T, path, content string) {
	t.Helper()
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
	write(t, "store/.../cur/9.a:2,S", message)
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
