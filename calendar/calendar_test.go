package calendar_test

import (
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/item"
)

func expand(t *testing.T, event string, opts ...calendar.Option) (starts []string, codes []item.Code) {
	t.Helper()
	cal, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\n" + event + "END:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	x := cal.Expand(opts...)
	for o := range x.All() {
		starts = append(starts, o.Start.String())
		if len(starts) == 8 {
			break
		}
	}
	for _, d := range x.Defects() {
		codes = append(codes, d.Code)
	}
	return starts, codes
}

func TestRules(t *testing.T) {
	for _, c := range []struct{ rule, want string }{
		// RFC 5545 section 3.8.5.3 examples.
		{"DTSTART:19970902T090000\r\nRRULE:FREQ=DAILY;COUNT=3", "19970902T090000 19970903T090000 19970904T090000"},
		{"DTSTART:19970805T090000\r\nRRULE:FREQ=WEEKLY;INTERVAL=2;COUNT=4;BYDAY=TU,SU;WKST=MO", "19970805T090000 19970810T090000 19970819T090000 19970824T090000"},
		{"DTSTART:19970805T090000\r\nRRULE:FREQ=WEEKLY;INTERVAL=2;COUNT=4;BYDAY=TU,SU;WKST=SU", "19970805T090000 19970817T090000 19970819T090000 19970831T090000"},
		{"DTSTART:19970929T090000\r\nRRULE:FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2;COUNT=3", "19970929T090000 19971030T090000 19971127T090000"},
		{"DTSTART:19970512T090000\r\nRRULE:FREQ=YEARLY;BYWEEKNO=20;BYDAY=MO;COUNT=3", "19970512T090000 19980511T090000 19990517T090000"},
		{"DTSTART:19970902T090000\r\nRRULE:FREQ=MINUTELY;INTERVAL=90;COUNT=3", "19970902T090000 19970902T103000 19970902T120000"},
		{"DTSTART:20070115T090000\r\nRRULE:FREQ=MONTHLY;BYMONTHDAY=15,30;COUNT=5", "20070115T090000 20070130T090000 20070215T090000 20070315T090000 20070330T090000"},
		// A sub-daily rule must reach a distant month without spending its allowance.
		{"DTSTART:20260101T000000\r\nRRULE:FREQ=SECONDLY;BYMONTH=6;COUNT=2", "20260101T000000 20260601T000000"},
	} {
		starts, _ := expand(t, c.rule+"\r\n")
		if got := strings.Join(starts, " "); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.rule, got, c.want)
		}
	}
}

// Rules that never match, and rules built to cost as much as they can, end.
func TestHostileRulesEnd(t *testing.T) {
	all := func(a, b int) string {
		var s []string
		for i := a; i <= b; i++ {
			s = append(s, itoa(i))
		}
		return strings.Join(s, ",")
	}
	rules := 1000
	if testing.Short() {
		rules = 10
	}
	many := func(rule string) string { return strings.Repeat("RRULE:"+rule+"\r\n", rules) }
	start := time.Now()
	for _, event := range []string{
		many("FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30"),
		many("FREQ=YEARLY;BYYEARDAY=" + all(1, 366) + ";BYMONTHDAY=31;BYMONTH=2"),
		many("FREQ=YEARLY;BYDAY=53MO;BYMONTH=1;BYHOUR=" + all(0, 23) + ";BYMINUTE=" + all(0, 59) + ";BYSECOND=" + all(0, 59)),
		"RRULE:FREQ=YEARLY;BYHOUR=" + all(0, 23) + ";BYMINUTE=" + all(0, 59) + ";BYSECOND=" + all(0, 59) + ";BYSETPOS=-1\r\n",
		"RRULE:FREQ=SECONDLY\r\nEXRULE:FREQ=SECONDLY\r\n",
		"RRULE:FREQ=SECONDLY;COUNT=2000000000\r\nRECURRENCE-ID:20260101T000000\r\n",
	} {
		expand(t, "DTSTART:20260101T000000\r\n"+event, calendar.Between(
			time.Date(9000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(9001, 1, 1, 0, 0, 0, 0, time.UTC)))
		expand(t, "DTSTART:20260101T000000\r\n"+event)
	}
	// An exclusion rule far denser than its series, and rules whose first
	// period is almost wholly before the start.
	expand(t, "DTSTART:20260101T000000\r\nRRULE:FREQ=YEARLY\r\nEXRULE:FREQ=SECONDLY;BYSECOND=30\r\n")
	expand(t, "DTSTART:20261231T235959\r\n"+many("FREQ=YEARLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYHOUR="+all(0, 23)+";BYMINUTE="+all(0, 59)+";BYSECOND="+all(0, 59)))
	// A VTIMEZONE whose rules never produce a change.
	zone := "BEGIN:VTIMEZONE\r\nTZID:Z\r\nBEGIN:STANDARD\r\nDTSTART:19700101T000000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0100\r\n" +
		many("FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30") + "END:STANDARD\r\nEND:VTIMEZONE\r\n"
	expand(t, "DTSTART;TZID=Z:20260101T000000\r\nRRULE:FREQ=DAILY\r\nEND:VEVENT\r\n"+zone+"BEGIN:VEVENT\r\n")
	if d := time.Since(start); d > 2*time.Minute {
		t.Errorf("took %v", d)
	}
}

// An override moving a long series far back must not hold it all in memory or
// lose the order of the near ones.
func TestFutureOverrideOrder(t *testing.T) {
	starts, _ := expand(t, "DTSTART:20260105T090000\r\nRRULE:FREQ=DAILY;COUNT=6\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:1\r\n"+
		"RECURRENCE-ID;RANGE=THISANDFUTURE:20260108T090000\r\nDTSTART:20260105T100000\r\n")
	want := "20260105T090000 20260105T100000 20260106T090000 20260106T100000 20260107T090000 20260107T100000"
	if got := strings.Join(starts, " "); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Instances moved past a clock change stay in the order of their instants.
func TestSkippedHourOrder(t *testing.T) {
	if _, err := time.LoadLocation("Europe/Berlin"); err != nil {
		t.Skip("no zone database")
	}
	cal, _ := calendar.Parse([]byte("BEGIN:VEVENT\r\nDTSTART;TZID=Europe/Berlin:20260329T015000\r\nRRULE:FREQ=MINUTELY;INTERVAL=20;COUNT=9\r\nEND:VEVENT\r\n"))
	var last time.Time
	n := 0
	for o := range cal.Expand().All() {
		if o.StartUTC.Before(last) {
			t.Errorf("%v after %v", o.StartUTC, last)
		}
		last, n = o.StartUTC, n+1
	}
	if n != 9 {
		t.Errorf("%d occurrences", n)
	}
}

func TestItemView(t *testing.T) {
	cal, _ := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VTODO\r\nSUMMARY:t\r\nDTSTAMP:20260101T000000Z\r\nORGANIZER;CN=O:mailto:o@example.com\r\n" +
		"ATTENDEE:mailto:a@example.com\r\nATTENDEE;ROLE=OPT-PARTICIPANT:mailto:b@example.com\r\nDESCRIPTION:d\r\nATTACH;ENCODING=BASE64;VALUE=BINARY:aGk=\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"))
	var it item.Item = cal.Calendars()[0]
	subject, _ := it.Subject()
	body, _ := it.TextBody()
	text, _ := body.Text()
	attached, _ := it.Attachments()
	sent, ok := it.Sent()
	if it.Kind() != item.KindTask || subject != "t" || text != "d" || len(attached) != 1 || !ok || !sent.ZoneKnown ||
		it.From()[0].Addr != "o@example.com" || it.To()[0].Addr != "a@example.com" || it.Cc()[0].Addr != "b@example.com" {
		t.Errorf("unexpected view: %v %q %q %d %v %v %v %v", it.Kind(), subject, text, len(attached), sent, it.From(), it.To(), it.Cc())
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + itoa(i%10)
}

func FuzzExpand(f *testing.F) {
	f.Add("DTSTART;TZID=Z:20260101T000000\r\nRRULE:FREQ=MONTHLY;BYDAY=-1FR;BYSETPOS=1\r\nEXDATE:20260101\r\nRDATE;VALUE=PERIOD:20260101T000000Z/PT1H\r\n", "FREQ=YEARLY;BYWEEKNO=53")
	f.Fuzz(func(t *testing.T, event, rule string) {
		cal, _ := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VTIMEZONE\r\nTZID:Z\r\nBEGIN:DAYLIGHT\r\nDTSTART:19700301T020000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nRRULE:" + rule +
			"\r\nEND:DAYLIGHT\r\nEND:VTIMEZONE\r\nBEGIN:VEVENT\r\nUID:1\r\n" + event + "RRULE:" + rule + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
		x := cal.Expand(calendar.WithExpandLimits(calendar.ExpandLimits{MaxOccurrences: 50, MaxIterationsWithoutHit: 200, MaxInstancesScanned: 2000}))
		for range x.All() {
		}
	})
}
