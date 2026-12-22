package tnef

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

var (
	commonSet = mapi.PSETIDCommon
	when      = time.Date(2001, 5, 14, 16, 39, 7, 123456700, time.UTC)
)

// rich is a message with something of everything the writer treats specially.
// Its long values are size bytes.
func rich(size int) *mapi.Message {
	inner := mapi.NewMessage()
	inner.Props.Add(mapi.String(mapi.PidTagSubject, "inner"))
	inner.AddAttachment(mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 1),
		mapi.Binary(mapi.PidTagAttachDataBinary, []byte("deep"))))

	m := mapi.NewMessage()
	m.Props.Add(
		mapi.String(mapi.PidTagMessageClass, "IPM.Note"),
		mapi.String(mapi.PidTagSubject, "\u4ef6\u540d"),
		mapi.Time(mapi.PidTagClientSubmitTime, when),
		mapi.Int32(mapi.PidTagImportance, 2),
		mapi.Int32(mapi.PidTagMessageFlags, 0x0401),
		mapi.Binary(mapi.PidTagSearchKey, []byte{0, 1, 0xAB}),
		mapi.Bool(mapi.PidTagResponseRequested, true),
		mapi.Int32(mapi.PidTagOwnerAppointmentId, -7),
		mapi.NewProperty(mapi.ID(0x6000), mapi.TypeString8, []byte("caf\xe9")),
		mapi.NewMultiProperty(mapi.ID(0x6001), mapi.TypeString8|mapi.TypeMulti, []byte("a"), []byte("")),
		mapi.NewMultiProperty(mapi.ID(0x6002), mapi.TypeInt16|mapi.TypeMulti, []byte{1, 0}, []byte{2, 0}),
		mapi.NewProperty(mapi.ID(0x6003), mapi.TypeNull, nil),
		mapi.Binary(mapi.ID(0x6004), bytes.Repeat([]byte{7}, size)),
		mapi.Int32(mapi.PropertyName{Set: commonSet, LID: 0x8501}, 15),
		mapi.Strings(mapi.PropertyName{Set: mapi.PSPublicStrings, Name: "Keywords"}, "a", "bc"),
	)
	m.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.PidTagRecipientType, 1), mapi.String(mapi.PidTagDisplayName, "Ada")))
	m.AddAttachment(mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachMethod, 1), mapi.String(mapi.PidTagAttachLongFilename, "a.bin"),
		mapi.Int32(mapi.PidTagRenderingPosition, 5), mapi.Time(mapi.PidTagCreationTime, when),
		mapi.Binary(mapi.PidTagAttachDataBinary, bytes.Repeat([]byte("data"), size/4))))
	m.AddAttachment(mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 5))).SetMessage(inner)
	return m
}

func write(t testing.TB, m *mapi.Message, opts ...Option) []byte {
	var b bytes.Buffer
	losses, err := Write(&b, m, opts...)
	if err != nil || len(losses) > 0 {
		t.Fatalf("Write: %v %v", err, losses)
	}
	return b.Bytes()
}

// sameProperties fails when a property of want is not in got with its bytes.
func sameProperties(t *testing.T, where string, want, got *mapi.Object) {
	t.Helper()
	for p := range want.Props.All() {
		if p.ID() == mapi.PidTagAttachDataObject && p.Type() == mapi.TypeObject {
			continue
		}
		q, ok := got.Props.Get(p.Key())
		if !ok || !p.Equal(q) {
			t.Errorf("%s: property %v was not kept (found %v)", where, p.Key(), ok)
		}
	}
	if want.Props.Len() != got.Props.Len() {
		t.Errorf("%s: %d properties, want %d", where, got.Props.Len(), want.Props.Len())
	}
}

func sameMessage(t *testing.T, where string, want, got *mapi.Message) {
	t.Helper()
	sameProperties(t, where, &want.Object, &got.Object)
	wr, _ := want.RecipientTable()
	gr, _ := got.RecipientTable()
	wa, _ := want.AttachmentTable()
	ga, _ := got.AttachmentTable()
	if len(wr) != len(gr) || len(wa) != len(ga) {
		t.Fatalf("%s: %d recipients and %d attachments", where, len(gr), len(ga))
	}
	for i := range wr {
		sameProperties(t, where+" recipient", &wr[i].Object, &gr[i].Object)
	}
	for i := range wa {
		sameProperties(t, where+" attachment", &wa[i].Object, &ga[i].Object)
		wm, _ := wa[i].Message()
		gm, _ := ga[i].Message()
		if (wm == nil) != (gm == nil) {
			t.Fatalf("%s: embedded message lost", where)
		}
		if wm != nil {
			sameMessage(t, where+" embedded", wm, gm)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	m := rich(100_000)
	data := write(t, m)
	// Memory input, and a ReaderAt that leaves long values where they are.
	for name, read := range map[string]func() (*File, error){
		"bytes":    func() (*File, error) { return Parse(data) },
		"readerAt": func() (*File, error) { return NewFile(bytes.NewReader(data), int64(len(data))) },
		"lazy": func() (*File, error) {
			return NewFile(bytes.NewReader(data), int64(len(data)), WithLimits(Limits{MaxEagerBytes: 1}))
		},
	} {
		f, err := read()
		if err != nil {
			t.Fatal(name, err)
		}
		if d := f.Message().Defects(); len(d) > 0 {
			t.Error(name, d)
		}
		sameMessage(t, name, m, f.Message())
		if again := write(t, f.Message()); !bytes.Equal(again, data) {
			t.Error(name, "writing what was read changes the stream")
		}
	}
}

func codesOf(defects []item.Defect) (out []item.Code) {
	for _, d := range defects {
		out = append(out, d.Code)
	}
	return out
}

func stream(attributes ...Attribute) []byte {
	var b bytes.Buffer
	w, _ := NewWriter(&b, 1)
	for _, a := range append([]Attribute{
		NewAttribute(LevelMessage, AttTnefVersion, []byte{0, 0, 1, 0}),
		NewAttribute(LevelMessage, AttOemCodepage, []byte{0xE4, 4, 0, 0, 0, 0, 0, 0}),
	}, attributes...) {
		w.Write(a)
	}
	return b.Bytes()
}

func u32(values ...uint32) (b []byte) {
	for _, v := range values {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// Counts and sizes that would cost gigabytes if they were believed.
func TestFalseCounts(t *testing.T) {
	props := func(data []byte) []byte { return stream(NewAttribute(LevelMessage, AttMsgProps, data)) }
	for name, data := range map[string][]byte{
		"properties": props(u32(0xFFFFFFFF)),
		"values":     props(append(u32(1), 0x02, 0x11, 0, 0x60, 0xFF, 0xFF, 0x0E, 0)),
		"size":       props(append(u32(1), append([]byte{0x02, 0x01, 0, 0x60}, u32(1, 0xFFFFFFFF)...)...)),
		"name":       props(append(u32(1), append([]byte{3, 0, 0, 0x80}, append(make([]byte, 16), u32(1, 0xFFFFFFFF)...)...)...)),
		"rows":       stream(NewAttribute(LevelMessage, AttRecipTable, u32(0xFFFFFFFF))),
	} {
		var f *File
		allocations := testing.AllocsPerRun(1, func() { f, _ = Parse(data) })
		if allocations > 200 {
			t.Error(name, allocations, "allocations")
		}
		if codes := codesOf(f.Defects()); !slices.Contains(codes, DefectTruncatedProperties) &&
			!slices.Contains(codes, DefectLimitReached) {
			t.Error(name, codes)
		}
	}
}

// A limit stops the part it bounds and is reported.
func TestLimits(t *testing.T) {
	data := write(t, rich(100))
	for name, limits := range map[string]Limits{
		"attribute bytes": {MaxAttributeBytes: 50},
		"attributes":      {MaxAttributes: 3},
		"attachments":     {MaxAttachments: 1},
		"properties":      {MaxProperties: 3},
		"values":          {MaxValues: 1},
	} {
		f, err := Parse(data, WithLimits(limits))
		if err != nil {
			t.Fatal(err)
		}
		if codes := codesOf(f.Defects()); !slices.Contains(codes, DefectLimitReached) {
			t.Error(name, codes)
		}
	}
	f, _ := Parse(data, WithLimits(Limits{MaxDefects: 1, MaxProperties: 1}))
	if codes := codesOf(f.Defects()); len(codes) != 2 || codes[1] != item.DefectLimitExceeded || f.DroppedDefects() == 0 {
		t.Error("defect cap", codes)
	}
}

func TestNotTNEF(t *testing.T) {
	for _, data := range [][]byte{nil, {0x78, 0x9F, 0x3E, 0x22}, []byte("PK\x03\x04 and more")} {
		if _, err := Parse(data); !errors.Is(err, ErrFormat) {
			t.Error(err)
		}
	}
}

// Attributes alone, as old writers send them.
func TestLegacyAttributes(t *testing.T) {
	from := []byte{4, 0, 0, 0, 4, 0, 16, 0}
	from = append(from, "Sam\x00SMTP:s@ex.test\x00"...)
	from = append(from, make([]byte, 8)...)
	f, err := Parse(stream(
		NewAttribute(LevelMessage, AttMessageClass, []byte("Microsoft Mail v3.0 IPM.Microsoft Mail.Note\x00")),
		NewAttribute(LevelMessage, AttFrom, from),
		NewAttribute(LevelAttachment, AttAttachRendData, []byte{2, 0, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 1, 0, 0, 0}),
	))
	if err != nil {
		t.Fatal(err)
	}
	m := f.Message()
	if m.Class() != "IPM.Note" {
		t.Error("class", m.Class())
	}
	entry, _ := m.Binary(mapi.PidTagSenderEntryId)
	one, err := mapi.ParseOneOff(entry, m.Encoding())
	if err != nil || one.Name != "Sam" || one.AddressType != "SMTP" || one.Address != "s@ex.test" {
		t.Error("sender", one, err)
	}
	a, _ := m.AttachmentTable()
	if len(a) != 1 || a[0].Method() != mapi.AttachOLE {
		t.Fatal("attachment", a)
	}
	if _, ok := a[0].Binary(mapi.PidTagAttachEncoding); !ok {
		t.Error("MacBinary encoding")
	}
}
