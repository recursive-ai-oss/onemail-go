package msg_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

// Outlook lists a message's attachments only when the message says it has
// them (MS-OXCMSG sections 2.2.1.2 and 2.2.1.6).
func TestWriteSaysAMessageHasAttachments(t *testing.T) {
	file := mapi.NewAttachment(mapi.Binary(mapi.PidTagAttachDataBinary, []byte("data")))
	inner := mapi.NewMessage()
	inner.AddAttachment(file)
	m := mapi.NewMessage()
	m.Props.Add(mapi.Int32(mapi.PidTagMessageFlags, 1))
	holder := mapi.NewAttachment()
	holder.SetMessage(inner)
	m.AddAttachment(holder)
	// A message that claims attachments it does not have.
	bare := mapi.NewMessage()
	bare.Props.Add(mapi.Int32(mapi.PidTagMessageFlags, 0x11), mapi.Bool(mapi.PidTagHasAttachments, true))

	read := func(m *mapi.Message) *mapi.Message {
		var out bytes.Buffer
		findings, err := msg.Write(&out, m)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range findings {
			if f.Property == mapi.PidTagHasAttachments.String() {
				t.Errorf("a property that follows from the attachments is reported: %+v", f)
			}
		}
		f, err := msg.Parse(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		return f.Message()
	}
	check := func(name string, m *mapi.Message, flags int32, has bool) {
		t.Helper()
		if got, _ := m.Int32(mapi.PidTagMessageFlags); got != flags {
			t.Errorf("%s: flags %#x, want %#x", name, got, flags)
		}
		if got, ok := m.Bool(mapi.PidTagHasAttachments); !ok || got != has {
			t.Errorf("%s: has attachments %v %v, want %v", name, got, ok, has)
		}
	}
	got := read(m)
	check("message", got, 0x11, true)
	attachments, err := got.AttachmentTable()
	if err != nil || len(attachments) != 1 {
		t.Fatal(len(attachments), err)
	}
	embedded, err := attachments[0].Message()
	if err != nil {
		t.Fatal(err)
	}
	check("embedded", embedded, 0x10, true)
	check("bare", read(bare), 1, false)
}

// Outlook cannot open an attached message of a Unicode file unless that
// message, like the file's own, says its strings are Unicode
// (PidTagStoreSupportMask, MS-OXMSG section 2.1.1.1).
func TestWriteAttachedMessageStatesUnicode(t *testing.T) {
	inner := mapi.NewMessage()
	holder := mapi.NewAttachment()
	holder.SetMessage(inner)
	m := mapi.NewMessage()
	m.AddAttachment(holder)
	var out bytes.Buffer
	if _, err := msg.Write(&out, m); err != nil {
		t.Fatal(err)
	}
	f, err := msg.Parse(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	attachments, err := f.Message().AttachmentTable()
	if err != nil || len(attachments) != 1 {
		t.Fatal(len(attachments), err)
	}
	embedded, err := attachments[0].Message()
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]*mapi.Message{"message": f.Message(), "attached": embedded} {
		if mask, ok := m.Int32(mapi.PidTagStoreSupportMask); !ok || mask&0x40000 == 0 {
			t.Errorf("%s: store support mask %#x, %v", name, mask, ok)
		}
	}
}
