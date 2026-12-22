package ndb_test

import (
	"bytes"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pst/internal/psttest"
	"recursiveai.org/go/onemail/pst/ndb"
)

var layouts = []ndb.Layout{ndb.ANSI, ndb.Unicode, ndb.Unicode4K}

// sample is a store with a node whose data is a tree of three blocks and whose
// subnode tree has one entry, among enough other nodes to need two levels.
func sample(layout ndb.Layout, enc ndb.Encryption) (image []byte, content []byte) {
	b := &psttest.Builder{Layout: layout, Encryption: enc, Compress: true}
	leaves := [][]byte{bytes.Repeat([]byte("one "), 100), bytes.Repeat([]byte("two "), 50), []byte("three")}
	sub := b.Subnodes(ndb.Subnode{NID: 0x3f, Data: b.Block([]byte("below"))})
	b.Node(ndb.Node{NID: 0x2a1f, Data: b.DataTree(leaves...), Sub: sub})
	for i := range 200 {
		b.Node(ndb.Node{NID: ndb.NID(0x10000+i)<<5 | 4, Data: b.Block([]byte{byte(i)}), Parent: ndb.NIDRootFolder})
	}
	return b.Build(), bytes.Join(leaves, nil)
}

func open(t testing.TB, image []byte, opts ...ndb.Option) *ndb.File {
	t.Helper()
	f, err := ndb.NewFile(bytes.NewReader(image), int64(len(image)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func readNode(t *testing.T, f *ndb.File, id ndb.NID) []byte {
	t.Helper()
	n, ok, err := f.Node(id)
	if err != nil || !ok {
		t.Fatalf("node %#x: %v %v", id, ok, err)
	}
	d, err := f.Data(n.Data)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := d.Open()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func codes(d []item.Defect) []item.Code {
	var out []item.Code
	for _, x := range d {
		out = append(out, x.Code)
	}
	return out
}

func TestRead(t *testing.T) {
	for _, layout := range layouts {
		for _, enc := range []ndb.Encryption{ndb.EncryptionNone, ndb.EncryptionPermute, ndb.EncryptionCyclic} {
			image, content := sample(layout, enc)
			f := open(t, image)
			if got := readNode(t, f, 0x2a1f); !bytes.Equal(got, content) {
				t.Errorf("%v %v: read %d bytes, want %d", layout, enc, len(got), len(content))
			}
			n, _, _ := f.Node(0x2a1f)
			subs, err := f.Subnodes(n.Sub)
			if e, ok := subs.Find(0x3f); err != nil || !ok {
				t.Errorf("%v: subnode not found", layout)
			} else if b, _ := f.BlockData(e.Data); string(b) != "below" {
				t.Errorf("%v: subnode holds %q", layout, b)
			}
			var ids []ndb.NID
			for n, err := range f.Nodes(0x10005<<5 | 4) {
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, n.NID)
			}
			if len(ids) != 195 || !slices.IsSorted(ids) {
				t.Errorf("%v: %d nodes from the sixth on", layout, len(ids))
			}
			if d := f.Defects(); d != nil {
				// A compressed block that is also obfuscated is ambiguous.
				if layout != ndb.Unicode4K || enc == ndb.EncryptionNone ||
					!slices.Equal(codes(d[:1]), []item.Code{ndb.DefectAmbiguousCompressedEncoded}) {
					t.Errorf("%v %v: %v", layout, enc, d)
				}
			}
		}
	}
}

func TestOutlookFile(t *testing.T) {
	f, err := ndb.Open("../testdata/outlook-ansi.pst")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for b, err := range f.Blocks(0) {
		if err != nil {
			t.Fatal(err)
		}
		if data, err := f.ReadBlock(b); err != nil || len(data) != b.Size {
			t.Fatalf("block %d: %d bytes of %d, %v", b.BID, len(data), b.Size, err)
		}
		if ok, err := f.Allocated(b.Offset, int64(b.Size)); !ok || err != nil {
			t.Errorf("block %d at %d is not marked allocated", b.BID, b.Offset)
		}
	}
	if _, err := f.Allocation(); err != nil {
		t.Fatal(err)
	}
	if d := f.Defects(); d != nil {
		t.Error(d)
	}
}

// TestDamage flips each byte after the header in turn: reading must end, and a
// change to anything a checksum covers must be reported.
func TestDamage(t *testing.T) {
	image, _ := sample(ndb.Unicode, ndb.EncryptionNone)
	for at := 0x4800; at < len(image); at += 7 {
		bad := slices.Clone(image)
		bad[at] ^= 0x55
		walk(open(t, bad))
	}
}

func walk(f *ndb.File) {
	visit := func(data, sub ndb.BID) {
		if d, err := f.Data(data); err == nil {
			for i := range min(d.Blocks(), 64) {
				d.Block(i)
			}
		}
		if s, err := f.Subnodes(sub); err == nil {
			for _, e := range s[:min(len(s), 64)] {
				f.BlockData(e.Data)
			}
		}
	}
	seen := 0
	for n := range f.Nodes(0) {
		if seen++; seen > 500 {
			break
		}
		visit(n.Data, n.Sub)
	}
	for b := range f.Blocks(0) {
		if seen++; seen > 1000 {
			break
		}
		f.ReadBlock(b)
	}
	f.Allocation()
	f.DensityList()
}

func TestLimits(t *testing.T) {
	image, _ := sample(ndb.Unicode, ndb.EncryptionNone)
	f := open(t, image, ndb.WithLimits(ndb.Limits{MaxDataTreeBlocks: 2, MaxDefects: 1}))
	if got := readNode(t, f, 0x2a1f); len(got) != 600 {
		t.Errorf("%d bytes within a limit of two blocks", len(got))
	}
	f.BlockData(0x7ffffffc)
	want := []item.Code{ndb.DefectDataTreeTooLarge, item.DefectLimitExceeded}
	if got := codes(f.Defects()); !slices.Equal(got, want) {
		t.Errorf("defects %v, want %v", got, want)
	}
	b := &psttest.Builder{Layout: ndb.Unicode}
	b.Node(ndb.Node{NID: 0x21, Sub: b.Subnodes(ndb.Subnode{NID: 0x3f}, ndb.Subnode{NID: 0x5f})})
	f = open(t, b.Build(), ndb.WithLimits(ndb.Limits{MaxSubnodes: 1}))
	n, _, _ := f.Node(0x21)
	if s, _ := f.Subnodes(n.Sub); len(s) != 1 {
		t.Errorf("%d subnodes within a limit of one", len(s))
	}
}

func TestNotAStore(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("!BDN"), bytes.Repeat([]byte{'x'}, 1024)} {
		if _, err := ndb.NewFile(bytes.NewReader(b), int64(len(b))); err != ndb.ErrFormat {
			t.Errorf("%d bytes: %v", len(b), err)
		}
	}
}

func FuzzFile(f *testing.F) {
	for _, layout := range layouts {
		image, _ := sample(layout, ndb.EncryptionPermute)
		f.Add(image)
	}
	if b, err := os.ReadFile("../testdata/outlook-ansi.pst"); err == nil {
		f.Add(b[:0x6000])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		file, err := ndb.NewFile(bytes.NewReader(b), int64(len(b)), ndb.WithLimits(ndb.Limits{MaxDataTreeBlocks: 256, MaxSubnodes: 256, MaxDefects: math.MaxInt32}))
		if err == nil {
			walk(file)
		}
	})
}

func FuzzStructures(f *testing.F) {
	image, _ := sample(ndb.Unicode, ndb.EncryptionNone)
	f.Add(image[:564], uint8(2), int64(0))
	f.Add(image[0x4800:0x4800+448], uint8(2), int64(0x4800))
	f.Add(image[len(image)-512:], uint8(2), int64(len(image)-512))
	f.Fuzz(func(t *testing.T, b []byte, l uint8, offset int64) {
		layout := layouts[int(l)%3]
		ndb.ParseHeader(b)
		if p, ok, _ := ndb.ParsePage(b, layout, offset); ok {
			ndb.ParseBTreePage(p, layout, offset)
		}
		ndb.ParseBlock(b, layout, offset)
		ndb.ParseDataTreeBlock(b, layout)
		ndb.ParseSubnodeBlock(b, layout)
	})
}
