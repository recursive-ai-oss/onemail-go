package dbx_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/item"
)

// free does what deleting a message does to its n segments from first: each
// goes to the front of the list of freed segments, losing its length and the
// first four bytes of its text.
func free(data []byte, first uint32, n int) {
	for i := range n {
		at := first + uint32(i)*segSize
		put := func(off, v uint32) { binary.LittleEndian.PutUint32(data[off:], v) }
		put(at+4, 0x1fc)
		put(at+8, 0x210)
		put(at+16, binary.LittleEndian.Uint32(data[0x48:]))
		put(0x48, at)
	}
}

// deletedFile holds one live message and one deleted one of three segments.
func deletedFile() (data []byte, first uint32, text string) {
	d := newBuilder("messages")
	live := d.record(0, 1, 4, d.chain(mail("Kept", 0)))
	text = mail("Gone", 1300)
	first = d.chain(text)
	data = d.index(live)
	free(data, first, 3)
	return data, first, text
}

func recovered(t testing.TB, f *dbx.File, opts ...dbx.RecoveryOption) []*dbx.Recovered {
	t.Helper()
	var out []*dbx.Recovered
	for r, err := range f.Recover(opts...) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func raw(t testing.TB, r *dbx.Recovered) string {
	t.Helper()
	b, err := r.Raw()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRecoverDeleted(t *testing.T) {
	data, first, text := deletedFile()
	before := bytes.Clone(data)
	got := recovered(t, open(t, data))
	if len(got) != 1 {
		t.Fatalf("%d messages", len(got))
	}
	r := got[0]
	want := text[4:0x200] + text[0x204:0x400] + text[0x404:]
	if r.Status != item.RecoveredFreeSpace || raw(t, r) != want || len(r.Segments) != 3 || r.Segments[0] != int64(first) {
		t.Errorf("%s %v %q", r.Status, r.Segments, raw(t, r))
	}
	if len(r.Lost) != 3 || r.Lost[0] != (item.Range{Offset: int64(first) + 16, Length: 4}) {
		t.Errorf("lost %v", r.Lost)
	}
	if c := codes(r.Defects); c != "leading-bytes-overwritten last-segment-length-unknown" {
		t.Errorf("defects %q", c)
	}
	m, err := r.Item()
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Provenance(); p.Recovery != r.Recovery || p.Format != item.FormatDBX {
		t.Errorf("provenance %+v", p)
	}
	if !bytes.Equal(data, before) {
		t.Error("the source was written to")
	}
}

// Whatever lies over a freed segment is not the deleted message's: its text
// ends there and it says so.
func TestRecoverOverwritten(t *testing.T) {
	data, first, text := deletedFile()
	// A newer segment, in use, halfway into the second.
	at := first + segSize + 0x100
	for i, v := range []uint32{at, 0x200, 3, 0} {
		binary.LittleEndian.PutUint32(data[at+uint32(4*i):], v)
	}
	copy(data[at+16:], "new")
	got := recovered(t, open(t, data))
	if len(got) != 2 {
		t.Fatalf("%d messages", len(got))
	}
	r := got[0]
	if r.Status != item.RecoveredPartial || !slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == dbx.DefectSegmentOverwritten }) {
		t.Error(r.Status, codes(r.Defects))
	}
	if want := text[4:0x200] + text[0x204:0x2f0]; raw(t, r)[:len(want)] != want || r.SegmentRanges[1].Offset+r.SegmentRanges[1].Length != int64(at) {
		t.Error(r.SegmentRanges)
	}
	if raw(t, got[1]) != "new" {
		t.Errorf("%q", raw(t, got[1]))
	}
}

func TestRecoverTruncatedAndLimits(t *testing.T) {
	data, first, _ := deletedFile()
	// The index was written before the deleted text was cut off.
	d := newBuilder("messages")
	cut := d.chain(mail("Cut", 1300))
	short := d.finish(0, 0)[:cut+segSize+100]
	free(short, cut, 2)
	got := recovered(t, open(t, short))
	if len(got) != 1 || got[0].Status != item.RecoveredPartial || got[0].SegmentRanges[1].Offset+got[0].SegmentRanges[1].Length > int64(len(short)) {
		t.Errorf("%+v", got)
	}
	raw(t, got[0])

	for _, tc := range []struct {
		limits dbx.Limits
		size   int64
	}{{dbx.Limits{MaxMessageBytes: 600}, 600}, {dbx.Limits{MaxSegments: 1}, 0x1fc}} {
		f := open(t, data, dbx.WithLimits(tc.limits))
		got := recovered(t, f)
		var size int64
		if len(got) == 1 {
			size, _ = got[0].Size()
		}
		if len(got) != 1 || got[0].Segments[0] != int64(first) || size != tc.size {
			t.Errorf("%+v: %d messages, %d bytes", tc.limits, len(got), size)
		}
		if !slices.ContainsFunc(append(f.Defects(), got[0].Defects...), func(d item.Defect) bool { return d.Code == dbx.DefectRecoveryLimit }) {
			t.Errorf("%+v not reported", tc.limits)
		}
	}
}

func TestRecoverFolder(t *testing.T) {
	store := sampleStore()
	data, _, _ := deletedFile()
	store["Inbox.dbx"].Data = data
	s, err := dbx.NewStore(store)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, folder := range s.Folders() {
		for r, err := range folder.Recover() {
			if err != nil {
				t.Fatal(err)
			}
			n++
			if !slices.Equal(r.Folder, []string{"Inbox"}) || raw(t, r) == "" {
				t.Error(r.Folder)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d messages", n)
	}
}

func FuzzRecover(f *testing.F) {
	data, _, _ := deletedFile()
	f.Add(data)
	f.Add(messagesFile(mail("a", 1200)))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		var total int64
		for r, err := range file.Recover(dbx.WithDuplicates()) {
			if err != nil {
				t.Fatal(err)
			}
			b, err := r.Raw()
			if err != nil {
				t.Fatal(err)
			}
			total += int64(len(b))
		}
		// Segments do not overlap, so neither does what is recovered.
		if total > int64(len(data)) {
			t.Fatalf("%d bytes recovered from %d", total, len(data))
		}
	})
}

func ExampleFile_Recover() {
	data, _, _ := deletedFile()
	file, err := dbx.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		log.Fatal(err)
	}
	for r, err := range file.Recover() {
		if err != nil {
			log.Fatal(err)
		}
		text, err := r.Raw()
		if err != nil {
			log.Fatal(err)
		}
		// The first four bytes of each segment are gone.
		fmt.Println(r.Status, len(text))
		fmt.Printf("%q\n", text[:24])
	}
	// Output:
	// free-space 1288
	// ": alice@example.com\r\nSub"
}

// A limit on what is read of a message must not make the rest of a live one
// look lost.
func TestRecoverLeavesLiveTextAlone(t *testing.T) {
	file := open(t, messagesFile(mail("Long", 1300)), dbx.WithLimits(dbx.Limits{MaxMessageBytes: 100}))
	if got := recovered(t, file, dbx.WithDuplicates()); len(got) != 0 {
		t.Errorf("recovered %d messages from a live one: %q", len(got), raw(t, got[0]))
	}
}
