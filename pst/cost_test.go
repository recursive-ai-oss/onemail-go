package pst_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"runtime"
	"testing"

	"recursiveai.org/go/onemail/pst"
)

func stored(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	must(t, err)
	defer f.Close()
	z, err := gzip.NewReader(f)
	must(t, err)
	data, err := io.ReadAll(z)
	must(t, err)
	return data
}

// The hierarchy table of this store has 300 rows that all name one value of
// 100,000 bytes as the folder's name. Only the start of it is read for each.
func TestFolderRowsNamingOneLongValue(t *testing.T) {
	data := stored(t, "shared-folder-names.pst.gz")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	runtime.ReadMemStats(&after)
	if n := len(s.Folders()); n < 300 {
		t.Errorf("%d folders", n)
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 40 {
		t.Errorf("opening allocated %d MB", mb)
	}
}
