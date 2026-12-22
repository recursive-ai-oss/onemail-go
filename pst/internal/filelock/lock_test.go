package filelock

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A path past the 260 characters of the old Windows limit opens like any other,
// given whole or relative.
func TestLongPath(t *testing.T) {
	dir := t.TempDir()
	for len(dir) < 400 {
		dir = filepath.Join(dir, strings.Repeat("d", 50))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "a.pst")
	f, err := OpenWriter(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	t.Chdir(dir)
	if f, err = OpenWriter("a.pst", os.O_RDWR); err != nil {
		t.Fatal(err)
	}
	f.Close()
}
