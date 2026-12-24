package pst_test

import (
	"errors"
	"io"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/ndb"
	"recursiveai.org/go/onemail/tnef"
)

// holding is an editor over a store with the message under test, another one
// and an empty folder "Other".
type holding struct {
	e            *pst.Editor
	inbox, other ndb.NID
	id, second   ndb.NID
}

func newHolding(t *testing.T, big int, opts ...pst.EditOption) holding {
	t.Helper()
	data, ids := storeOf(t, sample(1, big), sample(2, big))
	e, _ := edit(t, data, opts...)
	t.Cleanup(func() { e.Close() })
	other, err := e.CreateFolder(e.IPMSubtree(), "Other", "")
	must(t, err)
	must(t, e.Commit())
	// The second message is out of the way of removing the Inbox.
	must(t, e.MoveMessage(ids[1], other))
	must(t, e.Commit())
	return holding{e, folderByName(t, e, "Inbox"), other, ids[0], ids[1]}
}

func (s holding) read(t *testing.T) *pst.Message {
	t.Helper()
	m, err := s.e.Message(s.id)
	must(t, err)
	return m
}

// refused requires every writer and converter to refuse the message.
func refused(t *testing.T, s holding, m *mapi.Message) {
	t.Helper()
	check := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, pst.ErrStale) {
			t.Errorf("%s: %v, want ErrStale", name, err)
		}
	}
	check("Stale", m.Stale())
	_, err := s.e.AddMessage(s.other, m)
	check("AddMessage", err)
	_, err = s.e.AddAssociatedMessage(s.other, m)
	check("AddAssociatedMessage", err)
	_, err = display.Render(m)
	check("display.Render", err)
	check("ReplaceMessage", s.e.ReplaceMessage(s.second, m))
	var out recorded
	b, err := pst.NewBuilder(&out)
	must(t, err)
	defer b.Close()
	_, err = b.IPMSubtree().AddMessage(m)
	check("Builder.AddMessage", err)
	elsewhere := newHolding(t, 10)
	_, err = elsewhere.e.AddMessage(elsewhere.other, m)
	check("AddMessage of another editor", err)
	_, err = msg.Write(io.Discard, m)
	check("msg.Write", err)
	_, err = msg.Check(m)
	check("msg.Check", err)
	_, err = msg.Streams(m)
	check("msg.Streams", err)
	_, err = tnef.Write(io.Discard, m)
	check("tnef.Write", err)
	_, _, err = convert.ToMIME(m)
	check("convert.ToMIME", err)
	_, _, err = convert.ItemToMIME(m)
	check("convert.ItemToMIME", err)
	_, _, err = convert.To(m, item.FormatMSG)
	check("convert.To", err)
	_, _, err = convert.ToICalendar(m)
	check("convert.ToICalendar", err)
	_, _, err = convert.ToVCard(m)
	check("convert.ToVCard", err)
	_, err = convert.CalendarOf(m)
	if m.Kind() == item.KindAppointment {
		check("convert.CalendarOf", err)
	}
	_, err = compose.Forward(m)
	check("compose.Forward", err)
	_, err = compose.Reply(m)
	check("compose.Reply", err)
}

// What a message has not read is gone once the editor no longer holds it, and
// nothing takes such a message for a shorter one.
func TestEditStaleMessage(t *testing.T) {
	lose := map[string]func(t *testing.T, s holding){
		"deleted": func(t *testing.T, s holding) { must(t, s.e.DeleteMessage(s.id)) },
		"deleted and committed": func(t *testing.T, s holding) {
			must(t, s.e.DeleteMessage(s.id))
			must(t, s.e.Commit())
		},
		"replaced": func(t *testing.T, s holding) { must(t, s.e.ReplaceMessage(s.id, sample(3, 10))) },
		"replaced and committed": func(t *testing.T, s holding) {
			must(t, s.e.ReplaceMessage(s.id, s.read(t).Message))
			must(t, s.e.Commit())
		},
		"a property set": func(t *testing.T, s holding) {
			must(t, s.e.SetProperties(s.id, mapi.String(mapi.PidTagSubject, "other")))
		},
		"folder deleted": func(t *testing.T, s holding) { must(t, s.e.DeleteFolder(s.inbox)) },
		"closed":         func(t *testing.T, s holding) { must(t, s.e.Close()) },
	}
	for name, f := range lose {
		for _, big := range []int{10, 40_000} {
			t.Run(name, func(t *testing.T) {
				s := newHolding(t, big)
				m := s.read(t)
				f(t, s)
				_, err := m.RecipientTable()
				if !errors.Is(err, pst.ErrStale) {
					t.Error("recipients:", err)
				}
				if _, err := m.AttachmentTable(); !errors.Is(err, pst.ErrStale) {
					t.Error("attachments:", err)
				}
				if _, err := m.ChecksumFailed(); !errors.Is(err, pst.ErrStale) {
					t.Error("checksum:", err)
				}
				if name != "closed" {
					refused(t, s, m.Message)
				}
			})
		}
	}
}

// The same for a message whose lists nobody tried to read first, when it was
// read after a change that is then rolled back, and when the editor commits by
// itself.
func TestEditStaleRolledBackAndAutoCommit(t *testing.T) {
	s := newHolding(t, 40_000)
	must(t, s.e.ReplaceMessage(s.id, sample(3, 40_000)))
	replaced := s.read(t)
	added, err := s.e.AddMessage(s.other, sample(4, 40_000))
	must(t, err)
	fresh, err := s.e.Message(added)
	must(t, err)
	must(t, s.e.Rollback())
	refused(t, s, replaced.Message)
	refused(t, s, fresh.Message)

	s = newHolding(t, 40_000, pst.WithAutoCommit(1))
	m := s.read(t)
	must(t, s.e.DeleteMessage(s.id))
	if s.e.HasChanges() {
		t.Fatal("not committed")
	}
	refused(t, s, m.Message)
}

// An attached message that is still to be loaded when the lists have been read
// is gone with the change that made its holder, also after later changes have
// taken new blocks.
func TestEditStaleAttachedAfterRollback(t *testing.T) {
	s := newHolding(t, 10)
	must(t, s.e.ReplaceMessage(s.id, sample(3, 40_000)))
	m := s.read(t)
	attachments, err := m.AttachmentTable()
	must(t, err)
	must(t, s.e.Rollback())
	_, err = s.e.AddMessage(s.other, sample(4, 40_000))
	must(t, err)
	if _, err := attachments[1].Message(); !errors.Is(err, pst.ErrStale) {
		t.Error("attached message:", err)
	}
	refused(t, s, m.Message)
}

// Commits, moves and changes of other things leave a message readable, and so
// does rolling back its removal.
func TestEditStillReadable(t *testing.T) {
	keep := map[string]func(t *testing.T, s holding){
		"others changed": func(t *testing.T, s holding) {
			must(t, s.e.DeleteMessage(s.second))
			must(t, s.e.Commit())
		},
		"moved": func(t *testing.T, s holding) {
			must(t, s.e.MoveMessage(s.id, s.other))
			must(t, s.e.Commit())
		},
		"removal rolled back": func(t *testing.T, s holding) {
			must(t, s.e.DeleteMessage(s.id))
			must(t, s.e.Rollback())
		},
		"rollback of something else": func(t *testing.T, s holding) {
			must(t, s.e.DeleteMessage(s.second))
			must(t, s.e.Rollback())
		},
	}
	for name, f := range keep {
		t.Run(name, func(t *testing.T) {
			s := newHolding(t, 40_000)
			want := whole(t, s.read(t))
			m := s.read(t)
			f(t, s)
			must(t, m.Stale())
			id, err := s.e.AddMessage(s.other, m.Message)
			must(t, err)
			got, err := s.e.Message(id)
			must(t, err)
			if have := whole(t, got); have != want {
				t.Fatalf("%s, want %s", have, want)
			}
		})
	}
}

// What was read before the message went stays usable: all of a message whose
// values are in memory, and only the lists of one whose longer values are not.
func TestEditStaleAfterReading(t *testing.T) {
	for _, big := range []int{10, 40_000} {
		data, ids := storeOf(t, attached("a", big))
		e, _ := edit(t, data)
		defer e.Close()
		inbox := folderByName(t, e, "Inbox")
		m, err := e.Message(ids[0])
		must(t, err)
		want := whole(t, m)
		must(t, e.DeleteMessage(ids[0]))
		must(t, e.Commit())
		if big == 10 {
			if have := whole(t, m); have != want {
				t.Fatal(have, want)
			}
		}
		_, err = e.AddMessage(inbox, m.Message)
		if big == 10 {
			must(t, err)
			must(t, m.Stale())
		} else if !errors.Is(err, pst.ErrStale) {
			t.Fatal(err)
		}
	}
}

// An attached message and the content of an attachment held on their own.
func TestEditStaleParts(t *testing.T) {
	s := newHolding(t, 40_000)
	m := s.read(t)
	attachments, err := m.AttachmentTable()
	must(t, err)
	file, holder := attachments[0], attachments[1]
	content := file.Data()
	open, err := content.Open()
	must(t, err)
	defer open.Close()
	inner, err := holder.Message()
	must(t, err)
	// A second reading, with the attached message still to be loaded.
	again, err := s.read(t).AttachmentTable()
	must(t, err)

	must(t, s.e.DeleteMessage(s.id))
	must(t, s.e.Commit())

	if _, err := content.Open(); !errors.Is(err, pst.ErrStale) {
		t.Error("Open:", err)
	}
	if _, err := content.Size(); !errors.Is(err, pst.ErrStale) {
		t.Error("Size:", err)
	}
	if _, err := io.ReadAll(open); !errors.Is(err, pst.ErrStale) {
		t.Error("Read:", err)
	}
	if _, err := inner.RecipientTable(); !errors.Is(err, pst.ErrStale) {
		t.Error("recipients of the attached message:", err)
	}
	refused(t, s, inner)
	if _, err := again[1].Message(); !errors.Is(err, pst.ErrStale) {
		t.Error("attached message:", err)
	}
	// A new message made of the old parts.
	for _, a := range []*mapi.Attachment{file, holder, again[1]} {
		note := attached("new")
		note.AddAttachment(a)
		if _, err := s.e.AddMessage(s.other, note); !errors.Is(err, pst.ErrStale) {
			t.Error("AddMessage:", err)
		}
		if _, err := msg.Write(io.Discard, note); !errors.Is(err, pst.ErrStale) {
			t.Error("msg.Write:", err)
		}
		if _, err := tnef.Write(io.Discard, note); !errors.Is(err, pst.ErrStale) {
			t.Error("tnef.Write:", err)
		}
		if _, _, err := convert.ToMIME(note); !errors.Is(err, pst.ErrStale) {
			t.Error("convert.ToMIME:", err)
		}
	}
}

// Every message of a folder can be replaced in one loop that commits after
// each, or lets the editor commit by itself.
func TestEditReplaceAllCommitting(t *testing.T) {
	const n = 100
	list := make([]*mapi.Message, n)
	for i := range list {
		list[i] = crowd("before", 3, 100)
	}
	data, _ := storeOf(t, list...)
	for name, opts := range map[string][]pst.EditOption{"by hand": nil, "automatic": {pst.WithAutoCommit(1)}} {
		e, d := edit(t, data, opts...)
		ids, err := e.Messages(folderByName(t, e, "Inbox"), false)
		must(t, err)
		for _, id := range ids {
			m, err := e.Message(id)
			must(t, err)
			m.Props.Set(mapi.String(mapi.PidTagSubject, "after"))
			must(t, e.ReplaceMessage(id, m.Message))
			must(t, e.Commit())
		}
		must(t, e.Close())
		done := 0
		for m, err := range open(t, d.data).Messages() {
			must(t, err)
			if s, _ := m.Subject(); s == "after" && whole(t, m) == "3 recipients, attachments 100/false" {
				done++
			}
		}
		if len(ids) != n || done != n {
			t.Errorf("%s: %d listed, %d replaced, want %d", name, len(ids), done, n)
		}
	}
}
