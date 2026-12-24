package pst_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

func TestRecipientsLost(t *testing.T) {
	const recipientTable ndb.NID = 0x692
	many := crowd("many", 600)
	data, ids := storeOf(t, many)
	id := ids[0]
	// subnodes rewrites the subnodes of a node or of a subnode.
	subnodes := func(db *ndb.Editor, sub ndb.BID, change func([]ndb.Subnode) []ndb.Subnode) ndb.BID {
		list, err := db.File().Subnodes(sub)
		must(t, err)
		kept := change(slices.Clone(list))
		// What the old list holds goes with it unless it is held again.
		for _, s := range kept {
			for _, b := range []ndb.BID{s.Data, s.Sub} {
				if b != 0 {
					if _, ok, err := db.File().Block(b); err == nil && ok {
						_ = db.AddRef(b)
					}
				}
			}
		}
		out, err := db.Blocks().Subnodes(kept)
		must(t, err)
		return out
	}
	changed := func(change func(db *ndb.Editor, table *ndb.Subnode) (keep bool)) []byte {
		return damage(t, data, func(db *ndb.Editor) {
			n, ok, err := db.Node(id)
			must(t, err)
			if !ok {
				t.Fatal("no message")
			}
			n.Sub = subnodes(db, n.Sub, func(list []ndb.Subnode) []ndb.Subnode {
				i := slices.IndexFunc(list, func(s ndb.Subnode) bool { return s.NID == recipientTable })
				if i < 0 {
					t.Fatal("no recipient table")
				}
				if !change(db, &list[i]) {
					return slices.Delete(list, i, i+1)
				}
				return list
			})
			must(t, db.SetNode(n))
		})
	}
	matrixCut := changed(func(db *ndb.Editor, table *ndb.Subnode) bool {
		table.Sub = subnodes(db, table.Sub, func(list []ndb.Subnode) []ndb.Subnode {
			// The largest subnode of the table is its row matrix.
			largest, size := -1, int64(0)
			for i, s := range list {
				d, err := db.File().Data(s.Data)
				must(t, err)
				n, err := d.Size()
				must(t, err)
				if n > size {
					largest, size = i, n
				}
			}
			if largest < 0 {
				t.Fatal("no row matrix")
			}
			d, err := db.File().Data(list[largest].Data)
			must(t, err)
			first, err := d.Block(0)
			must(t, err)
			if d.Blocks() < 2 {
				t.Fatal("the matrix is one block")
			}
			info, err := db.Blocks().Data(bytes.Clone(first))
			must(t, err)
			list[largest].Data = info.Root
			return list
		})
		return true
	})
	for name, c := range map[string]struct {
		data []byte
		opts []pst.Option
		lost bool
	}{
		"whole":            {data: data},
		"no table":         {data: changed(func(*ndb.Editor, *ndb.Subnode) bool { return false }), lost: true},
		"rows cut":         {data: matrixCut, lost: true},
		"recipient limit":  {data: data, opts: []pst.Option{pst.WithLimits(pst.Limits{MaxRecipients: 10})}, lost: true},
		"walk byte limit":  {data: data, opts: []pst.Option{pst.WithLimits(pst.Limits{MaxWalkBytes: 20_000})}, lost: true},
		"walk count limit": {data: data, opts: []pst.Option{pst.WithLimits(pst.Limits{MaxWalkObjects: 30})}, lost: true},
	} {
		m, ok, err := open(t, c.data, c.opts...).Message(id)
		must(t, err)
		if !ok {
			t.Fatal(name, "no message")
		}
		lost := m.RecipientsIncomplete()
		list, _ := m.RecipientTable()
		said := slices.ContainsFunc(m.Defects(), func(d item.Defect) bool { return d.Code == mapi.DefectRecipientsIncomplete })
		if lost != c.lost || said != c.lost || !c.lost && len(list) != 600 || c.lost && len(list) >= 600 {
			t.Error(name, fmt.Sprintf("incomplete %v, said %v, %d recipients, %v", lost, said, len(list), m.Defects()))
		}
	}
}
