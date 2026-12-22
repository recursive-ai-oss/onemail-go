package pst_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// What Outlook's repair tool asks of a new store beyond what a reader needs.
func TestBuildForOutlookRepairTool(t *testing.T) {
	out := &recorded{}
	b, err := pst.NewBuilder(out)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := b.IPMSubtree().CreateFolder("Inbox", "")
	if err != nil {
		t.Fatal(err)
	}
	m := mapi.NewMessage()
	m.AddRecipient(mapi.NewRecipient(mapi.String(mapi.PidTagDisplayName, "Bo Example")))
	m.AddAttachment(mapi.NewAttachment(mapi.Binary(mapi.PidTagAttachDataBinary, []byte("data"))))
	id, err := folder.AddMessage(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	f, err := ndb.NewFile(bytes.NewReader(out.data), int64(len(out.data)))
	if err != nil {
		t.Fatal(err)
	}

	// The search activity list (node 0x201) names the spam search folder.
	sal, ok, err := f.Node(0x201)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	list, err := f.BlockData(sal.Data)
	if err != nil || len(list) != 4 || le.Uint32(list) != 0x2223 {
		t.Fatalf("search activity list %x, %v", list, err)
	}

	message, ok, err := f.Node(id)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	subs, err := f.Subnodes(message.Sub)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subs {
		heap, err := ltp.OpenHeap(f, s.Data, s.Sub)
		if err != nil {
			continue
		}
		switch {
		case s.NID == 0x692:
			table, err := heap.TableContext()
			if err != nil {
				t.Fatal(err)
			}
			row, ok, err := table.Row(0)
			if err != nil || !ok || row.ID() == 0 {
				t.Errorf("recipient row %d, %v %v", row.ID(), ok, err)
			}
		case s.NID.Type() == ndb.NIDTypeAttachment:
			props, err := heap.PropertyContext()
			if err != nil {
				t.Fatal(err)
			}
			var stored uint32
			total := 0
			for p, err := range props.Properties() {
				if err != nil {
					t.Fatal(err)
				}
				value, err := p.Value.Bytes()
				if err != nil {
					t.Fatal(err)
				}
				total += len(value)
				if p.ID == 0x0e20 {
					stored = le.Uint32(value)
				}
			}
			if int(stored) != total {
				t.Errorf("attachment size %d, its values hold %d bytes", stored, total)
			}
		}
	}
}
