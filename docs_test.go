package onemail_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// lines returns the lines of s without indentation and without blank ones,
// each ended by a newline, so that a sample compares with the body it is taken
// from.
func lines(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// pages returns README.md and the pages of docs/.
func pages(t *testing.T) map[string]string {
	names, err := filepath.Glob("docs/*.md")
	if err != nil || len(names) == 0 {
		t.Fatal("no pages in docs/", err)
	}
	out := map[string]string{}
	for _, name := range append(names, "README.md", "CHANGELOG.md") {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.ToSlash(name)] = strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	return out
}

// TestDocsSamples checks that every Go block of the pages is part of an example
// that go test runs: one with an Output comment.
func TestDocsSamples(t *testing.T) {
	var examples []string
	start := regexp.MustCompile(`(?m)^func Example\w*\(\) \{\n`)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		source := strings.ReplaceAll(string(data), "\r\n", "\n")
		for _, at := range start.FindAllStringIndex(source, -1) {
			body, _, _ := strings.Cut(source[at[1]:], "\n}\n")
			if strings.Contains(body, "// Output:") {
				examples = append(examples, "\n"+lines(body))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile("(?ms)^```go\n(.*?)^```$")
	for name, page := range pages(t) {
	blocks:
		for _, m := range block.FindAllStringSubmatch(page, -1) {
			for _, example := range examples {
				if strings.Contains(example, "\n"+lines(m[1])) {
					continue blocks
				}
			}
			t.Errorf("%s: no example holds this block:\n%s", name, m[1])
		}
	}
}

// anchor is the name a heading is linked by.
func anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// TestDocsLinks checks that every relative link of the pages leads to a file of
// the repository and, with a fragment, to one of its headings.
func TestDocsLinks(t *testing.T) {
	all := pages(t)
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading := regexp.MustCompile(`(?m)^#{1,6} (.+)$`)
	code := regexp.MustCompile("(?ms)^```.*?^```$")
	for name, page := range all {
		for _, m := range link.FindAllStringSubmatch(code.ReplaceAllString(page, ""), -1) {
			if strings.Contains(m[1], "://") {
				continue
			}
			file, fragment, _ := strings.Cut(m[1], "#")
			target := name
			if file != "" {
				target = filepath.ToSlash(filepath.Join(filepath.Dir(name), file))
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: %s: %v", name, m[1], err)
				continue
			}
			if fragment == "" {
				continue
			}
			found := false
			for _, h := range heading.FindAllStringSubmatch(code.ReplaceAllString(all[target], ""), -1) {
				found = found || anchor(h[1]) == fragment
			}
			if !found {
				t.Errorf("%s: %s: no such heading", name, m[1])
			}
		}
	}
}
