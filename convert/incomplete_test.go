package convert_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/tnef"
)

func lost(r item.LossReport, code item.Code) bool {
	return slices.ContainsFunc(r, func(l item.Loss) bool { return l.Code == code })
}

func withFile(data []byte) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	m.AddAttachment(mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
		mapi.String(mapi.PidTagAttachLongFilename, "z.bin"),
		mapi.Binary(mapi.PidTagAttachDataBinary, data)))
	return m
}

func attachmentBytes(t *testing.T, m *mapi.Message) (int, bool) {
	t.Helper()
	out, _, err := convert.ToMIME(m)
	if err != nil {
		t.Fatal(err)
	}
	list, err := out.Attachments()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		return 0, false
	}
	r, err := list[0].Content.Open()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return len(data), true
}

// short checks that every conversion of a message whose one attachment is
// only partly there says so, and that the option leaves it out.
func short(t *testing.T, m *mapi.Message, kept int) {
	t.Helper()
	_, report, err := convert.ToMIME(m)
	if n, sent := attachmentBytes(t, m); err != nil || !sent || n != kept || !lost(report, convert.CodeAttachmentIncomplete) {
		t.Errorf("ToMIME: %d bytes, %v, %v", n, report, err)
	}
	out, report, err := convert.ToMIME(m, convert.WithoutIncompleteAttachments())
	if err != nil || !lost(report, convert.CodeAttachmentIncomplete) {
		t.Errorf("ToMIME without: %v, %v", report, err)
	} else if list, _ := out.Attachments(); len(list) != 0 {
		t.Errorf("ToMIME without: %d attachments", len(list))
	}
	var b bytes.Buffer
	if report, err := msg.Write(&b, m); err != nil || !lost(report, msg.CodeAttachmentIncomplete) {
		t.Errorf("msg.Write: %v, %v", report, err)
	}
	b.Reset()
	if report, err := tnef.Write(&b, m); err != nil || !lost(report, tnef.CodeAttachmentIncomplete) {
		t.Errorf("tnef.Write: %v, %v", report, err)
	}
	r, err := compose.Forward(m)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := r.Message.Attachments(); len(list) != 0 || len(r.Defects) == 0 {
		t.Errorf("forward: %d attachments, %v", len(list), r.Defects)
	}
}

func TestCutTNEFAttachment(t *testing.T) {
	var b bytes.Buffer
	if _, err := tnef.Write(&b, withFile(bytes.Repeat([]byte("z"), 100_000))); err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(b.Bytes(), bytes.Repeat([]byte("z"), 100))
	for _, eager := range []int64{0, 16} {
		stream := b.Bytes()[:at+50_000]
		f, err := tnef.NewFile(bytes.NewReader(stream), int64(len(stream)), tnef.WithLimits(tnef.Limits{MaxEagerBytes: eager}))
		if err != nil {
			t.Fatal(err)
		}
		short(t, f.Message(), 50_000)
	}
}

// An allocation chain that ends early leaves a stream short, which recovery
// keeps.
func TestShortMSGStream(t *testing.T) {
	pattern := bytes.Repeat([]byte("0123456789abcdef"), 100_000/16)
	var b bytes.Buffer
	if _, err := msg.Write(&b, withFile(pattern)); err != nil {
		t.Fatal(err)
	}
	file := b.Bytes()
	// MS-CFB section 2.3: the header lists the sectors of the FAT from offset
	// 76; sector n starts at (n+1)*512 in a version 3 file.
	first := bytes.Index(file, pattern[:512])/512 - 1
	last := first + 99
	fat := int(binary.LittleEndian.Uint32(file[76+4*(last/128):]))
	binary.LittleEndian.PutUint32(file[(fat+1)*512+4*(last%128):], 0xFFFFFFFE) // ENDOFCHAIN

	if f, err := msg.Parse(file); err == nil {
		// Without recovery the stream may be refused, but never shortened
		// with nothing said.
		if _, report, err := convert.ToMIME(f.Message()); err == nil {
			if n, sent := attachmentBytes(t, f.Message()); sent && n != len(pattern) && len(report) == 0 {
				t.Errorf("without recovery: %d bytes, %v", n, report)
			}
		}
		r, err := compose.Forward(f.Message())
		if err != nil {
			t.Fatal(err)
		}
		if list, _ := r.Message.Attachments(); len(list) != 0 || len(r.Defects) == 0 {
			t.Errorf("forward without recovery: %d attachments, %v", len(list), r.Defects)
		}
	} else {
		t.Log(err)
	}
	f, err := msg.Parse(file, msg.WithRecovery())
	if err != nil {
		t.Fatal(err)
	}
	short(t, f.Message(), 100*512)
}

// A writer says what it leaves out of a model that repeats one message, and a
// model built to double at each level does not take long to write.
func TestRepeatedMessagesAreBounded(t *testing.T) {
	note := func(body int) *mapi.Message {
		m := mapi.NewMessage()
		m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
		m.Props.Set(mapi.String(mapi.PidTagBody, strings.Repeat("b", body)))
		return m
	}
	embed := func(outer, inner *mapi.Message, n int) {
		for range n {
			a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
			a.SetMessage(inner)
			outer.AddAttachment(a)
		}
	}
	self := note(10)
	embed(self, self, 40)
	doubling := note(10)
	for range 30 {
		o := note(10)
		embed(o, doubling, 2)
		doubling = o
	}
	repeated := note(10)
	embed(repeated, note(1<<18), 200)
	for name, c := range map[string]struct {
		m    *mapi.Message
		most int
	}{"self": {self, 1 << 16}, "doubling": {doubling, 8 << 20}, "repeated": {repeated, 40 << 20}} {
		var b bytes.Buffer
		few := convert.WithLimits(convert.Limits{MaxMessages: 1000})
		report, err := tnef.Write(&b, c.m, tnef.WithLimits(tnef.Limits{MaxMessages: 1000}))
		if err != nil || len(report) == 0 || b.Len() > c.most {
			t.Error("tnef", name, b.Len(), len(report), err)
		}
		out, report, err := convert.ToMIME(c.m, few)
		if err != nil {
			t.Fatal(name, err)
		}
		b.Reset()
		if _, err := out.Root.WriteTo(&b); err != nil || len(report) == 0 || b.Len() > c.most {
			t.Error("mime", name, b.Len(), len(report), err)
		}
		// The MSG writer refuses what it cannot write whole.
		if _, err := msg.Check(c.m); name != "repeated" && err == nil {
			t.Error("msg", name, "accepted")
		}
	}
}

// The number of messages of a TNEF stream is a limit of its own, and what is
// past it is reported.
func TestTNEFMessageLimit(t *testing.T) {
	m := mapi.NewMessage()
	for i := range 5 {
		a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
		inner := mapi.NewMessage()
		inner.Props.Set(mapi.String(mapi.PidTagSubject, fmt.Sprint(i)))
		a.SetMessage(inner)
		m.AddAttachment(a)
	}
	for limit, want := range map[int]int{3: 3, 6: 0, -1: 0} {
		var b bytes.Buffer
		report, err := tnef.Write(&b, m, tnef.WithLimits(tnef.Limits{MaxMessages: limit}))
		if err != nil || len(report) != want {
			t.Errorf("limit %d: %d losses, %v", limit, len(report), err)
		}
	}
}

// An entry of an archive that is damaged is left out when it cannot be read.
// With recovery what decodes is carried: it is incomplete when bytes are
// missing, and whole when they are all there and only the checksum differs.
func TestDamagedArchiveEntry(t *testing.T) {
	plain := []byte(strings.Repeat("a line of the file\r\n", 400))
	const dir = "Local/com.microsoft.__Messages/Inbox/"
	archive := func(method uint16, damage func(stored []byte)) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create(dir + "message_00001.xml")
		w.Write([]byte(`<?xml version="1.0"?><emails><email><OPFMessageCopySubject>s</OPFMessageCopySubject><OPFMessageCopyAttachmentList>` +
			`<messageAttachment OPFAttachmentName="a.txt" OPFAttachmentURL="` + dir + `com.microsoft.__Attachments/a.txt"/></OPFMessageCopyAttachmentList></email></emails>`))
		w, _ = z.CreateHeader(&zip.FileHeader{Name: dir + "com.microsoft.__Attachments/a.txt", Method: method})
		w.Write(plain)
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		data := b.Bytes()
		start := bytes.Index(data, []byte("__Attachments/a.txt")) + len("__Attachments/a.txt")
		damage(data[start:])
		return data
	}
	crc := func(b []byte) { b[bytes.Index(b, []byte("a line"))] ^= 1 }
	// A reserved block type ends the deflate stream (RFC 1951 section 3.2.3).
	cut := func(b []byte) {
		for i := range 8 {
			b[20+i] = 0xFF
		}
	}
	for name, c := range map[string]struct {
		data     []byte
		recovery bool
		sent     bool
		code     item.Code
	}{
		"checksum":           {archive(zip.Store, crc), false, false, convert.CodeAttachmentWithoutData},
		"checksum, recovery": {archive(zip.Store, crc), true, true, ""},
		"cut":                {archive(zip.Deflate, cut), false, false, convert.CodeAttachmentWithoutData},
		"cut, recovery":      {archive(zip.Deflate, cut), true, true, convert.CodeAttachmentIncomplete},
	} {
		for _, to := range []item.Format{item.FormatEML, item.FormatMSG} {
			var opts []olm.Option
			if c.recovery {
				opts = append(opts, olm.WithRecovery())
			}
			a, err := olm.NewFile(bytes.NewReader(c.data), int64(len(c.data)), opts...)
			if err != nil {
				t.Fatal(name, err)
			}
			for it, err := range a.Messages() {
				if err != nil {
					t.Fatal(name, err)
				}
				out, report, err := convert.To(it, to)
				if err != nil {
					t.Fatal(name, to, err)
				}
				var m item.Item
				if to == item.FormatEML {
					m, err = eml.Parse(out)
				} else {
					var f *msg.File
					if f, err = msg.Parse(out); err == nil {
						m = f.Message()
					}
				}
				if err != nil {
					t.Fatal(name, to, err)
				}
				list, _ := m.Attachments()
				if (len(list) == 1) != c.sent || c.code != "" && !lost(report, c.code) || c.code == "" && lost(report, convert.CodeAttachmentIncomplete) {
					t.Errorf("%s to %s: %d attachments, %v", name, to, len(list), report)
				}
			}
		}
	}
}
