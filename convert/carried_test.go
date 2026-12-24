package convert

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/olm"
)

func icsText(t *testing.T, c *calendar.Calendar) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := c.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	// Unfolded, so that a value can be searched for.
	return strings.ReplaceAll(b.String(), "\r\n ", "")
}

func fromICS(t *testing.T, text string) *mapi.Message {
	t.Helper()
	c, err := calendar.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := FromICalendar(c)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Who sent for the organizer, or for the one answering, is carried both ways
// (RFC 5545 section 3.2.18), and bodies have CRLF line breaks.
func TestSentByAndBodyLines(t *testing.T) {
	for method, line := range map[string]string{
		"REQUEST": "ORGANIZER;CN=Boss;SENT-BY=\"mailto:aide@x.example\":mailto:boss@x.example\r\nATTENDEE:mailto:other@x.example",
		"REPLY":   "ORGANIZER:mailto:other@x.example\r\nATTENDEE;PARTSTAT=ACCEPTED;SENT-BY=\"mailto:aide@x.example\":mailto:boss@x.example",
	} {
		m := fromICS(t, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:"+method+"\r\nBEGIN:VEVENT\r\nUID:u1\r\nDTSTART:20260105T100000Z\r\n"+line+
			"\r\nDESCRIPTION:one\\ntwo\r\nX-ALT-DESC;FMTTYPE=text/html:<p>\\n</p>\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
		sender, ok := m.Sender()
		if from := m.From(); !ok || sender.Addr != "aide@x.example" || len(from) != 1 || from[0].Addr != "boss@x.example" {
			t.Errorf("%s: sender %v %v, from %v", method, sender, ok, from)
		}
		if body, _ := m.String(mapi.PidTagBody); body != "one\r\ntwo" {
			t.Errorf("%s: body %q", method, body)
		}
		if b, err := m.HTMLBody(); err != nil || b == nil {
			t.Error(method, "no HTML", err)
		} else if s, _ := b.Text(); s != "<p>\r\n</p>" {
			t.Errorf("%s: HTML %q", method, s)
		}
		c, _, err := ToICalendar(m)
		if err != nil {
			t.Fatal(err)
		}
		out := icsText(t, c)
		var with []string
		for _, l := range strings.Split(out, "\r\n") {
			if strings.Contains(l, "SENT-BY=\"mailto:aide@x.example\"") {
				with = append(with, l)
			}
		}
		want := map[string]string{"REQUEST": "ORGANIZER", "REPLY": "ATTENDEE"}[method]
		if len(with) != 1 || !strings.HasPrefix(with[0], want) || !strings.HasSuffix(with[0], ":mailto:boss@x.example") {
			t.Errorf("%s: %q\n%s", method, with, out)
		}
	}
}

func checkLines(t *testing.T, name, out string) {
	t.Helper()
	if strings.ContainsRune(out, 0) || strings.Count(out, "\r\n") != strings.Count(out, "\n") || strings.Count(out, "\r\n") != strings.Count(out, "\r") {
		t.Errorf("%s: %q", name, out)
	}
}

// Terminators and stray line ends of stored strings do not reach a calendar.
func TestCalendarHasNoStrayBytes(t *testing.T) {
	data := []byte("vCal-Uid\x01\x00\x00\x00abc\x00")
	id := append(make([]byte, 36), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(id[36:], uint32(len(data)))
	zoneStruct := make([]byte, 48)
	bias := int32(-60)
	binary.LittleEndian.PutUint32(zoneStruct, uint32(bias))
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"), mapi.String(mapi.PidTagSubject, "s\x00"),
		mapi.Binary(mapi.PidLidGlobalObjectId, append(id, data...)),
		mapi.Time(mapi.PidLidAppointmentStartWhole, clockTime), mapi.Time(mapi.PidLidAppointmentEndWhole, clockTime.Add(time.Hour)),
		mapi.String(mapi.PidLidTimeZoneDescription, "(UTC+01:00)\r\nParis\x00"), mapi.Binary(mapi.PidLidTimeZoneStruct, zoneStruct))
	c, _, err := ToICalendar(m)
	if err != nil {
		t.Fatal(err)
	}
	out := icsText(t, c)
	checkLines(t, "Outlook", out)
	if !strings.Contains(out, "\r\nUID:abc\r\n") || !strings.Contains(out, "BEGIN:VTIMEZONE\r\n") {
		t.Errorf("%q", out)
	}

	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("Local/Calendar/Calendar.xml")
	_, _ = w.Write([]byte("<appointments><appointment><OPFCalendarEventCopySummary>s&#13;&#10;t</OPFCalendarEventCopySummary>" +
		"<OPFCalendarEventCopyUUID>abc&#0;</OPFCalendarEventCopyUUID>" +
		"<OPFCalendarEventCopyStartTime>2026-01-05T10:00:00</OPFCalendarEventCopyStartTime></appointment></appointments>"))
	_ = z.Close()
	a, err := olm.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	items := 0
	for it, err := range a.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		c, _, err := OLMToICalendar(it)
		if err != nil {
			t.Fatal(err)
		}
		checkLines(t, "OLM", icsText(t, c))
		items++
	}
	if items != 1 {
		t.Errorf("%d OLM items", items)
	}
}

// What a VTODO and a vCard cannot take is named in the report.
func TestTaskAndPhotoLossesReported(t *testing.T) {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Task"), mapi.String(mapi.PidTagSubject, "s"),
		mapi.String(mapi.PidLidTaskOwner, "Ann"), mapi.Int32(mapi.PidLidTaskActualEffort, 5))
	_, losses, err := ToICalendar(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"PidLidTaskOwner", "PidLidTaskActualEffort"} {
		if !slices.ContainsFunc(losses, func(l item.Loss) bool { return l.Name == name }) {
			t.Errorf("%s not in %+v", name, losses)
		}
	}

	c := mapi.NewMessage()
	c.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Contact"), mapi.String(mapi.PidTagDisplayName, "Ann"))
	c.AddAttachment(mapi.NewAttachment(mapi.Bool(mapi.PidTagAttachmentContactPhoto, true),
		mapi.Binary(mapi.PidTagAttachDataBinary, []byte("\xff\xd8\xff\xe0photo"))))
	_, losses, err = ToVCard(c, WithoutPhoto())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(losses, func(l item.Loss) bool { return l.Name == "PidTagAttachDataBinary" }) {
		t.Errorf("photo not in %+v", losses)
	}
}

func TestPreferredHomeAddress(t *testing.T) {
	for name, params := range map[string][2]string{
		"type":   {";TYPE=home", ";TYPE=home,pref"},
		"number": {";TYPE=home;PREF=2", ";TYPE=home;PREF=1"},
		"only":   {";TYPE=home", ";TYPE=home;PREF=50"},
	} {
		file, err := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann\r\nADR" + params[0] + ":;;Old Road;;;;\r\nADR" + params[1] + ":;;New Road;;;;\r\nEND:VCARD\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		m, losses, err := FromVCard(file.Cards()[0])
		if err != nil {
			t.Fatal(err)
		}
		if street, _ := m.String(mapi.PidTagHomeAddressStreet); street != "New Road" || len(losses) == 0 {
			t.Errorf("%s: %q %+v", name, street, losses)
		}
	}
}

// The parts of a partly downloaded Apple Mail message whose content is kept
// elsewhere do not become empty attachments.
func TestPartialAppleMailAttachments(t *testing.T) {
	m, err := eml.Parse([]byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\ntext\r\n" +
		"--b\r\nContent-Type: application/pdf; name=a.pdf\r\nContent-Disposition: attachment\r\nX-Apple-Content-Length: 1234\r\n\r\n\r\n" +
		"--b\r\nContent-Type: text/csv; name=empty.csv\r\nContent-Disposition: attachment\r\n\r\n\r\n--b--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, losses, err := FromMIME(m)
	if err != nil {
		t.Fatal(err)
	}
	list, err := out.AttachmentTable()
	if err != nil || len(list) != 1 || len(losses) == 0 {
		t.Errorf("%d attachments, %v %+v", len(list), err, losses)
	}
}

// Flags are reported as lost only for a message that has one TNEF cannot keep.
func TestTNEFFlagLoss(t *testing.T) {
	for status, want := range map[string]bool{"Status: RO\nX-Status: F\n": false, "Status: RO\nX-Status: A\n": false, "X-Status: D\n": true} {
		source := filepath.Join(t.TempDir(), "a.mbox")
		if err := os.WriteFile(source, []byte("From a@x.example Mon Jan  5 10:00:00 2026\n"+status+"Subject: s\n\nbody\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var lost, seen bool
		_, err := Store(context.Background(), source, filepath.Join(t.TempDir(), "o"), item.FormatTNEF, WithProgress(func(r StoreResult) {
			seen = true
			lost = slices.ContainsFunc(r.Losses, func(l item.Loss) bool { return l.Code == CodeFlagsNotCarried })
		}))
		if err != nil || !seen || lost != want {
			t.Errorf("%q: lost %v, %v", status, lost, err)
		}
	}
}

var clockTime = time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
