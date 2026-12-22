package convert_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

func write(t testing.TB, m *mapi.Message, opts ...convert.Option) (string, item.LossReport) {
	t.Helper()
	cal, report, err := convert.ToICalendar(m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := cal.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(out.String(), "\r\n ", ""), report
}

func message(props ...mapi.Property) *mapi.Message {
	m := mapi.NewMessage()
	for _, p := range props {
		m.Props.Set(p)
	}
	return m
}

func has(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(got, l+"\r\n") {
			t.Errorf("no line %q in\n%s", l, got)
		}
	}
}

// weekly is a Monday series of four weeks from 2024-03-04 at 09:00, one hour
// long, in a zone an hour east of UTC with European daylight time. The second
// instance is deleted and the third is moved to 14:00.
func weekly(t testing.TB) *mapi.Message {
	day := func(d int) mapi.Minutes { return mapi.MinutesOf(time.Date(2024, 3, d, 0, 0, 0, 0, time.UTC)) }
	rec := &mapi.AppointmentRecurrence{
		Pattern: mapi.RecurrencePattern{
			ReaderVersion: 0x3004, WriterVersion: 0x3004, Frequency: mapi.FrequencyWeekly, PatternType: mapi.PatternWeek,
			Period: 1, Weekdays: 2, FirstDayOfWeek: 1, EndType: mapi.EndByCount, OccurrenceCount: 4,
			DeletedDates: []mapi.Minutes{day(11), day(18)}, ModifiedDates: []mapi.Minutes{day(18)},
			StartDate: day(4), EndDate: day(25),
		},
		ReaderVersion2: 0x3006, WriterVersion2: 0x3009, StartTimeOffset: 540, EndTimeOffset: 600,
		Exceptions: []mapi.Exception{{OriginalStart: day(18) + 540, Start: day(18) + 840, End: day(18) + 900,
			Overrides: mapi.OverrideSubject, Subject: "Moved"}},
	}
	blob, err := rec.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	zone, err := (&mapi.TimeZoneStruct{Rule: mapi.TimeZoneRule{
		Bias: -60, DaylightBias: -60,
		StandardDate: mapi.SystemTime{Month: 10, Day: 5, Hour: 3},
		DaylightDate: mapi.SystemTime{Month: 3, Day: 5, Hour: 2},
	}}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return message(
		mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"),
		mapi.String(mapi.PidTagSubject, "Review"),
		mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2024, 3, 4, 8, 0, 0, 0, time.UTC)),
		mapi.Time(mapi.PidLidAppointmentEndWhole, time.Date(2024, 3, 4, 9, 0, 0, 0, time.UTC)),
		mapi.String(mapi.PidLidTimeZoneDescription, "Central Europe"),
		mapi.Binary(mapi.PidLidTimeZoneStruct, zone),
		mapi.Binary(mapi.PidLidAppointmentRecur, blob),
	)
}

func TestSeries(t *testing.T) {
	got, _ := write(t, weekly(t))
	has(t, got,
		"TZID:Central Europe",
		"RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10",
		"RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3",
		"DTSTART;TZID=Central Europe:20240304T090000",
		"RRULE:FREQ=WEEKLY;COUNT=4;BYDAY=MO;WKST=MO",
		"EXDATE;TZID=Central Europe:20240311T090000",
		"RECURRENCE-ID;TZID=Central Europe:20240318T090000",
		"DTSTART;TZID=Central Europe:20240318T140000",
		"SUMMARY:Moved",
	)
	if n := strings.Count(got, "BEGIN:VEVENT"); n != 2 {
		t.Errorf("%d events", n)
	}
}

func TestSeriesRepeatLimit(t *testing.T) {
	m := weekly(t)
	m.Props.Set(mapi.String(mapi.PidTagBody, strings.Repeat("a", 100)))
	got, report := write(t, m, convert.WithLimits(convert.Limits{MaxRepeatedBytes: 10}))
	if n := strings.Count(got, "DESCRIPTION:aaa"); n != 1 {
		t.Errorf("description written %d times", n)
	}
	if !slices.ContainsFunc(report, func(l item.Loss) bool { return l.Code == convert.CodeLimitExceeded }) {
		t.Error("the cut is not reported")
	}
}

func TestMeetingRequest(t *testing.T) {
	m := message(
		mapi.String(mapi.PidTagMessageClass, "IPM.Schedule.Meeting.Request"),
		mapi.String(mapi.PidTagSentRepresentingName, "Alice"),
		mapi.String(mapi.PidTagSentRepresentingAddressType, "SMTP"),
		mapi.String(mapi.PidTagSentRepresentingEmailAddress, "alice@example.com"),
		mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2024, 4, 2, 8, 0, 0, 0, time.UTC)),
		mapi.Bool(mapi.PidTagResponseRequested, true),
		mapi.String(mapi.PidLidLocation, "Room 1; east\x00\x07"),
		mapi.String(mapi.PropertyName{Set: mapi.PSPublicStrings, Name: "Colour"}, "private"),
	)
	m.AddRecipient(mapi.NewRecipient(
		mapi.Int32(mapi.PidTagRecipientType, 2),
		mapi.String(mapi.PidTagDisplayName, "Bob, B."),
		mapi.String(mapi.PidTagAddressType, "SMTP"),
		mapi.String(mapi.PidTagEmailAddress, "bob@example.net"),
		mapi.Int32(mapi.PidTagRecipientTrackStatus, 3),
	))
	got, report := write(t, m)
	has(t, got,
		"METHOD:REQUEST",
		"ORGANIZER;CN=Alice:mailto:alice@example.com",
		`ATTENDEE;CN="Bob, B.";ROLE=OPT-PARTICIPANT;PARTSTAT=ACCEPTED;RSVP=TRUE:mailto:bob@example.net`,
		"DTSTART:20240402T080000Z",
		"DTSTAMP:20240402T080000Z",
		`LOCATION:Room 1\; east`,
	)
	want := item.Loss{Family: item.FamilyMAPI, Name: "{00020329-0000-0000-c000-000000000046}/\"Colour\"", Kind: item.LossDropped, Code: "no-ical-mapping"}
	if !slices.ContainsFunc(report, func(l item.Loss) bool { l.Reason = ""; return l == want }) {
		t.Errorf("the property without a mapping is not reported: %v", report)
	}
	if !report.ContentLoss() {
		t.Error("no content loss")
	}
}

func TestTask(t *testing.T) {
	got, report := write(t, message(
		mapi.String(mapi.PidTagMessageClass, "IPM.Task"),
		mapi.String(mapi.PidTagSubject, "File"),
		mapi.Time(mapi.PidLidTaskDueDate, time.Date(2024, 4, 5, 0, 0, 0, 0, time.UTC)),
		mapi.Int32(mapi.PidLidTaskStatus, 3),
	))
	has(t, got, "BEGIN:VTODO", "DUE;VALUE=DATE:20240405", "STATUS:IN-PROCESS")
	if !slices.ContainsFunc(report, func(l item.Loss) bool { return l.Code == "task-status-weakened" }) {
		t.Error("a waiting task is not reported")
	}
}

func TestNotACalendarItem(t *testing.T) {
	got, report := write(t, message(mapi.String(mapi.PidTagMessageClass, "IPM.Note")), convert.WithProductID("-//x//y"))
	has(t, got, "PRODID:-//x//y")
	if strings.Contains(got, "BEGIN:V"+"EVENT") || len(report) != 1 || report[0].Code != convert.CodeMessageClassNotCarried {
		t.Errorf("%v\n%s", report, got)
	}
}

// FuzzToICalendar gives the structures of a calendar item arbitrary bytes.
func FuzzToICalendar(f *testing.F) {
	m := weekly(f)
	rec, _ := m.Binary(mapi.PidLidAppointmentRecur)
	zone, _ := m.Binary(mapi.PidLidTimeZoneStruct)
	definition, _ := (&mapi.TimeZoneDefinition{KeyName: "Z", Rules: []mapi.TimeZoneRule{{Year: 2007, Bias: 300,
		StandardDate: mapi.SystemTime{Month: 11, Day: 1, Hour: 2}, DaylightDate: mapi.SystemTime{Month: 3, Day: 2, Hour: 2}}}}).MarshalBinary()
	f.Add("IPM.Appointment", rec, zone, definition, rec[:40], "s\r\nX:y")
	f.Add("IPM.Task", rec[:50], zone, definition, []byte{}, "")
	f.Fuzz(func(t *testing.T, class string, rec, zone, definition, id []byte, s string) {
		m := message(
			mapi.String(mapi.PidTagMessageClass, class),
			mapi.String(mapi.PidTagSubject, s),
			mapi.Binary(mapi.PidLidAppointmentRecur, rec),
			mapi.Binary(mapi.PidLidTaskRecurrence, rec),
			mapi.Binary(mapi.PidLidTimeZoneStruct, zone),
			mapi.Binary(mapi.PidLidAppointmentTimeZoneDefinitionRecur, definition),
			mapi.Binary(mapi.PidLidGlobalObjectId, id),
			mapi.String(mapi.PidLidTimeZoneDescription, s),
			mapi.String(mapi.PidTagBody, s),
			mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2024, 3, 4, 8, 0, 0, 0, time.UTC)),
			mapi.Time(mapi.PidLidTaskStartDate, time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)),
		)
		got, _ := write(t, m)
		if n, e := strings.Count(got, "\r\nBEGIN:"), strings.Count(got, "\r\nEND:"); n+1 != e {
			t.Fatalf("%d BEGIN after the first, %d END", n, e)
		}
	})
}
