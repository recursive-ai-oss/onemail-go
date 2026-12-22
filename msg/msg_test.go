package msg_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

var location = mapi.PropertyName{Set: mapi.PSETIDAppointment, LID: 0x8208}

var keywords = mapi.PropertyName{Set: mapi.PSPublicStrings, Name: "Keywords"}

// sample is a message with a property of every layout, recipients, a file, an
// embedded message and an attached storage.
func sample() *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Add(
		mapi.String(mapi.PidTagMessageClass, "IPM.Note"),
		mapi.String(mapi.PidTagSubject, "Grüße 世界"),
		mapi.String(mapi.PidTagBody, strings.Repeat("A long body.\r\n", 700)),
		mapi.Int32(mapi.PidTagStoreSupportMask, 0x40000),
		mapi.Bool(mapi.PidTagHasAttachments, true),
		mapi.Int64(mapi.ID(0x6001), -5),
		mapi.Binary(mapi.ID(0x6002), []byte{}),
		mapi.Binary(mapi.ID(0x6003), bytes.Repeat([]byte{7}, 9000)),
		mapi.String(location, "Room 1"),
		mapi.Strings(keywords, "one", "", "three"),
		mapi.NewMultiProperty(mapi.ID(0x6004), mapi.TypeMulti|mapi.TypeInt32, []byte{1, 0, 0, 0}, []byte{2, 0, 0, 0}),
		mapi.NewMultiProperty(mapi.ID(0x6005), mapi.TypeMulti|mapi.TypeBinary, []byte{1, 2}, []byte{}),
	)
	m.AddRecipient(mapi.NewRecipient(
		mapi.Int32(mapi.PidTagRecipientType, 1), mapi.Int32(mapi.PidTagRowid, 0),
		mapi.String(mapi.PidTagDisplayName, "Alice"), mapi.String(mapi.PidTagEmailAddress, "alice@example.com")))
	file := mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachNumber, 0), mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
		mapi.String(mapi.PidTagAttachLongFilename, "data.bin"),
		mapi.Binary(mapi.PidTagAttachDataBinary, bytes.Repeat([]byte("0123456789"), 1000)))
	m.AddAttachment(file)
	inner := mapi.NewMessage()
	inner.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Note"), mapi.String(location, "Room 2"))
	embedded := mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachNumber, 1), mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
	embedded.SetMessage(inner)
	m.AddAttachment(embedded)
	ole := mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachNumber, 2), mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachOLE)))
	ole.Storage = &mapi.Storage{ClassID: mapi.PSMapi, Entries: []mapi.StorageEntry{
		{Path: []string{"Sub"}, IsStorage: true},
		{Path: []string{"Sub", "inner"}, Content: item.Bytes([]byte("ole"))},
		{Path: []string{"\x01CompObj"}, Content: item.Bytes(bytes.Repeat([]byte{1}, 5000))},
	}}
	m.AddAttachment(ole)
	return m
}

func write(t testing.TB, m *mapi.Message, opts ...msg.WriteOption) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := msg.Write(&b, m, opts...); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func parse(t testing.TB, b []byte, opts ...msg.Option) *msg.File {
	t.Helper()
	f, err := msg.Parse(b, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// same compares every property, recipient, attachment, embedded message and
// storage entry of two messages.
func same(t *testing.T, where string, want, got *mapi.Message) {
	t.Helper()
	bag := func(where string, w, g *mapi.Object) {
		if w.Props.Len() != g.Props.Len() {
			t.Errorf("%s: %d properties, want %d", where, g.Props.Len(), w.Props.Len())
		}
		for p := range w.Props.All() {
			q, ok := g.Props.Find(p.Key(), p.Type())
			if !ok || p.Type() != mapi.TypeObject && !p.Equal(q) {
				t.Errorf("%s: property %s differs", where, p.Key())
			}
		}
	}
	bag(where, &want.Object, &got.Object)
	wr, _ := want.RecipientTable()
	gr, err := got.RecipientTable()
	if err != nil || len(wr) != len(gr) {
		t.Fatalf("%s: %d recipients, %v", where, len(gr), err)
	}
	for i := range wr {
		bag(where+" recipient", &wr[i].Object, &gr[i].Object)
	}
	wa, _ := want.AttachmentTable()
	ga, err := got.AttachmentTable()
	if err != nil || len(wa) != len(ga) {
		t.Fatalf("%s: %d attachments, %v", where, len(ga), err)
	}
	for i := range wa {
		if wa[i].HasMessage() != ga[i].HasMessage() || (wa[i].Storage == nil) != (ga[i].Storage == nil) {
			t.Fatalf("%s: attachment %d holds something else", where, i)
		}
		w, g := wa[i].Object, ga[i].Object
		if wa[i].HasMessage() || wa[i].Storage != nil {
			// The object property is added in writing.
			g.Props = mapi.NewBag(slices.DeleteFunc(slices.Collect(g.Props.All()), func(p mapi.Property) bool {
				return p.Type() == mapi.TypeObject && !w.Props.Delete(p.Key())
			})...)
		}
		bag(where+" attachment", &w, &g)
		if wa[i].HasMessage() {
			wm, _ := wa[i].Message()
			gm, err := ga[i].Message()
			if err != nil {
				t.Fatal(err)
			}
			same(t, where+" embedded", wm, gm)
		}
		if s := wa[i].Storage; s != nil {
			if s.ClassID != ga[i].Storage.ClassID || len(s.Entries) != len(ga[i].Storage.Entries) {
				t.Fatalf("%s: storage differs: %+v", where, ga[i].Storage)
			}
			for _, e := range s.Entries {
				j := slices.IndexFunc(ga[i].Storage.Entries, func(o mapi.StorageEntry) bool { return slices.Equal(o.Path, e.Path) })
				if j < 0 || contents(t, e.Content) != contents(t, ga[i].Storage.Entries[j].Content) {
					t.Errorf("%s: storage entry %q differs", where, e.Path)
				}
			}
		}
	}
}

func contents(t *testing.T, c item.Content) string {
	if c == nil {
		return ""
	}
	r, err := c.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRoundTrip(t *testing.T) {
	options := []msg.WriteOption{msg.WithoutRequiredProperties(), msg.WithStrings(msg.StringsAsGiven), msg.WithEmptyStrings()}
	first := write(t, sample(), options...)
	f := parse(t, first)
	same(t, "message", sample(), f.Message())
	if d := f.Defects(); len(d) != 0 {
		t.Errorf("defects: %v", d)
	}
	// Writing what was read gives the same file.
	if again := write(t, f.Message(), options...); !bytes.Equal(first, again) {
		t.Error("the second writing differs")
	}
	// With the defaults too, which leave out nothing this message has.
	g := parse(t, write(t, sample()))
	if d := g.Defects(); len(d) != 0 {
		t.Errorf("defects with the defaults: %v", d)
	}
	if s, _ := g.Message().Subject(); s != "Grüße 世界" {
		t.Errorf("subject %q", s)
	}
}

func nested(levels int) *mapi.Message {
	m := mapi.NewMessage()
	for range levels {
		a := mapi.NewAttachment()
		a.SetMessage(m)
		m = mapi.NewMessage()
		m.AddAttachment(a)
	}
	return m
}

func depth(t *testing.T, m *mapi.Message) int {
	for n := 0; ; n++ {
		a, err := m.AttachmentTable()
		if err != nil {
			t.Fatal(err)
		}
		if len(a) == 0 || !a[0].HasMessage() {
			return n
		}
		if m, err = a[0].Message(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDepth(t *testing.T) {
	if got := depth(t, parse(t, write(t, nested(32))).Message()); got != 32 {
		t.Errorf("read %d levels of 32", got)
	}
	if _, err := msg.Write(io.Discard, nested(33)); !errors.Is(err, item.ErrLimit) {
		t.Errorf("33 levels: %v", err)
	}
	deep := write(t, nested(40), msg.WithWriteLimits(msg.WriteLimits{MaxDepth: -1}))
	f := parse(t, deep)
	if got := depth(t, f.Message()); got != 32 {
		t.Errorf("read %d levels past the limit", got)
	}
	if !slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == msg.DefectEmbeddingTooDeep }) {
		t.Error("no defect")
	}
	if got := depth(t, parse(t, deep, msg.WithLimits(msg.Limits{MaxDepth: -1})).Message()); got != 40 {
		t.Errorf("read %d levels without a limit", got)
	}
}

// A message that holds itself twice over would be 2^32 messages.
func TestSelfContaining(t *testing.T) {
	m := mapi.NewMessage()
	for range 2 {
		a := mapi.NewAttachment()
		a.SetMessageLoader(func() (*mapi.Message, error) { return m, nil })
		m.AddAttachment(a)
	}
	var refused *msg.WriteError
	if _, err := msg.Check(m); !errors.As(err, &refused) {
		t.Fatalf("got %v", err)
	}
}

// Many entries may name one large stream, which is read once.
func TestRepeatedEntries(t *testing.T) {
	var b bytes.Buffer
	w := cfb.NewWriter(&b)
	props := make([]byte, 32)
	for range 20000 {
		props = append(props, 0x03, 0x10, 0x04, 0x60, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0)
	}
	if err := errors.Join(w.Root().Add("__properties_version1.0", props),
		w.Root().Add("__substg1.0_60041003", make([]byte, 1<<18)), w.Close()); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(1, func() { parse(t, b.Bytes()) }); n > 300_000 {
		t.Errorf("%v allocations", n)
	}
}

func TestRefusalWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.msg")
	_, err := msg.WriteFile(path, sample(), msg.WithWriteLimits(msg.WriteLimits{MaxTotalBytes: 100}))
	if !errors.Is(err, item.ErrLimit) {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
	if _, err := msg.WriteFile(path, sample()); err != nil {
		t.Fatal(err)
	}
	f, err := msg.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// A file that is open can be written over itself.
	if _, err := msg.WriteFile(path, f.Message()); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
}

func TestNotAMessage(t *testing.T) {
	var other bytes.Buffer
	if err := cfb.NewWriter(&other).Close(); err != nil {
		t.Fatal(err)
	}
	whole := write(t, sample())
	for name, c := range map[string]struct {
		in   []byte
		code item.Code
	}{
		"empty": {nil, msg.DefectNotCompoundFile},
		"text":  {[]byte("hello, world"), msg.DefectNotCompoundFile},
		"cut":   {whole[:len(whole)/2], msg.DefectCompoundFileInvalid},
		"other": {other.Bytes(), msg.DefectNotMessage},
	} {
		_, err := msg.Parse(c.in)
		var format *msg.FormatError
		if !errors.As(err, &format) || !errors.Is(err, msg.ErrFormat) || format.Code != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
	if !msg.Detect(bytes.NewReader(whole), int64(len(whole))) || msg.Detect(bytes.NewReader(other.Bytes()), int64(other.Len())) {
		t.Error("Detect")
	}
}

func TestRecovery(t *testing.T) {
	whole := write(t, sample())
	var found int
	// Cut the file at a few places: what recovery opens must read without error.
	for _, keep := range []int{9, 7, 5} {
		f, err := msg.Parse(whole[:len(whole)*keep/10], msg.WithRecovery())
		if err != nil {
			continue
		}
		found++
		if r := f.Message().Provenance().Recovery; r == nil || r.Status != item.RecoveredPartial {
			t.Errorf("provenance of a damaged file: %+v", r)
		}
		if !f.Recovered() || !slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == msg.DefectCompoundFileRecovered }) {
			t.Error("recovery not reported")
		}
	}
	if f := parse(t, whole, msg.WithRecovery()); f.Recovered() || f.Message().Provenance().Recovery != nil {
		t.Error("a sound file reported as recovered")
	}
	t.Logf("%d of the cut files opened", found)
}

// A limit leaves out what is over it and nothing else.
func TestReadLimits(t *testing.T) {
	file := write(t, sample())
	for name, c := range map[string]struct {
		limits msg.Limits
		kept   func(*mapi.Message) bool
	}{
		"recipients": {msg.Limits{MaxRecipients: -1, MaxAttachments: 2}, func(m *mapi.Message) bool {
			a, _ := m.AttachmentTable()
			r, _ := m.RecipientTable()
			return len(a) == 2 && len(r) == 1
		}},
		"properties": {msg.Limits{MaxProperties: 3}, func(m *mapi.Message) bool { return m.Props.Len() == 3 }},
		"values": {msg.Limits{MaxValues: 2}, func(m *mapi.Message) bool {
			s, _ := m.Strings(keywords)
			return slices.Equal(s, []string{"one", ""}) && m.Class() == "IPM.Note"
		}},
		"value bytes": {msg.Limits{MaxValueBytes: 100}, func(m *mapi.Message) bool {
			body, ok := m.String(mapi.PidTagBody)
			return ok && body == "" && m.Class() == "IPM.Note"
		}},
	} {
		f := parse(t, file, msg.WithLimits(c.limits))
		if !c.kept(f.Message()) {
			t.Errorf("%s: wrong content", name)
		}
		if !slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == msg.DefectLimitReached }) {
			t.Errorf("%s: no defect in %v", name, f.Defects())
		}
	}
	f := parse(t, file, msg.WithLimits(msg.Limits{MaxProperties: 3, MaxDefects: 1}))
	if d := f.Defects(); len(d) != 2 || d[1].Code != item.DefectLimitExceeded || f.DroppedDefects() == 0 {
		t.Errorf("defects %v, %d dropped", d, f.DroppedDefects())
	}
}

func TestDefectsNameTheirStream(t *testing.T) {
	var b bytes.Buffer
	w := cfb.NewWriter(&b)
	put := func(s *cfb.StorageWriter, name string, data []byte) {
		if err := s.Add(name, data); err != nil {
			t.Fatal(err)
		}
	}
	root := w.Root()
	put(root, "__properties_version1.0", make([]byte, 32))
	put(root, "__substg1.0_0037001F", []byte("o\x00d\x00d\x00!"))
	attachment, err := root.CreateStorage("__attach_version1.0_#00000000", cfb.Metadata{})
	if err != nil {
		t.Fatal(err)
	}
	put(attachment, "__properties_version1.0", make([]byte, 8))
	put(attachment, "Else", []byte("x"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f := parse(t, b.Bytes())
	if _, err := f.Message().AttachmentTable(); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, d := range f.Defects() {
		if d.File != "" {
			got[string(d.Code)+" "+d.File] = d.Offset
		}
	}
	want := map[string]int64{
		"odd-string-length __substg1.0_0037001F":                 6,
		"ambiguous-orphan-value-stream __substg1.0_0037001F":     0,
		"unreferenced-stream __attach_version1.0_#00000000/Else": 0,
	}
	if !maps.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

// A search for a lost directory that reaches its bound still gives what it
// found, and says that it stopped.
func TestRecoverySearchCut(t *testing.T) {
	data := write(t, sample())
	le := binary.LittleEndian
	// End the directory chain after its first sector, in a sector that does
	// not exist (MS-CFB 2.3, 2.6).
	size := 1 << le.Uint16(data[30:])
	first := int(le.Uint32(data[48:]))
	fat := int(le.Uint32(data[76+4*(first/(size/4)):]))
	le.PutUint32(data[(fat+1)*size+4*(first%(size/4)):], 0x00ffffff)
	f, err := msg.Parse(data, msg.WithRecovery(), msg.WithLimits(msg.Limits{MaxRecoveryBytes: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == msg.DefectRecoverySearchCut }) {
		t.Errorf("defects %v", f.Defects())
	}
}
