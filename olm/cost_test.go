package olm_test

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onearchive/ppmd"
	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/olm"
)

// listed opens data and lists it, returning the number of items.
func listed(t *testing.T, a *olm.Archive) int {
	t.Helper()
	n := 0
	for _, err := range a.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	return n
}

// Entries that each expand far add up, however small each one is in the file.
func TestExpansionOfAllEntries(t *testing.T) {
	big := emails(email("s", "<OPFMessageCopyBody>"+strings.Repeat("a", 31<<20)+"</OPFMessageCopyBody>"))
	small := archive(t, file{inbox + "a.xml", big})
	r, err := zip.OpenBytes(small)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for e := range r.Entries() {
		raw, err := e.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		packed, err := io.ReadAll(raw)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 6 {
			out, err := w.CreateRaw(&zip.Header{Name: fmt.Sprintf("%s%d.xml", inbox, i), Method: e.Method,
				CRC32: e.CRC32, Size: e.Size, CompressedSize: e.CompressedSize})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := out.Write(packed); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	a := open(t, buf.Bytes())
	if n := listed(t, a); n != 4 {
		t.Errorf("listed %d of 6 entries of 31 MiB, want the 4 within 128 MiB", n)
	}
	if !slices.Contains(codes(a.Defects()), olm.DefectArchiveLimit) {
		t.Error("no limit defect")
	}
}

func TestRecordsOfAFile(t *testing.T) {
	a := open(t, archive(t, file{inbox + "a.xml", emails(strings.Repeat("<email/>", 200_000))}))
	if n := listed(t, a); n >= 10_000 {
		t.Errorf("listed %d records of a file of a few hundred bytes", n)
	}
	if !slices.Contains(codes(a.Defects()), olm.DefectArchiveLimit) {
		t.Error("no limit defect")
	}
	b := open(t, archive(t, file{inbox + "a.xml", emails(strings.Repeat("<email/>", 200_000))}),
		olm.WithLimits(olm.Limits{MaxRecords: -1}))
	if n := listed(t, b); n != 200_000 {
		t.Errorf("listed %d records without the limit", n)
	}
}

// A PPMd entry states how much memory its model takes; one that asks for more
// than the limit is not decoded.
func TestDecoderMemory(t *testing.T) {
	data := []byte(emails(email("s")))
	packed, err := ppmd.Compress(nil, data, ppmd.Params{Variant: ppmd.VariantI, Order: 8, Memory: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	head, err := ppmd.Params{Variant: ppmd.VariantI, Order: 8, Memory: 256 << 20}.AppendZipHeader(nil)
	if err != nil {
		t.Fatal(err)
	}
	packed = append(head, packed...)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	out, err := w.CreateRaw(&zip.Header{Name: inbox + "a.xml", Method: zip.PPMd,
		CRC32: crc32.ChecksumIEEE(data), Size: int64(len(data)), CompressedSize: int64(len(packed))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write(packed); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	a := open(t, buf.Bytes())
	if n := listed(t, a); n != 0 {
		t.Errorf("listed %d records of an entry that asks for 256 MiB", n)
	}
	if !slices.Contains(codes(a.Defects()), olm.DefectArchiveLimit) {
		t.Error("no limit defect")
	}
	if n := listed(t, open(t, buf.Bytes(), olm.WithLimits(olm.Limits{MaxDecoderBytes: 256 << 20}))); n != 1 {
		t.Errorf("listed %d records with the memory allowed", n)
	}
}
