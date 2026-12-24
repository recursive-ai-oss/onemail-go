package dbx_test

import (
	"io"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/item"
)

// Messages that all name one text cost what the file may, not the text times
// their number; reading one again costs nothing more.
func TestSharedTextIsCounted(t *testing.T) {
	d := newBuilder("messages")
	text := d.chain(mail("Big", 100_000))
	var records []uint32
	for i := range 500 {
		records = append(records, d.record(0, i, 4, text))
	}
	file := open(t, d.index(records...))
	for pass := range 2 {
		total, cut := 0, 0
		for m, err := range file.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			raw, err := m.Raw()
			if err != nil {
				t.Fatal(err)
			}
			r, err := m.Open()
			if err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, r)
			r.Close()
			if err != nil || int(n) != len(raw) {
				t.Fatal(n, len(raw), err)
			}
			total += len(raw)
			if len(raw) < 100_000 {
				cut++
			}
		}
		if total != 1<<20 || cut == 0 {
			t.Errorf("pass %d: %d bytes of text, %d messages cut", pass, total, cut)
		}
	}
	if !slices.ContainsFunc(file.Defects(), func(d item.Defect) bool { return d.Code == dbx.DefectTextLimit }) {
		t.Errorf("defects: %v", file.Defects())
	}
}
