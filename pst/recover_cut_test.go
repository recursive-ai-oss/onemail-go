package pst_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Every block that a truncated file still holds whole is found, up to the last.
func TestRecoverTruncated(t *testing.T) {
	data := built(t, 20000)
	var blocks []ndb.Found
	for f, err := range ndb.Scan(bytes.NewReader(data), int64(len(data)), ndb.Unicode) {
		if err != nil {
			t.Fatal(err)
		}
		if f.Kind == ndb.FoundBlock {
			blocks = append(blocks, f)
		}
	}
	// The file ends where a block does, a little after it, or inside the next.
	for i := len(blocks) / 2; i < len(blocks); i++ {
		for _, past := range []int{0, 1, 64, 100, 512} {
			size := min(int(blocks[i].Offset)+blocks[i].Size+past, len(data))
			r, _ := recoverAll(t, data[:size], pst.WithForensic())
			db, err := r.Database()
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range blocks[:i+1] {
				b, ok, err := db.Block(f.BID)
				if err == nil && ok {
					_, err = db.ReadBlock(b)
				}
				if err != nil || !ok {
					t.Fatalf("cut at %d: block %#x at %d: %v %v", size, f.BID, f.Offset, ok, err)
				}
			}
		}
	}
}

// An item of which a limit left something out is not called live.
func TestRecoverCutByLimitIsPartial(t *testing.T) {
	data := built(t, 20000)
	for name, l := range map[string]pst.Limits{
		"value":       {Structure: ltp.Limits{MaxValueBytes: 4000}},
		"recipients":  {MaxRecipients: 1},
		"attachments": {MaxAttachments: 1},
		"expanded":    {MaxExpandedBytes: 30000},
		"embedding":   {MaxEmbeddedMessages: -1, MaxEmbeddingDepth: 1, MaxProperties: 8},
	} {
		_, items := recoverAll(t, data, pst.WithReadOptions(pst.WithLimits(l)))
		if len(items) == 0 {
			t.Errorf("%s: no items", name)
		}
		for _, it := range items {
			if it.Status != item.RecoveredPartial {
				t.Errorf("%s: %s %v", name, it.Status, it.Defects)
			}
		}
	}
}

// What survives of an attachment with a lost block is given, and is marked.
func TestRecoverCutAttachment(t *testing.T) {
	data := built(t, 60000)
	want := long(69000, 5)
	at := bytes.Index(data, want[30000:30200])
	if at < 0 {
		t.Fatal("attachment bytes not found")
	}
	for name, damaged := range map[string][]byte{
		"overwritten": func() []byte {
			out := bytes.Clone(data)
			clear(out[at : at+200])
			return out
		}(),
	} {
		_, items := recoverAll(t, damaged)
		found := false
		for _, it := range items {
			list, err := it.Message.AttachmentTable()
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range list {
				p, ok := a.Props.Get(mapi.ID(0x3701))
				if !ok || !pst.Incomplete(p) {
					continue
				}
				rc, err := p.Value(0).Open()
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(rc)
				rc.Close()
				if len(got) < 8000 || len(got) >= len(want) || !bytes.HasPrefix(want, got[:8000]) {
					t.Errorf("%s: %d bytes, %v", name, len(got), err)
				}
				if it.Status != item.RecoveredPartial {
					t.Errorf("%s: %s", name, it.Status)
				}
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no cut attachment in %d items", name, len(items))
		}
	}
}

// A value whose tree states more bytes than its blocks hold is not whole.
func TestRecoverShortTreeIsPartial(t *testing.T) {
	data := built(t, 60000)
	le := binary.LittleEndian
	patched := 0
	for f, err := range ndb.Scan(bytes.NewReader(data), int64(len(data)), ndb.Unicode) {
		if err != nil {
			t.Fatal(err)
		}
		// An XBLOCK and its total (MS-PST section 2.2.2.8.3.2.1).
		b := data[f.Offset : f.Offset+int64(f.DataSize)]
		if f.Kind != ndb.FoundBlock || !f.BID.IsInternal() || b[0] != 1 || b[1] != 1 || le.Uint32(b[4:]) != 69000 {
			continue
		}
		le.PutUint32(b[4:], 70000)
		// The checksum is in the trailer, the block's last 16 bytes.
		trailer := data[f.Offset+int64(f.Size)-16:]
		le.PutUint32(trailer[4:], ndb.CRC(0, b))
		patched++
	}
	if patched != 3 {
		t.Fatalf("%d trees patched", patched)
	}
	_, items := recoverAll(t, data)
	for _, it := range items {
		if it.Status != item.RecoveredPartial || len(it.Missing) == 0 {
			t.Errorf("%s %v", it.Status, it.Missing)
		}
	}
	if len(items) != 3 {
		t.Errorf("%d items", len(items))
	}
}
