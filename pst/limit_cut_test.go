package pst_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
)

// crowd is a message with recipients, attachments of the sizes given and an
// attached message.
func crowd(subject string, recipients int, sizes ...int) *mapi.Message {
	m := attached(subject, sizes...)
	for i := range recipients {
		m.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.ID(0x0c15), 1), mapi.String(mapi.ID(0x3001), fmt.Sprint("r", i))))
	}
	return m
}

// whole describes what of a message is there.
func whole(t testing.TB, m *pst.Message) string {
	t.Helper()
	recipients, err := m.RecipientTable()
	must(t, err)
	attachments, err := m.AttachmentTable()
	must(t, err)
	out := fmt.Sprintf("%d recipients, attachments", len(recipients))
	for _, a := range attachments {
		n := int64(-1)
		if d := a.Data(); d != nil {
			n, err = d.Size()
			must(t, err)
		}
		if a.HasMessage() {
			inner, err := a.Message()
			must(t, err)
			if inner != nil {
				n = -2
			}
		}
		out += fmt.Sprintf(" %d/%v", n, a.Missing)
	}
	return out
}

// What earlier reads used of a store's budget never shortens the message an
// editor hands out, which may be written back over the stored one.
func TestEditorMessageNotShortened(t *testing.T) {
	for name, limits := range map[string]pst.Limits{
		"bytes":   {MaxWalkBytes: 100_000},
		"objects": {MaxWalkObjects: 60},
	} {
		data, ids := storeOf(t, crowd("a", 20, 40_000), crowd("b", 20, 40_000), crowd("c", 20, 40_000), crowd("d", 20, 40_000))
		e, d := edit(t, data, pst.WithStoreOptions(pst.WithLimits(limits)))
		const want = "20 recipients, attachments 40000/false"
		for _, id := range ids {
			m, err := e.Message(id)
			must(t, err)
			if got := whole(t, m); got != want || has(m.Defects(), pst.DefectLimitReached) {
				t.Errorf("%s: %s %v", name, got, m.Defects())
			}
			if err := e.ReplaceMessage(id, m.Message); err != nil {
				t.Error(name, err)
			}
		}
		must(t, e.Commit())
		for m, err := range open(t, d.data).Messages() {
			must(t, err)
			if got := whole(t, m); got != want {
				t.Errorf("%s, after: %s", name, got)
			}
		}
	}
}

// repeatAttachment lists the attachment of a message many times, all naming
// the same blocks.
func repeatAttachment(t *testing.T, data []byte, id ndb.NID, times int) []byte {
	return damage(t, data, func(db *ndb.Editor) {
		n, _, err := db.Node(id)
		must(t, err)
		list, err := db.File().Subnodes(n.Sub)
		must(t, err)
		var all ndb.Subnodes
		for _, s := range list {
			if s.NID.Type() != ndb.NIDTypeAttachment {
				all = append(all, s)
				continue
			}
			for i := range times {
				one := s
				one.NID += ndb.NID(i) << 5
				must(t, db.AddRef(one.Data))
				if one.Sub != 0 {
					must(t, db.AddRef(one.Sub))
				}
				all = append(all, one)
			}
		}
		raw := []byte{2, 0, byte(len(all)), byte(len(all) >> 8), 0, 0, 0, 0}
		for _, s := range all {
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.NID))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.Data))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(s.Sub))
		}
		n.Sub, err = db.Blocks().Block(raw)
		must(t, err)
		must(t, db.SetNode(n))
	})
}

// The limits of one message still bound what an editor reads of one, however
// often a store names the same blocks, and what they leave out is said.
func TestEditorMessageBounded(t *testing.T) {
	data, ids := storeOf(t, crowd("a", 0, 40_000))
	data = repeatAttachment(t, data, ids[0], 200)
	e, _ := edit(t, data, pst.WithEditorOptions(ndb.AllowRisks(ndb.RiskDamage)),
		pst.WithStoreOptions(pst.WithLimits(pst.Limits{MaxExpandedBytes: 200_000})))
	defer e.Close()
	m, err := e.Message(ids[0])
	must(t, err)
	list, err := m.AttachmentTable()
	must(t, err)
	var loaded int64
	for _, a := range list {
		if d := a.Data(); d != nil {
			n, err := d.Size()
			must(t, err)
			loaded += n
		} else if !a.Missing {
			t.Error("an attachment without its data is not Missing")
		}
	}
	if loaded > 200_000 || !has(m.Defects(), pst.DefectLimitReached) {
		t.Error(loaded, "bytes loaded;", m.Defects())
	}
	if err := e.ReplaceMessage(ids[0], m.Message); !errors.Is(err, pst.ErrLossy) {
		t.Error("replaced:", err)
	}
}

// A message read short of a limit says so itself, whatever the limit left out,
// and what of its content was cut is Missing.
func TestMessageSaysWhatWasCut(t *testing.T) {
	inner := crowd("inner", 0, 30_000)
	message := func() *mapi.Message {
		m := crowd("m", 5, 30_000, 30_000)
		a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 5))
		a.SetMessage(inner)
		m.AddAttachment(a)
		return m
	}
	data, _ := storeOf(t, message())
	const all = "5 recipients, attachments 30000/false 30000/false -2/false"
	if m := firstOf(t, open(t, data)); whole(t, m) != all || has(m.Defects(), pst.DefectLimitReached) {
		t.Fatal("whole:", whole(t, m), m.Defects())
	}
	for name, limits := range map[string]pst.Limits{
		"the heap itself":    {MaxWalkBytes: 1},
		"attachment data":    {MaxWalkBytes: 40_000},
		"one message":        {MaxExpandedBytes: 40_000},
		"recipients":         {MaxWalkObjects: 2},
		"recipients of one":  {MaxRecipients: 2},
		"attachments of one": {MaxAttachments: 1},
		"attached message":   {MaxEmbeddedMessages: -1, MaxWalkObjects: 8},
		"properties":         {MaxProperties: 1},
	} {
		m := firstOf(t, open(t, data, pst.WithLimits(limits)))
		got := whole(t, m)
		if got != all && !has(m.Defects(), pst.DefectLimitReached) {
			t.Error(name, got, m.Defects())
		}
		if bytes.Contains([]byte(got), []byte("-1/false")) {
			t.Error(name, "cut content that is not Missing:", got)
		}
	}
}

// The writers report an attachment whose content is not there, and nothing is
// replaced by one.
func TestWriteMissingAttachment(t *testing.T) {
	lost := func() *mapi.Message {
		m := crowd("lost", 0, 10)
		list, err := m.AttachmentTable()
		must(t, err)
		data, _ := list[0].Props.Get(mapi.PidTagAttachDataBinary)
		list[0].Props.Delete(data.Key())
		list[0].Missing = true
		return m
	}
	data, ids := storeOf(t, crowd("kept", 0, 10))
	e, _ := edit(t, data)
	defer e.Close()
	if err := e.ReplaceMessage(ids[0], lost()); !errors.Is(err, pst.ErrLossy) {
		t.Error("replaced:", err)
	}
	_, err := e.AddMessage(folderByName(t, e, "Inbox"), lost())
	must(t, err)
	if !has(e.Defects(), pst.DefectValueUnreadable) {
		t.Error("added without a word:", e.Defects())
	}
	var out recorded
	b, err := pst.NewBuilder(&out)
	must(t, err)
	defer b.Close()
	_, err = b.IPMSubtree().AddMessage(lost())
	must(t, err)
	if !has(b.Defects(), pst.DefectValueUnreadable) {
		t.Error("built without a word:", b.Defects())
	}
}

// Recovery says which items a limit cut, apart from those damage did.
func TestRecoveryReportsLimits(t *testing.T) {
	data, _ := storeOf(t, crowd("a", 3, 20_000), crowd("b", 3, 20_000), crowd("c", 3, 20_000))
	for name, limits := range map[string]pst.Limits{
		"one object": {MaxWalkObjects: 1},
		"bytes":      {MaxWalkBytes: 30_000},
		"one item":   {MaxExpandedBytes: 10_000},
	} {
		r, err := pst.NewRecovery(bytes.NewReader(data), int64(len(data)), pst.WithReadOptions(pst.WithLimits(limits)))
		must(t, err)
		short := 0
		for it, err := range r.Items() {
			must(t, err)
			if whole(t, it.Message) == "3 recipients, attachments 20000/false" {
				continue
			}
			short++
			if !has(it.Defects, pst.DefectLimitReached) || !has(it.Message.Defects(), pst.DefectLimitReached) {
				t.Error(name, it.Defects, it.Message.Defects())
			}
		}
		if short == 0 || !has(r.Defects(), pst.DefectLimitReached) {
			t.Error(name, short, r.Defects())
		}
		var out recorded
		report, err := r.Repair(&out)
		must(t, err)
		if !has(report.Defects, pst.DefectLimitReached) {
			t.Error(name, "repair:", report.Defects)
		}
		r.Close()
	}
}
