package mapi

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/item"
)

func TestBag(t *testing.T) {
	for _, size := range []int{0, 100} {
		var b Bag
		for i := range size {
			b.Add(Int32(ID(0x6000+i), int32(i)))
		}
		b.Add(String(PidTagSubject, "first"), Int32(PidTagImportance, 1), String(PidTagSubject, "last"),
			String(PidLidLocation, "room"), NewProperty(PidTagSubject, TypeString8, []byte("narrow")))
		if p, ok := b.Get(PidTagSubject); !ok || p.Type() != TypeUnicode {
			t.Fatalf("size %d: Get = %v, %v; want the Unicode form", size, p, ok)
		}
		if _, ok := b.Get(ID(0)); ok {
			t.Fatalf("size %d: a named property without an ID answered to ID 0", size)
		}
		b.Set(String(PidTagSubject, "set"))
		b.Set(String(PidLidLocation, "hall"))
		if n := b.Len(); n != size+3 || b.At(size).ID() != PidTagSubject {
			t.Fatalf("size %d: Set left %d properties, first %v", size, n, b.At(size))
		}
		o := Object{Props: b}
		if s, _ := o.String(PidLidLocation); s != "hall" {
			t.Fatalf("size %d: location %q", size, s)
		}
		if !o.Props.Delete(PidTagSubject) || o.Props.Delete(PidTagSubject) {
			t.Fatalf("size %d: Delete", size)
		}
	}
}

func TestCodePage(t *testing.T) {
	m := NewMessage()
	m.Props.Add(Int32(PidTagMessageLocaleId, 0x0419))
	a := m.AddAttachment(NewAttachment(NewProperty(PidTagDisplayName, TypeString8, []byte{0xC0})))
	if s, _ := a.String(PidTagDisplayName); s != "\u0410" {
		t.Errorf("enclosing code page: %q", s)
	}
	if _, source := a.CodePage(); source != CodePageEnclosing {
		t.Errorf("source %v", source)
	}
	m.Props.Set(Int32(PidTagMessageCodepage, 12345))
	if n, source := m.CodePage(); n != 1252 || source != CodePageMessage {
		t.Errorf("unknown page: %d %v", n, source)
	}
}

func TestView(t *testing.T) {
	m := NewMessage()
	m.Props.Add(String(PidTagMessageClass, "IPM.TaskRequest.Accept"), String(PidTagSubject, "\x01\x05RE: hello"),
		String(PidTagSentRepresentingName, "Ann"), String(PidTagSentRepresentingAddressType, "EX"),
		String(PidTagSentRepresentingEmailAddress, "/o=x/cn=ann"),
		String(PidTagInternetMessageId, "<a@example.com>"),
		String(PidTagTransportMessageHeaders, "From: Ann <ann@example.com>\r\nReferences: <b@example.com>\r\n"))
	m.AddRecipient(NewRecipient(Int32(PidTagRecipientType, 1), String(PidTagDisplayName, "Bo"),
		String(PidTagAddressType, "SMTP"), String(PidTagEmailAddress, "bo@example.com")))
	b := OneOff{Name: "Cy", AddressType: "SMTP", Address: "cy@example.com"}.EntryID()
	list := append([]byte{1, 0, 0, 0, 0, 0, 0, 0, byte(len(b)), 0, 0, 0}, b...)
	m.Props.Add(Binary(PidTagReplyRecipientEntries, list))

	if m.Kind() != item.KindMessage {
		t.Error("kind", m.Kind())
	}
	if s, _ := m.Subject(); s != "RE: hello" {
		t.Errorf("subject %q", s)
	}
	want := item.Address{Name: "Ann", Addr: "ann@example.com", X500: "/o=x/cn=ann"}
	if got := m.From(); len(got) != 1 || got[0] != want {
		t.Errorf("from %+v", got)
	}
	if _, ok := m.Sender(); ok {
		t.Error("a sender where no one else sent it")
	}
	if got := m.To(); len(got) != 1 || got[0].Addr != "bo@example.com" {
		t.Errorf("to %+v", got)
	}
	if got := m.ReplyTo(); len(got) != 1 || got[0] != (item.Address{Name: "Cy", Addr: "cy@example.com"}) {
		t.Errorf("reply-to %+v", got)
	}
	if m.MessageID() != "a@example.com" || len(m.References()) != 1 {
		t.Error("identifiers", m.MessageID(), m.References())
	}
}

func TestAttachmentsAndDefects(t *testing.T) {
	m := NewMessage()
	m.AddAttachment(NewAttachment(String(PidTagAttachFilename, "a.PDF"), Binary(PidTagAttachDataBinary, []byte("%PDF"))))
	inner := NewMessage()
	inner.Props.Add(Int32(PidTagImportance, 1), Int32(PidTagImportance, 2))
	outer := m.AddAttachment(NewAttachment())
	outer.SetMessageLoader(func() (*Message, error) { return inner, nil })

	list, err := m.Attachments()
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	if list[0].ContentType != "application/pdf" || !list[0].ContentTypeInferred {
		t.Errorf("type %q", list[0].ContentType)
	}
	if e, err := list[1].Embedded(); err != nil || e != item.Item(inner) {
		t.Error("embedded", e, err)
	}
	d := m.Defects()
	if len(d) != 1 || d[0].Code != DefectAmbiguousDuplicateProperty {
		t.Error("defects", d)
	}
	// A message that contains itself must not be walked for ever.
	loop := NewMessage()
	loop.AddAttachment(NewAttachment()).SetMessageLoader(func() (*Message, error) { return loop, nil })
	if d := loop.Defects(); len(d) == 0 || d[len(d)-1].Code != DefectEmbeddingTooDeep {
		t.Error("cycle", d)
	}
}

func FuzzEntryID(f *testing.F) {
	f.Add(OneOff{Name: "n", AddressType: "SMTP", Address: "a@example.com"}.EntryID())
	f.Add([]byte{2, 0, 0, 0, 8, 0, 0, 0, 1, 0, 0, 0, 9, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		if o, err := ParseOneOff(b, (&Object{}).Encoding()); err == nil && o.Flags&OneOffUnicode != 0 {
			again, err := ParseOneOff(o.EntryID(), nil)
			if err != nil || again.Name != o.Name || again.Address != o.Address {
				t.Fatalf("%+v became %+v, %v", o, again, err)
			}
		}
		entries, _ := ParseEntryList(b)
		total := 0
		for _, e := range entries {
			total += len(e)
		}
		if total > len(b) || bytes.HasPrefix(b, nil) && len(entries) > len(b) {
			t.Fatal("entries larger than the list")
		}
	})
}
