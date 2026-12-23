package olm_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/olm"
)

const (
	messages = "Local/com.microsoft.__Messages/"
	inbox    = messages + "Inbox/"
)

type file struct{ name, data string }

// archive builds a zip of the files, stored in the order given.
func archive(t testing.TB, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.Header{Name: f.name, Method: zip.Deflate}
		if strings.HasSuffix(f.name, "/") {
			h.Method = zip.Store
		}
		out, err := w.Create(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(out, f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func emails(records ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><emails>` + strings.Join(records, "") + "</emails>"
}

func email(subject string, rest ...string) string {
	return "<email><OPFMessageCopySubject>" + subject + "</OPFMessageCopySubject>" + strings.Join(rest, "") + "</email>"
}

func open(t testing.TB, data []byte, opts ...olm.Option) *olm.Archive {
	t.Helper()
	a, err := olm.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func items(t testing.TB, a *olm.Archive) []*olm.Item {
	t.Helper()
	var out []*olm.Item
	for it, err := range a.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

func subjects(list []*olm.Item) []string {
	var out []string
	for _, it := range list {
		s, _ := it.Subject()
		out = append(out, s)
	}
	return out
}

func codes(defects []item.Defect) []item.Code {
	var out []item.Code
	for _, d := range defects {
		out = append(out, d.Code)
	}
	return out
}

func TestFoldersAndItems(t *testing.T) {
	attached := `<OPFMessageCopyAttachmentList><messageAttachment OPFAttachmentName="n.pdf" OPFAttachmentURL="` +
		inbox + `com.microsoft.__Attachments/a_0000"/><messageAttachment OPFAttachmentName="gone" OPFAttachmentURL="x"/></OPFMessageCopyAttachmentList>`
	a := open(t, archive(t,
		file{messages + "Drafts/", ""},
		file{inbox + "message_00000.xml", emails(email("one", attached), email("two"))},
		file{inbox + "com.microsoft.__Attachments/a_0000", "%PDF"},
		file{"Local/Calendar/Calendar.xml", "<appointments><appointment/></appointments>"},
		file{inbox + "Sub/message_00000.xml", emails(email("three"))},
	))
	var paths []string
	var byFolder []*olm.Item
	for _, f := range a.Folders() {
		paths = append(paths, strings.Join(f.Path, "/"))
		for it, err := range f.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			byFolder = append(byFolder, it)
		}
	}
	if want := []string{"Calendar", "Drafts", "Inbox", "Inbox/Sub"}; !slices.Equal(paths, want) {
		t.Errorf("folders %q, want %q", paths, want)
	}
	all := items(t, a)
	if want := []string{"one", "two", "", "three"}; !slices.Equal(subjects(all), want) {
		t.Errorf("items %q, want %q", subjects(all), want)
	}
	if want := []string{"", "one", "two", "three"}; !slices.Equal(subjects(byFolder), want) {
		t.Errorf("by folder %q, want %q", subjects(byFolder), want)
	}
	if p := all[1].Provenance(); p.Index != 1 || all[1].EntryIndex() != 1 || !slices.Equal(p.Folder, []string{"Inbox"}) {
		t.Errorf("provenance %+v", p)
	}
	atts, _ := all[0].Attachments()
	if len(atts) != 2 || atts[0].ContentType != "application/pdf" || !atts[0].ContentTypeInferred {
		t.Fatalf("attachments %+v", atts)
	}
	for i, want := range []string{"%PDF", ""} {
		r, err := atts[i].Content.Open()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || string(got) != want {
			t.Errorf("attachment %d: %q, %v", i, got, err)
		}
	}
	if got := codes(all[0].Defects()); !slices.Equal(got, []item.Code{olm.DefectAttachmentMissing}) {
		t.Errorf("defects %v", got)
	}
}

func TestXML(t *testing.T) {
	doc := `<!DOCTYPE emails [<!ENTITY x SYSTEM "file:///etc/passwd"> <!-- ]> -->]>` + "\r\n" +
		"<emails><email a=\"1&#10;2\r\n3\"><OPFMessageCopySubject>a &amp;&#x20;&x;<![CDATA[<b>]]>\r\nc&#13;&#1;</OPFMessageCopySubject></email></emails>"
	a := open(t, archive(t, file{inbox + "m.xml", doc}))
	all := items(t, a)
	if got, want := subjects(all), []string{"a & &x;<b>\nc\r\x01"}; !slices.Equal(got, want) {
		t.Errorf("subject %q, want %q", got, want)
	}
	if v, _ := all[0].Element().Attr("a"); v != "1\n2 3" {
		t.Errorf("attribute %q", v)
	}
	if got := codes(a.Defects()); !slices.Equal(got, []item.Code{olm.DefectXMLMalformed}) {
		t.Errorf("defects %v", got)
	}
}

func TestEncodings(t *testing.T) {
	doc := emails(email("caf\u00e9"))
	utf16 := []byte{0xFF, 0xFE}
	for _, r := range strings.Replace(doc, "UTF-8", "UTF-16", 1) {
		utf16 = append(utf16, byte(r), byte(r>>8))
	}
	latin := strings.Replace(strings.Replace(doc, "UTF-8", "ISO-8859-1", 1), "\u00e9", "\xe9", 1)
	for _, d := range []string{string(utf16), latin, "\ufeff" + doc} {
		a := open(t, archive(t, file{inbox + "m.xml", d}))
		if got := subjects(items(t, a)); !slices.Equal(got, []string{"caf\u00e9"}) {
			t.Errorf("%q: %q", d[:8], got)
		}
	}
}

// Each limit drops what is over it and leaves the rest.
func TestLimits(t *testing.T) {
	deep := email("deep", strings.Repeat("<a>", 100000)+strings.Repeat("</a>", 100000))
	data := archive(t,
		file{inbox + "1.xml", emails(deep, email("wide", strings.Repeat("<a/>", 200)), email(strings.Repeat("t", 50)),
			email("v", `<a v="`+strings.Repeat("v", 50)+`"/>`), email("big", strings.Repeat("<a>012345678901234567890123456789</a>", 90)), email("kept"))},
		file{inbox + "2.xml", emails(email("next"))},
		file{inbox + strings.Repeat("d/", 70) + "3.xml", emails(email("buried"))},
	)
	a := open(t, data, olm.WithLimits(olm.Limits{MaxElements: 100, MaxTextLength: 40, MaxRecordBytes: 8000}))
	if got := subjects(items(t, a)); !slices.Equal(got, []string{"kept", "next"}) {
		t.Errorf("items %q", got)
	}
	for _, want := range []item.Code{olm.DefectXMLTooDeep, olm.DefectXMLTooManyElements, olm.DefectXMLTooLarge, olm.DefectFolderLimit} {
		if !slices.Contains(codes(a.Defects()), want) {
			t.Errorf("no %s in %v", want, a.Defects())
		}
	}
	// A count, a size and a total each stop short of the last entry.
	for _, l := range []olm.Limits{{MaxEntries: 1}, {MaxTotalBytes: 100}, {MaxDirectoryBytes: 100}} {
		two := archive(t, file{inbox + "1.xml", emails(email("a"))}, file{inbox + "2.xml", emails(email("b"))})
		a := open(t, two, olm.WithLimits(l))
		if got := subjects(items(t, a)); len(got) > 1 || !slices.Contains(codes(a.Defects()), olm.DefectArchiveLimit) {
			t.Errorf("%+v: %q %v", l, got, a.Defects())
		}
	}
}

func TestBadEntries(t *testing.T) {
	data := archive(t,
		file{inbox + "1.xml", "<emails>" + email("before") + "<email></emails>"},
		file{inbox + "2.xml", "<letters/>"},
		file{inbox + "3.xml", emails(email("bomb", "<x>"+strings.Repeat(" ", 40<<20)+"</x>"))},
		file{inbox + "4.xml", emails(email("after"))},
	)
	a := open(t, data, olm.WithLimits(olm.Limits{MaxExpansionRatio: 100}))
	if got := subjects(items(t, a)); !slices.Equal(got, []string{"before", "after"}) {
		t.Errorf("items %q", got)
	}
	want := []item.Code{olm.DefectXMLMalformed, olm.DefectUnrecognisedRoot, olm.DefectArchiveLimit}
	if got := codes(a.Defects()); !slices.Equal(got, want) {
		t.Errorf("defects %v, want %v", got, want)
	}
}

func TestNotAnArchive(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("Subject: x\r\n\r\n"), archive(t), archive(t, file{"a.txt", "a"})} {
		if _, err := olm.NewFile(bytes.NewReader(data), int64(len(data))); !errors.Is(err, olm.ErrFormat) {
			t.Errorf("%q: %v", data, err)
		}
		if olm.Detect(bytes.NewReader(data), int64(len(data))) {
			t.Errorf("%q detected", data)
		}
	}
}

func TestRecoveryMarksDamage(t *testing.T) {
	data := archive(t, file{inbox + "1.xml", emails(email("a"))}, file{inbox + "2.xml", emails(email("b"))})
	// Change the first entry's checksum in the directory and the descriptor.
	at := bytes.Index(data, []byte("PK\x01\x02")) + 16
	desc := bytes.Index(data, []byte("PK\x07\x08")) + 4
	data[at]++
	if desc > 4 {
		data[desc]++
	}
	a := open(t, data, olm.WithRecovery())
	var got []item.RecoveryStatus
	for _, it := range items(t, a) {
		r := it.Provenance().Recovery
		if r == nil || len(r.Ranges) != 1 {
			t.Fatalf("recovery %+v", r)
		}
		if r.Status == item.RecoveredPartial && (len(r.Lost) == 0 || len(r.Defects) == 0) {
			t.Errorf("nothing said to be lost: %+v", r)
		}
		got = append(got, r.Status)
	}
	if !slices.Equal(got, []item.RecoveryStatus{item.RecoveredPartial, item.RecoveredLive}) {
		t.Errorf("statuses %v, damage %v", got, a.Damage())
	}
	if r := items(t, open(t, archive(t, file{inbox + "1.xml", emails(email("a"))})))[0].Provenance().Recovery; r != nil {
		t.Errorf("recovery without WithRecovery: %+v", r)
	}
}

func TestRecurrence(t *testing.T) {
	doc := `<appointments><appointment><OPFCalendarEventCopyRecurrence><OPFRecurrenceHasEndDate>1</OPFRecurrenceHasEndDate>` +
		`<OPFRecurrenceCopyEndDate>2019-12-31T07:00:00</OPFRecurrenceCopyEndDate><OPFRecurrencePattern>` +
		`<OPFRecurrencePatternType>OPFRecurrencePatternRelativeMonthly</OPFRecurrencePatternType>` +
		`<OPFRecurrencePatternInterval>2E0</OPFRecurrencePatternInterval><OPFRecurrencePatternWeek>5</OPFRecurrencePatternWeek>` +
		`<OPFRecurrencePatternDaysOfWeek><friday>1</friday><monday>1</monday><sunday>0</sunday></OPFRecurrencePatternDaysOfWeek>` +
		`</OPFRecurrencePattern></OPFCalendarEventCopyRecurrence></appointment></appointments>`
	a := open(t, archive(t, file{"Local/Calendar/Calendar.xml", doc}))
	r, ok := items(t, a)[0].Recurrence()
	rule, ok2 := r.RRule()
	if want := "FREQ=MONTHLY;INTERVAL=2;UNTIL=20191231T070000Z;BYDAY=MO,FR;BYSETPOS=-1"; !ok || !ok2 || rule != want {
		t.Errorf("%q, want %q", rule, want)
	}
}

func FuzzArchive(f *testing.F) {
	f.Add(archive(f, file{inbox + "1.xml", emails(email("a"))}, file{messages + "Drafts/", ""}), false)
	f.Add(archive(f, file{"Local/Tasks/Tasks.xml", "<tasks><task/></tasks>"}), true)
	f.Fuzz(func(t *testing.T, data []byte, recovery bool) {
		opts := []olm.Option{olm.WithLimits(olm.Limits{MaxXMLBytes: 1 << 20, MaxTotalBytes: 1 << 22})}
		if recovery {
			opts = append(opts, olm.WithRecovery())
		}
		a, err := olm.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
		if err != nil {
			return
		}
		read(a)
	})
}

// FuzzRecords puts the input in a record file, past the zip's checks.
func FuzzRecords(f *testing.F) {
	f.Add(emails(email("a", `<OPFMessageCopyFromAddresses><emailAddress OPFContactEmailAddressName="n"/></OPFMessageCopyFromAddresses>`)))
	f.Add(`<!DOCTYPE a [<!ENTITY b "c">]><contacts elementCount="1E0"><contact x='&b;&#x41;'><![CDATA[]]><!----></contact></contacts>`)
	f.Add("\xff\xfe<\x00a\x00/\x00>\x00")
	f.Fuzz(func(t *testing.T, doc string) {
		data := archive(t, file{inbox + "1.xml", doc})
		a := open(t, data, olm.WithLimits(olm.Limits{MaxElements: 1000, MaxTextLength: 1000}))
		read(a)
	})
}

func read(a *olm.Archive) {
	a.Folders()
	for it, err := range a.Messages() {
		if err != nil {
			return
		}
		it.Unmapped()
		it.EmailAddresses()
		it.Categories()
		if r, ok := it.Recurrence(); ok {
			r.RRule()
		}
		atts, _ := it.Attachments()
		for _, at := range atts {
			if r, err := at.Content.Open(); err == nil {
				io.Copy(io.Discard, r)
				r.Close()
			}
		}
	}
	a.Defects()
	a.Damage()
}

func TestRecoveryWithoutDirectory(t *testing.T) {
	data := archive(t, file{name: "Local/com.microsoft.__Messages/Inbox/a.xml", data: emails(email("one"))},
		file{name: "Local/com.microsoft.__Messages/Inbox/b.xml", data: emails(email("two"))})
	// Cut off the central directory and what follows it.
	data = data[:bytes.Index(data, []byte("PK\x01\x02"))]
	if _, err := olm.NewFile(bytes.NewReader(data), int64(len(data))); !errors.Is(err, olm.ErrFormat) {
		t.Errorf("without recovery: %v", err)
	}
	a := open(t, data, olm.WithRecovery())
	if got := subjects(items(t, a)); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("%q", got)
	}
	if d := a.Damage(); len(d) != 1 || d[0].Kind != olm.DirectoryUnusable {
		t.Errorf("%+v", d)
	}
	// Nothing to find is an empty archive, not an error.
	for _, junk := range []string{"", "not an archive"} {
		a := open(t, []byte(junk), olm.WithRecovery())
		if got := items(t, a); len(got) != 0 || len(a.Damage()) != 1 {
			t.Errorf("%q: %d items, %+v", junk, len(got), a.Damage())
		}
	}
}

func TestRecoverySearchCut(t *testing.T) {
	data := archive(t, file{name: "Local/com.microsoft.__Messages/Inbox/a.xml", data: emails(email("one"))},
		file{name: "Local/com.microsoft.__Messages/Inbox/b.xml", data: emails(email("two"))})
	// No directory, and junk before the second entry that the search has to
	// pass over.
	data = data[:bytes.Index(data, []byte("PK\x01\x02"))]
	second := 4 + bytes.Index(data[4:], []byte("PK\x03\x04"))
	data = slices.Concat(data[:second], make([]byte, 100_000), data[second:])
	limits := olm.DefaultLimits()
	// Enough to check the first entry, not to pass the junk.
	limits.MaxRecoveryBytes = 50_000
	a := open(t, data, olm.WithRecovery(), olm.WithLimits(limits))
	if got := subjects(items(t, a)); !slices.Equal(got, []string{"one"}) {
		t.Errorf("%q", got)
	}
	if d := a.Damage(); len(d) == 0 || d[len(d)-1].Kind != olm.SearchCut {
		t.Errorf("damage %+v", d)
	}
	if !slices.ContainsFunc(a.Defects(), func(d item.Defect) bool { return d.Code == olm.DefectRecoverySearchCut }) {
		t.Errorf("defects %v", a.Defects())
	}
}
