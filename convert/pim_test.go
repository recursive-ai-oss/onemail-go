package convert

import (
	"archive/zip"
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/olm"
)

func ics(lines ...string) []byte {
	return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCALENDAR\r\n")
}

func parseICS(t testing.TB, data []byte) *calendar.Calendar {
	c, err := calendar.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hasCode(r item.LossReport, code item.Code) bool {
	for _, l := range r {
		if l.Code == code {
			return true
		}
	}
	return false
}

// A series keeps its instants: what is read back expands as what was written.
func TestSeriesRoundTrip(t *testing.T) {
	in := parseICS(t, ics("BEGIN:VEVENT", "UID:a", "SUMMARY:S",
		"DTSTART;TZID=America/New_York:20240226T090000", "DTEND;TZID=America/New_York:20240226T100000",
		"RRULE:FREQ=WEEKLY;COUNT=5;BYDAY=MO", "EXDATE;TZID=America/New_York:20240318T090000", "END:VEVENT"))
	m, _, err := FromICalendar(in)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := ToICalendar(m)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := out.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	// The item names its zone as Outlook does, by the Windows name, so that
	// is the TZID it gives back.
	for _, want := range []string{"DTSTART;TZID=Eastern Standard Time:20240226T090000", "FREQ=WEEKLY;COUNT=5",
		"EXDATE;TZID=Eastern Standard Time:20240318T090000", "UID:a\r\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
}

// Changed instances repeat what they take from the series only so far.
func TestRepeatedBytesLimit(t *testing.T) {
	lines := []string{"BEGIN:VEVENT", "UID:a", "DTSTART:20240101T090000Z", "DESCRIPTION:" + strings.Repeat("x", 1000),
		"RRULE:FREQ=DAILY;COUNT=50", "END:VEVENT"}
	for i := range 40 {
		at := time.Date(2024, 1, 2+i, 9, 0, 0, 0, time.UTC).Format("20060102T150405Z")
		lines = append(lines, "BEGIN:VEVENT", "UID:a", "RECURRENCE-ID:"+at, "DTSTART:"+at, "END:VEVENT")
	}
	m, report, err := FromICalendar(parseICS(t, ics(lines...)), WithLimits(Limits{MaxRepeatedBytes: 5000}))
	if err != nil {
		t.Fatal(err)
	}
	if !hasCode(report, CodeLimitExceeded) {
		t.Error("the limit is not reported")
	}
	list, _ := m.AttachmentTable()
	total := 0
	for _, a := range list {
		inner, _ := a.Message()
		s, _ := inner.String(mapi.PidTagBody)
		total += len(s)
	}
	if len(list) != 40 || total > 5000 {
		t.Errorf("%d instances repeat %d bytes", len(list), total)
	}
}

// Long series and many of them end in a report, not in unbounded work.
func TestSeriesWorkIsBounded(t *testing.T) {
	var lines []string
	for i := range 40 {
		lines = append(lines, "BEGIN:VEVENT", "UID:"+strconv.Itoa(i), "DTSTART:20240101T090000Z",
			"RRULE:FREQ=DAILY;COUNT=2000000000", "END:VEVENT")
	}
	all, err := FromICalendarAll(parseICS(t, ics(lines...)))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 40 || !hasCode(all[39].Report, CodeLimitExceeded) {
		t.Error("the work limit is not reported")
	}
	one, _ := FromICalendarAll(parseICS(t, ics(lines...)), WithLimits(Limits{MaxMessages: 2}))
	if len(one) != 2 || !hasCode(one[1].Report, CodeLimitExceeded) {
		t.Error("the item limit is not reported")
	}
}

func parseCard(t testing.TB, data []byte) *contact.Card {
	f, err := contact.Parse(data)
	if err != nil || len(f.Cards()) == 0 {
		t.Skip()
	}
	return f.Cards()[0]
}

func TestGroupAsList(t *testing.T) {
	card := parseCard(t, []byte("BEGIN:VCARD\r\nVERSION:4.0\r\nKIND:group\r\nFN:Crew\r\nMEMBER:mailto:a@example.com\r\nEND:VCARD\r\n"))
	m, report, err := FromVCard(card, WithGroupsAsLists())
	if err != nil {
		t.Fatal(err)
	}
	list, ok := m.DistributionList()
	if !ok || len(list.Members) != 1 || list.Members[0].SMTPAddress != "a@example.com" {
		t.Fatalf("not a list of one: %v %v", list, report)
	}
	out, _, err := ToVCard(m, WithVCardVersion(contact.Version40))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Cards()[0].Members(); len(got) != 1 || got[0] != "mailto:a@example.com" {
		t.Errorf("members %v", got)
	}
}

func FuzzFromICalendar(f *testing.F) {
	f.Add(ics("METHOD:REQUEST", "BEGIN:VEVENT", "UID:a", "DTSTART;TZID=Europe/Berlin:20240402T100000", "DURATION:P1D",
		"RRULE:FREQ=MONTHLY;BYDAY=-1MO;UNTIL=20250101T000000Z", "EXDATE:20240429T080000Z", "RDATE:20240430T080000Z",
		"ORGANIZER:mailto:a@example.com", "ATTENDEE;PARTSTAT=ACCEPTED:mailto:b@example.com",
		"BEGIN:VALARM", "TRIGGER:-PT5M", "END:VALARM", "END:VEVENT", "BEGIN:VEVENT", "UID:a",
		"RECURRENCE-ID:20240527T080000Z", "DTSTART:20240527T090000Z", "END:VEVENT"))
	f.Add(ics("BEGIN:VTODO", "UID:t", "DTSTART;VALUE=DATE:20240101", "RRULE:FREQ=YEARLY;COUNT=3", "COMPLETED:20240101T000000Z", "END:VTODO"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := calendar.Parse(data)
		if err != nil {
			return
		}
		all, err := FromICalendarAll(c, WithLimits(Limits{MaxMessages: 8}))
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all {
			if _, _, err := ToICalendar(x.Item); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func FuzzFromVCard(f *testing.F) {
	f.Add([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\nN:B;A;;;\r\nTEL;TYPE=work,fax,pref:1\r\nADR;TYPE=pref:;e;s;c;r;p;n\r\nEMAIL:a@example.com\r\nBDAY:1990-01-02T03:04:05Z\r\nPHOTO;ENCODING=b:/9j/4AAQ\r\nKEY;ENCODING=b:MIIAAA==\r\nORG:a;b;c\r\nEND:VCARD\r\n"))
	f.Add([]byte("BEGIN:VCARD\nVERSION:4.0\nKIND:group\nMEMBER:mailto:a@example.com\nGENDER:F;x\nEND:VCARD\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		card := parseCard(t, data)
		for _, opts := range [][]Option{nil, {WithGroupsAsLists()}} {
			m, _, err := FromVCard(card, opts...)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := ToVCard(m, WithVCardVersion(contact.Version40)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := ToVCard(m); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// FuzzOLMRecords converts records of any content.
func FuzzOLMRecords(f *testing.F) {
	f.Add(`<appointment><OPFCalendarEventCopyStartTime>2024-01-01T09:00:00</OPFCalendarEventCopyStartTime><OPFCalendarEventGetStartTimeZoneICSData>BEGIN:VCALENDAR
BEGIN:VTIMEZONE
TZID:x
END:VTIMEZONE
END:VCALENDAR</OPFCalendarEventGetStartTimeZoneICSData></appointment>`)
	f.Add(`<contact><OPFContactCopyFirstName>A</OPFContactCopyFirstName><OPFContactCopyBirthday>2000-01-01T00:00:00</OPFContactCopyBirthday></contact>`)
	f.Add(`<group><OPFGroupCopyMemberList><emailAddress OPFContactEmailAddressAddress="a@example.com"/></OPFGroupCopyMemberList></group>`)
	f.Add(`<task><OPFTaskCopyRecurrence><OPFRecurrencePattern><OPFRecurrencePatternType>OPFRecurrencePatternWeekly</OPFRecurrencePatternType></OPFRecurrencePattern></OPFTaskCopyRecurrence></task>`)
	f.Add(`<note><OPFNoteCopyText>t</OPFNoteCopyText></note>`)
	f.Fuzz(func(t *testing.T, record string) {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("Local/x.xml")
		_, _ = w.Write([]byte("<r>" + record + "</r>"))
		_ = z.Close()
		a, err := olm.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			return
		}
		for it, err := range a.Messages() {
			if err != nil {
				return
			}
			if _, _, err := OLMToICalendar(it); err != nil {
				t.Fatal(err)
			}
			if _, _, err := OLMToVCard(it); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestRecurrenceReport(t *testing.T) {
	for _, c := range []struct {
		rule string
		code item.Code
	}{
		// The rule moves the series off the time it starts at.
		{"FREQ=WEEKLY;COUNT=5;BYHOUR=10", CodeAmbiguousFirstInstance},
		// The fifteenth of every month, every other year: no such pattern.
		{"FREQ=YEARLY;INTERVAL=2;BYMONTHDAY=15;COUNT=3", CodeRecurrenceNotMapped},
	} {
		_, report, err := FromICalendar(parseICS(t, ics("BEGIN:VEVENT", "UID:a",
			"DTSTART:20240415T090000Z", "RRULE:"+c.rule, "END:VEVENT")))
		if err != nil {
			t.Fatal(err)
		}
		if !hasCode(report, c.code) {
			t.Errorf("%s: no %s in %v", c.rule, c.code, report)
		}
	}
}
