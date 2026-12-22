package pst_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// This test models a power cut. Everything up to some flush is on the disk; of
// what was written after it, any part may be there, in any order, and a write
// may be torn between its 512-byte sectors. The 564-byte header alone is taken
// to be written whole or not at all, which is what [ndb.Editor] assumes.

// contents digests every node with all its bytes, read through the node
// database, and returns the defects of reading them.
func contents(data []byte) (string, []string, error) {
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, err
	}
	h := sha256.New()
	read := func(id ndb.BID) error {
		if id == 0 {
			h.Write([]byte{0})
			return nil
		}
		d, err := f.Data(id)
		if err != nil {
			return err
		}
		r, err := d.Open()
		if err != nil {
			return err
		}
		n, err := io.Copy(h, r)
		if err == nil && n != d.Len() {
			err = fmt.Errorf("block %#x: %d of %d bytes", uint64(id), n, d.Len())
		}
		return err
	}
	for n, err := range f.Nodes(0) {
		if err != nil {
			return "", nil, err
		}
		fmt.Fprintf(h, "n%x p%x;", n.NID, n.Parent)
		if err := read(n.Data); err != nil {
			return "", nil, err
		}
		subs := []ndb.BID{n.Sub}
		for i := 0; i < len(subs) && i < 10_000; i++ {
			if subs[i] == 0 {
				continue
			}
			under, err := f.Subnodes(subs[i])
			if err != nil {
				return "", nil, err
			}
			for _, s := range under {
				fmt.Fprintf(h, "s%x;", s.NID)
				if err := read(s.Data); err != nil {
					return "", nil, err
				}
				subs = append(subs, s.Sub)
			}
		}
	}
	var defects []string
	for _, d := range f.Defects() {
		if d.Code != ndb.DefectAMapFlagInvalid && d.Code != ndb.DefectFileSizeMismatch {
			defects = append(defects, string(d.Code))
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), defects, nil
}

// mapsHold checks that a header that calls its allocation maps valid is right:
// every page and block is marked allocated and the free total agrees.
func mapsHold(data []byte) error {
	le := binary.LittleEndian
	if data[248] != 2 {
		return nil
	}
	f, err := ndb.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	const first, span = 0x4400, 496 * 8 * 64
	eof := int64(le.Uint64(data[184:]))
	if eof > int64(len(data)) {
		return fmt.Errorf("ibFileEof %d past the end at %d", eof, len(data))
	}
	marked := func(at int64, n int) bool {
		for o := at; o < at+int64(n); o += 64 {
			base := first + (o-first)/span*span
			if s := (o - base) / 64; data[base+s/8]&(0x80>>(s%8)) == 0 {
				return false
			}
		}
		return true
	}
	free := uint64(0)
	for at := int64(first); at < eof; at += span {
		for _, b := range data[at : at+496] {
			for i := range 8 {
				if b&(1<<i) == 0 {
					free += 64
				}
			}
		}
	}
	if want := le.Uint64(data[200:]); free != want {
		return fmt.Errorf("cbAMapFree %d, the maps say %d", want, free)
	}
	for b, err := range f.Blocks(0) {
		if err != nil {
			return err
		}
		if !marked(b.Offset, ndb.Unicode.BlockExtent(b.Size)) {
			return fmt.Errorf("block %#x is not marked", uint64(b.BID))
		}
	}
	pages := []int64{int64(le.Uint64(data[224:])), int64(le.Uint64(data[240:]))}
	for i := 0; i < len(pages); i++ {
		at := pages[i]
		if !marked(at, 512) {
			return fmt.Errorf("page at %d is not marked", at)
		}
		if p := data[at : at+512]; p[491] > 0 {
			for j := range int(p[488]) {
				pages = append(pages, int64(le.Uint64(p[j*24+16:])))
			}
		}
	}
	return nil
}

// powerCut makes one state a cut could leave, and says after how many events.
func powerCut(start []byte, log []event, r *rand.Rand) ([]byte, int) {
	cut := r.IntN(len(log) + 1)
	flushed := cut
	for flushed > 0 && !log[flushed-1].sync {
		flushed--
	}
	f := &recorded{data: bytes.Clone(start)}
	for _, e := range log[:flushed] {
		apply(f, e)
	}
	pending := slices.Clone(log[flushed:cut])
	mode := r.IntN(4) // in order; reordered and dropped; also torn
	if mode != 0 {
		r.Shuffle(len(pending), func(i, j int) { pending[i], pending[j] = pending[j], pending[i] })
	}
	keep := r.Float64()
	for _, e := range pending {
		switch {
		case mode != 0 && r.Float64() >= keep:
		case e.p == nil || e.at == 0 || mode < 2 || r.IntN(3) != 0:
			apply(f, e)
		default:
			for s := 0; s < len(e.p); s += 512 {
				if r.IntN(2) == 0 {
					apply(f, event{at: e.at + int64(s), p: e.p[s:min(s+512, len(e.p))]})
				}
			}
		}
	}
	return f.data, cut
}

// window is where in the log one commit lies, and the states around it.
type window struct {
	from, to  int
	old, next string
}

func allowed(ws []window, cut int) []string {
	last := ws[0].old
	for _, w := range ws {
		if cut <= w.from {
			return []string{last}
		}
		if cut < w.to {
			return []string{w.old, w.next}
		}
		last = w.next
	}
	return []string{last}
}

// randomMessage has a body of one of several sizes, so that blocks, data trees
// and subnodes are all allocated and freed.
func randomMessage(r *rand.Rand) *mapi.Message {
	b := long([]int{10, 500, 4000, 9000, 30000}[r.IntN(5)], byte(r.Uint32()))
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.ID(0x001a), "IPM.Note"), mapi.Binary(mapi.ID(0x1013), b))
	if r.IntN(2) == 0 {
		m.AddAttachment(mapi.NewAttachment(mapi.Binary(mapi.ID(0x3701), b)))
	}
	return m
}

// session makes random changes, committing several times.
func session(t *testing.T, start []byte, r *rand.Rand, commits int, opts ...pst.EditOption) (*disk, []window) {
	t.Helper()
	d := &disk{recorded: recorded{data: bytes.Clone(start)}}
	e, err := pst.NewEditor(d, int64(len(start)), opts...)
	must(t, err)
	defer e.Close()
	last, _, err := contents(start)
	must(t, err)
	var ws []window
	for range commits {
		inbox, archive := folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
		for range 1 + r.IntN(8) {
			ids := messages(t, e, inbox)
			op := r.IntN(8)
			if len(ids) == 0 {
				op = 0
			}
			switch op {
			case 0, 1:
				_, err = e.AddMessage(inbox, randomMessage(r))
			case 2:
				err = e.DeleteMessage(ids[r.IntN(len(ids))])
			case 3:
				err = e.MoveMessage(ids[r.IntN(len(ids))], archive)
			case 4:
				err = e.ReplaceMessage(ids[r.IntN(len(ids))], randomMessage(r))
			case 5:
				_, err = e.CreateFolder(archive, "made", "")
			case 6:
				err = e.SetProperties(ids[r.IntN(len(ids))], mapi.String(mapi.ID(0x0037), "changed"))
			case 7:
				err = e.Rollback()
				inbox, archive = folderByName(t, e, "Inbox"), folderByName(t, e, "Archive")
			}
			must(t, err)
		}
		from := len(d.log)
		must(t, e.Commit())
		next, defects, err := contents(d.data)
		must(t, err)
		if len(defects) > 0 {
			t.Fatal("after a commit:", defects)
		}
		must(t, mapsHold(d.data))
		ws = append(ws, window{from, len(d.log), last, next})
		last = next
	}
	return d, ws
}

func TestEditPowerCut(t *testing.T) {
	seeds, states := 6, 400
	if testing.Short() {
		seeds, states = 2, 150
	}
	check := func(start []byte, d *disk, ws []window, r *rand.Rand, what string) []byte {
		data, cut := powerCut(start, d.log, r)
		got, defects, err := contents(data)
		if err == nil && !slices.Contains(allowed(ws, cut), got) {
			err = fmt.Errorf("neither the old state nor the new")
		}
		if err == nil && len(defects) > 0 {
			err = fmt.Errorf("defects %v", defects)
		}
		if err == nil {
			err = mapsHold(data)
		}
		if err != nil {
			t.Fatalf("%s, cut at %d: %v", what, cut, err)
		}
		return data
	}
	rebuild := pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskAllocationMaps))
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(seed), 77))
		var opts []pst.EditOption
		if seed%3 == 1 {
			opts = append(opts, pst.WithEditorOptions(ndb.KeepFreedData()))
		}
		start := editable(t)
		d, ws := session(t, start, r, 5, opts...)
		for i := range states {
			data := check(start, d, ws, r, fmt.Sprintf("seed %d", seed))
			// Go on from the state left, and cut the power again.
			if i%50 == 0 {
				d2, ws2 := session(t, data, r, 2, rebuild)
				for range 20 {
					check(data, d2, ws2, r, fmt.Sprintf("seed %d, state %d, second", seed, i))
				}
			}
		}
	}
}
