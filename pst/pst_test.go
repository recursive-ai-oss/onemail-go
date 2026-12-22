package pst_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/pst/internal/psttest"
	"recursiveai.org/go/onemail/pst/ndb"
)

var le = binary.LittleEndian

func utf16le(s string) (b []byte) {
	for _, u := range utf16.Encode([]rune(s)) {
		b = le.AppendUint16(b, u)
	}
	return b
}

func text(id mapi.ID, s string) psttest.Property {
	return psttest.Property{ID: uint16(id), Type: 0x1f, Value: utf16le(s)}
}

func number(id mapi.ID, v uint32) psttest.Property {
	return psttest.Property{ID: uint16(id), Type: 3, Value: le.AppendUint32(nil, v)}
}

// The nodes of the synthetic store.
const (
	inbox  ndb.NID = 0x8002
	search ndb.NID = 0x8003
	first  ndb.NID = 0x10004
	second ndb.NID = 0x10024
	rule   ndb.NID = 0x20008
	attach ndb.NID = 0x8005
	inner  ndb.NID = 0x30004
)

// synthetic is a store with a root folder, an inbox of two messages and a
// rule, and a search folder pointing at the second. The first message has two
// attachments, one a message that holds itself, and its attachment table names
// one of them wrongly. The inbox lists the root folder as a folder of its own.
func synthetic() []byte {
	b := &psttest.Builder{Layout: ndb.Unicode}
	node := func(id, parent ndb.NID, data []byte, sub ...ndb.Subnode) {
		n := ndb.Node{NID: id, Data: b.Block(data), Parent: parent}
		if len(sub) > 0 {
			n.Sub = b.Subnodes(sub...)
		}
		b.Node(n)
	}
	rows := func(ids ...ndb.NID) []byte {
		var out []psttest.Row
		for _, id := range ids {
			r := psttest.Row{ID: uint32(id)}
			if id == inbox {
				r.Cells = []psttest.Property{text(mapi.PidTagDisplayName, "Inbox")}
			}
			out = append(out, r)
		}
		return psttest.Table(out...)
	}
	folder := func(id ndb.NID, name string) {
		node(id, ndb.NIDRootFolder, psttest.PropertyContext(text(mapi.PidTagDisplayName, name)))
	}
	tables := func(id ndb.NID, folders, messages, associated []ndb.NID) {
		node(id&^0x1f|0x0d, 0, rows(folders...))
		node(id&^0x1f|0x0e, 0, rows(messages...))
		node(id&^0x1f|0x0f, 0, rows(associated...))
	}
	node(ndb.NIDMessageStore, 0, psttest.PropertyContext(text(mapi.PidTagDisplayName, "Store")))
	node(ndb.NIDNameToIDMap, 0, psttest.PropertyContext(
		psttest.Property{ID: 3, Type: 0x102, Value: []byte{0x34, 0x12, 0, 0, 2, 0, 0, 0}}))
	folder(ndb.NIDRootFolder, "")
	tables(ndb.NIDRootFolder, []ndb.NID{inbox, search}, nil, nil)
	folder(inbox, "Inbox")
	tables(inbox, []ndb.NID{ndb.NIDRootFolder}, []ndb.NID{first, second, 0x40004}, []ndb.NID{rule})
	folder(search, "Saved search")
	node(search&^0x1f|0x10, 0, rows(second))

	// An embedded message whose attachment leads to the same data again.
	embedded := b.Block(psttest.PropertyContext(text(mapi.PidTagSubject, "inner")))
	method := number(mapi.PidTagAttachMethod, 5)
	reference := psttest.Property{ID: 0x3701, Type: 0x0d, Value: le.AppendUint64(nil, uint64(inner))}
	holder := b.Block(psttest.PropertyContext(method, reference))
	loop := b.Subnodes(ndb.Subnode{NID: attach, Data: holder, Sub: b.Subnodes(ndb.Subnode{NID: inner, Data: embedded})})
	nest := b.Subnodes(ndb.Subnode{NID: attach, Data: holder, Sub: b.Subnodes(ndb.Subnode{NID: inner, Data: embedded, Sub: loop})})

	table := psttest.Table(
		psttest.Row{ID: uint32(attach)},
		psttest.Row{ID: 0x999905, Cells: []psttest.Property{number(mapi.PidTagAttachSize, 9)}})
	node(first, inbox, psttest.PropertyContext(
		text(mapi.PidTagSubject, "first"),
		number(0x8000, 7),
		psttest.Property{ID: 0x6001, Type: 0x1003, Value: []byte{1, 0, 0, 0, 2, 0, 0, 0}},
		psttest.Property{ID: 0x6002, Type: 0x1f, HNID: 0x77f},
	),
		ndb.Subnode{NID: 0x671, Data: b.Block(table)},
		ndb.Subnode{NID: attach, Data: holder, Sub: b.Subnodes(ndb.Subnode{NID: inner, Data: embedded, Sub: nest})},
		ndb.Subnode{NID: attach + 0x20, Data: b.Block(psttest.PropertyContext(
			number(mapi.PidTagAttachMethod, 1), text(mapi.PidTagAttachLongFilename, "a.txt"),
			psttest.Property{ID: 0x3701, Type: 0x102, Value: []byte("data")}))},
	)
	node(second, inbox, psttest.PropertyContext(text(mapi.PidTagSubject, "second")))
	node(rule, inbox, psttest.PropertyContext(text(mapi.PidTagSubject, "rule")))
	return b.Build()
}

func open(t testing.TB, data []byte, opts ...pst.Option) *pst.Store {
	t.Helper()
	s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func subjects(t *testing.T, seq func(func(*pst.Message, error) bool)) (out []string) {
	t.Helper()
	for m, err := range seq {
		if err != nil {
			t.Fatal(err)
		}
		s, _ := m.Subject()
		out = append(out, s)
	}
	return out
}

func codes(s *pst.Store) (out []item.Code) {
	for _, d := range s.Defects() {
		if d.Family == pst.Family {
			out = append(out, d.Code)
		}
	}
	return out
}

func TestOutlookStore(t *testing.T) {
	s, err := pst.Open("testdata/outlook-ansi.pst")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	counts := map[string]int{}
	var recipients, attachments int
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		counts[m.Folder.Name]++
		rs, err := m.RecipientTable()
		if err != nil {
			t.Fatal(err)
		}
		as, err := m.Attachments()
		if err != nil {
			t.Fatal(err)
		}
		recipients, attachments = recipients+len(rs), attachments+len(as)
		if p := m.Provenance(); p.Format != item.FormatPST || !slices.Equal(p.Folder, m.Folder.Path()) {
			t.Fatalf("provenance %+v", p)
		}
	}
	if counts["Big"] != 8 || counts["Recipients"] != 8 || counts["To delete"] != 20 || recipients < 24 || attachments != 8 {
		t.Errorf("messages %v, %d recipients, %d attachments", counts, recipients, attachments)
	}
	if d := s.Defects(); len(d) != 0 {
		t.Errorf("defects %v", d)
	}
	if _, ok := s.PasswordCRC(); ok {
		t.Error("a password CRC")
	}
}

func TestFolders(t *testing.T) {
	s := open(t, synthetic())
	var names []string
	for _, f := range s.Folders() {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"", "Inbox", "Saved search"}) || s.DisplayName() != "Store" {
		t.Fatalf("folders %q of %q", names, s.DisplayName())
	}
	f, _ := s.Folder(inbox)
	if got := subjects(t, f.Messages()); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("messages %q", got)
	}
	if got := subjects(t, f.Associated()); !slices.Equal(got, []string{"rule"}) {
		t.Errorf("associated %q", got)
	}
	found, _ := s.Folder(search)
	if got := subjects(t, found.Messages()); got != nil {
		t.Errorf("search folder messages %q", got)
	}
	for m := range found.SearchResults() {
		if m.ID != second || m.Folder != f {
			t.Errorf("result %#x in %v", m.ID, m.Folder)
		}
	}
	// The loop, the first message's bad value and the listed message that is
	// not there.
	if got := codes(s); !slices.Equal(got, []item.Code{pst.DefectFolderLoop,
		pst.DefectValueUnreadable, pst.DefectLowerLayerDefect, pst.DefectNodeNotFound}) {
		t.Errorf("defects %v", got)
	}
	if _, ok, err := s.Message(0x40004); ok || err != nil {
		t.Error("a message that is not there", err)
	}
}

func TestMessage(t *testing.T) {
	s := open(t, synthetic())
	m, ok, err := s.Message(first)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	name := mapi.PropertyName{Set: mapi.PSMapi, LID: 0x1234}
	if got, ok := s.NamedProperty(0x8000); !ok || got != name {
		t.Errorf("name %v %v", got, ok)
	}
	if v, ok := m.Int32(name); !ok || v != 7 {
		t.Errorf("named property %d %v", v, ok)
	}
	if p, ok := m.Props.Get(mapi.ID(0x6001)); !ok || p.Count() != 2 {
		t.Errorf("multi-valued property %v %d", ok, p.Count())
	}
	if _, ok := m.Props.Get(mapi.ID(0x6002)); ok {
		t.Error("a value that names no subnode was kept")
	}
	attachments, err := m.AttachmentTable()
	if err != nil || len(attachments) != 2 {
		t.Fatal(len(attachments), err)
	}
	// The second row names no subnode, so the one left over is its own.
	if size, _ := attachments[1].Int32(mapi.PidTagAttachSize); attachments[1].FileName() != "a.txt" || size != 9 {
		t.Errorf("attachment %q of %d", attachments[1].FileName(), size)
	}
	// The chain of messages ends where it meets itself.
	depth := 0
	for a := attachments[0]; a.HasMessage(); depth++ {
		inside, err := a.Message()
		if err != nil || depth > 5 {
			t.Fatal(depth, err)
		}
		list, err := inside.AttachmentTable()
		if err != nil || len(list) == 0 {
			break
		}
		a = list[0]
	}
	for _, want := range []item.Code{pst.DefectValueUnreadable, pst.DefectRowIDMismatch, pst.DefectEmbeddingTooDeep} {
		if !slices.Contains(codes(s), want) {
			t.Errorf("no %s in %v", want, codes(s))
		}
	}
}

func TestMemoryLimits(t *testing.T) {
	s := open(t, synthetic(), pst.WithLimits(pst.Limits{MaxMessageBytes: 600}))
	m, ok, err := s.Message(first)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if attachments, _ := m.AttachmentTable(); m.Props.Len() > 3 || len(attachments) > 0 && attachments[0].HasMessage() {
		t.Errorf("%d properties, %d attachments", m.Props.Len(), len(attachments))
	}
	if !slices.Contains(codes(s), pst.DefectLimitReached) {
		t.Errorf("defects %v", codes(s))
	}
	s = open(t, synthetic(), pst.WithLimits(pst.Limits{MaxFolderBytes: 1}))
	if f, ok := s.Folder(inbox); !ok || f.Name != "Inbox" || f.Properties().Props.Len() != 0 {
		t.Error("a folder beyond the limit keeps its name and no properties")
	}
}

// drain reads everything a message holds.
func drain(t *testing.T, m *mapi.Message) {
	m.Defects()
	for p := range m.Props.All() {
		for i := range min(p.Count(), 4) {
			p.BytesAt(i)
		}
	}
	attachments, _ := m.AttachmentTable()
	for _, a := range attachments {
		for p := range a.Props.All() {
			p.BytesAt(0)
		}
	}
}

func TestNotAStore(t *testing.T) {
	if _, err := pst.NewFile(bytes.NewReader([]byte("From: a")), 7); !errors.Is(err, pst.ErrFormat) {
		t.Error(err)
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(synthetic())
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := pst.NewFile(bytes.NewReader(data), int64(len(data)), pst.WithLimits(pst.Limits{
			MaxFolders: 64, MaxMessageBytes: 1 << 20, MaxFolderBytes: 1 << 20, MaxEmbeddedMessages: 32,
		}))
		if err != nil {
			return
		}
		read := 0
		for _, folder := range s.Folders() {
			for _, list := range []func(func(*pst.Message, error) bool){folder.Messages(), folder.Associated(), folder.SearchResults()} {
				for m, err := range list {
					if err != nil || read > 64 {
						break
					}
					read++
					drain(t, m.Message)
				}
			}
		}
		s.Defects()
	})
}
