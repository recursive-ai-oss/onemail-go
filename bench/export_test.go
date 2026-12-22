package bench_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestExport writes the Outlook inputs to the directory BENCH_EXPORT names, so
// that readers outside this module can be run on the same bytes.
func TestExport(t *testing.T) {
	dir := os.Getenv("BENCH_EXPORT")
	if dir == "" {
		t.Skip("BENCH_EXPORT is not set")
	}
	put := func(name string, data []byte, err error) {
		if err == nil {
			path := filepath.Join(dir, name)
			if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				err = os.WriteFile(path, data, 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := msgFile(msgSpec())
	put("bench.msg", data, err)
	path := filepath.Join(t.TempDir(), "bench.pst")
	if err := buildPST(path, pstSpecs()); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	put("bench.pst", data, err)
	data, err = olmFile(olmSpecs())
	put("bench.olm", data, err)
	for name, f := range dbxStore(dbxSpecs()) {
		put("dbx/"+name, f.Data, nil)
	}
	data, err = json.Marshal(msgSpec())
	put("msg-spec.json", data, err)
	data, err = json.Marshal(pstSpecs())
	put("pst-specs.json", data, err)
}
