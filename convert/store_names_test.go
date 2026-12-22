package convert

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzSafeName(f *testing.F) {
	for _, s := range []string{"", ".", "..", "a/b", `c:\d`, "CON", "lpt1.txt", "com²", " x. ", "\u202Egnp.exe", "\xff\xfe", strings.Repeat("é", 100)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := safeName(s, maxSubject)
		if s == "" {
			return
		}
		if got == "" || got == "." || got == ".." || len(got) > maxSubject+1 || !utf8.ValidString(got) ||
			strings.ContainsAny(got, "<>:\"/\\|?*\x00\r\n\u202E") || strings.HasPrefix(got, ".") ||
			strings.HasSuffix(got, ".") || strings.HasSuffix(got, " ") || deviceName(got) {
			t.Fatalf("safeName(%q) = %q", s, got)
		}
	})
}

func TestFolderNames(t *testing.T) {
	n := &folderNames{sep: "/"}
	for _, c := range []struct {
		folder []string
		want   string
	}{
		{[]string{"Inbox"}, "Inbox"},
		{[]string{"inbox"}, "inbox-2"},
		{[]string{"INBOX"}, "INBOX-3"},
		{[]string{"inbox", "a"}, "inbox-2/a"},
		{[]string{"..", "nul"}, "_/_nul"},
		{[]string{"x.eml"}, "x.eml_"},
		{[]string{"Inbox"}, "Inbox"},
	} {
		if got := n.get(c.folder).path; got != c.want {
			t.Errorf("%q: %q, want %q", c.folder, got, c.want)
		}
	}
	deep := make([]string, 10_000)
	for i := range deep {
		deep[i] = "d"
	}
	if got := n.get(deep).path; strings.Count(got, "/") >= maxDepth {
		t.Errorf("a deep folder kept %d levels", strings.Count(got, "/"))
	}
}
