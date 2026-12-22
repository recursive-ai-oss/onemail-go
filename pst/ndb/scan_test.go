package ndb_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/pst/ndb"
)

func FuzzScan(f *testing.F) {
	for _, l := range []ndb.Layout{ndb.ANSI, ndb.Unicode, ndb.Unicode4K} {
		// One block of each form at the start of an otherwise empty page.
		b := make([]byte, 8192)
		trailer := b[l.BlockExtent(8)-blockTrailer(l):]
		trailer[0] = 8
		f.Add(b[:l.BlockExtent(8)], uint8(l), true, int64(0))
		f.Add(b, uint8(l), false, int64(600))
	}
	f.Fuzz(func(t *testing.T, data []byte, layout uint8, damaged bool, from int64) {
		opts := []ndb.ScanOption{ndb.ScanFrom(from)}
		if damaged {
			opts = append(opts, ndb.ScanDamaged())
		}
		var last int64
		for x, err := range ndb.Scan(bytes.NewReader(data), int64(len(data)), ndb.Layout(layout), opts...) {
			if err != nil {
				t.Fatal(err)
			}
			end := x.Offset + int64(x.Size)
			if x.Offset < 0 || end > int64(len(data)) || end < last {
				t.Fatalf("%+v of %d bytes after %d", x, len(data), last)
			}
			last = end
		}
	})
}

func blockTrailer(l ndb.Layout) int {
	switch l {
	case ndb.ANSI:
		return 12
	case ndb.Unicode4K:
		return 24
	}
	return 16
}
