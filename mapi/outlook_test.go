package mapi

import (
	"bytes"
	"testing"
	"time"

	"recursiveai.org/go/onemail/rtf"
)

func date(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

// A US Pacific zone: daylight time from the second Sunday of March to the
// first Sunday of November.
var pacific = TimeZoneRule{Flags: 2, Year: 2007, Bias: 480, DaylightBias: -60,
	StandardDate: SystemTime{Month: 11, Day: 1, Hour: 2}, DaylightDate: SystemTime{Month: 3, Day: 2, Hour: 2}}

func series() *AppointmentRecurrence {
	start := MinutesOf(date(2021, 4, 5, 0))
	p := RecurrencePattern{ReaderVersion: 0x3004, WriterVersion: 0x3004, Frequency: FrequencyWeekly,
		PatternType: PatternWeek, Period: 1, Weekdays: 2, EndType: EndByCount, OccurrenceCount: 3,
		StartDate: start, EndDate: start + 14*1440}
	p.FirstDateTime = p.FirstDateTimeFor(start.Time())
	moved := start + 7*1440
	p.DeletedDates, p.ModifiedDates = []Minutes{moved, start + 14*1440}, []Minutes{moved + 1440}
	return &AppointmentRecurrence{Pattern: p, ReaderVersion2: 0x3006, WriterVersion2: 0x3009,
		StartTimeOffset: 600, EndTimeOffset: 660,
		Exceptions: []Exception{{Start: moved + 1440 + 600, End: moved + 1440 + 660, OriginalStart: moved + 600,
			Overrides: OverrideSubject | OverrideLocation, Subject: "Ünï 会", Location: "B"}}}
}

func TestRecurrence(t *testing.T) {
	b, _ := series().MarshalBinary()
	r, defects := ParseAppointmentRecurrence(b)
	if len(defects) != 0 || r.Exceptions[0].Subject != "Ünï 会" {
		t.Fatal(r, defects)
	}
	if again, _ := r.MarshalBinary(); !bytes.Equal(again, b) {
		t.Errorf("rewritten\n%x\n%x", again, b)
	}
	r.Exceptions[0].Subject = "new"
	changed, _ := r.MarshalBinary()
	if x, _ := ParseAppointmentRecurrence(changed); x.Exceptions[0].Subject != "new" || x.Exceptions[0].Location != "B" {
		t.Error("edited", x.Exceptions[0])
	}
	for n := range len(b) {
		if _, d := ParseAppointmentRecurrence(b[:n]); len(d) == 0 {
			t.Fatalf("cut to %d bytes: no defect", n)
		}
	}
	var days []int
	for d := range r.Pattern.Days() {
		days = append(days, d.Day())
	}
	if len(days) != 3 || days[0] != 5 || days[2] != 19 {
		t.Error("days", days)
	}
	r.Pattern.Period = 1<<32 - 1
	if _, ok := r.Pattern.FirstDay(); ok {
		t.Error("an impossible period gave days")
	}
}

func TestAppointment(t *testing.T) {
	zone, _ := (&TimeZoneDefinition{KeyName: "Pacific", Rules: []TimeZoneRule{pacific}}).MarshalBinary()
	rec, _ := series().MarshalBinary()
	m := NewMessage()
	m.Props.Add(String(PidTagMessageClass, "IPM.Appointment"),
		Time(PidLidAppointmentStartWhole, date(2021, 4, 5, 17)), Time(PidLidAppointmentEndWhole, date(2021, 4, 5, 18)),
		Binary(PidLidAppointmentRecur, rec), Binary(PidLidAppointmentTimeZoneDefinitionRecur, zone))
	a, ok := m.Appointment()
	if !ok || a.StartLocal != date(2021, 4, 5, 10) || a.TimeZone.ID != "Pacific" {
		t.Fatal(a, ok)
	}
	if len(a.DeletedInstances) != 1 || a.DeletedInstances[0] != date(2021, 4, 19, 0) {
		t.Error("deleted", a.DeletedInstances)
	}
	if len(a.Defects) != 1 || a.Defects[0].Code != DefectExceptionWithoutAttachment {
		t.Error("defects", a.Defects)
	}
	// The exception's message is paired by the start its attachment gives.
	inner := NewMessage()
	inner.Props.Add(String(PidTagMessageClass, "IPM.OLE.CLASS.{00061055-0000-0000-C000-000000000046}"))
	m.AddAttachment(NewAttachment(Time(PidTagExceptionStartTime, date(2021, 4, 13, 10)))).SetMessage(inner)
	if a, _ := m.Appointment(); a.Exceptions[0].Message != inner || len(a.Defects) != 0 {
		t.Error("message", a.Exceptions, a.Defects)
	}
}

func TestZoneOffsets(t *testing.T) {
	south := pacific
	south.Bias = -600
	south.StandardDate.Month, south.DaylightDate.Month = 4, 10
	for _, c := range []struct {
		rule TimeZoneRule
		at   time.Time
		want time.Duration
	}{
		{pacific, date(2021, 3, 14, 9), -8 * time.Hour},
		{pacific, date(2021, 3, 14, 10), -7 * time.Hour},
		{pacific, date(2021, 11, 7, 9), -8 * time.Hour},
		{south, date(2021, 1, 1, 0), 11 * time.Hour},
		{south, date(2021, 7, 1, 0), 10 * time.Hour},
	} {
		z := newTimeZone("z", nil, []TimeZoneRule{c.rule}, c.rule)
		if got := z.Offset(c.at); got != c.want {
			t.Errorf("%v: %v, want %v", c.at, got, c.want)
		}
	}
}

func TestDistributionList(t *testing.T) {
	for _, n := range []int{2, 400} { // 400 members need the stream.
		members := make([]ListMember, n)
		for i := range members {
			members[i] = ListMember{Name: "A", AddressType: "SMTP", Address: "a@example.com"}
		}
		m := NewDistributionList("team", members)
		_, stream := m.Binary(PidLidDistributionListStream)
		d, _ := m.DistributionList()
		if stream != (n > 2) || len(d.Members) != n || d.Members[n-1].SMTPAddress != "a@example.com" {
			t.Fatal(n, stream, len(d.Members))
		}
	}
}

func TestRTFBodies(t *testing.T) {
	for _, c := range []struct {
		document   []byte
		text, html string
	}{
		{rtf.EncapsulateText("plain words"), "plain words", ""},
		{rtf.EncapsulateHTML("<p>marked</p>"), "", "<p>marked</p>"},
		{[]byte(`{\rtf1\ansi written}`), "", "written"},
	} {
		m := NewMessage()
		m.Props.Add(Binary(PidTagRtfCompressed, rtf.Compress(c.document)))
		r, err := m.RTFBody()
		if err != nil || r == nil {
			t.Fatal("rtf", err)
		}
		if got, _ := r.Text(); got != string(c.document) {
			t.Error("rtf", got)
		}
		for _, x := range []struct {
			name, want string
			get        func() (string, error)
		}{{"text", c.text, func() (string, error) {
			b, err := m.TextBody()
			if b == nil {
				return "", err
			}
			return b.Text()
		}}, {"html", c.html, func() (string, error) {
			b, err := m.HTMLBody()
			if b == nil {
				return "", err
			}
			return b.Text()
		}}} {
			got, err := x.get()
			if err != nil || (x.want == "") != (got == "") || !bytes.Contains([]byte(got), []byte(x.want)) {
				t.Errorf("%s of %q: %q, %v", x.name, c.document, got, err)
			}
		}
	}
}

func FuzzRecurrence(f *testing.F) {
	b, _ := series().MarshalBinary()
	f.Add(b)
	f.Add(b[:50])
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		if r, d := ParseAppointmentRecurrence(b); r != nil {
			again := r.Append(nil)
			if len(d) == 0 && !bytes.Equal(again, b) {
				t.Fatalf("rewritten\n%x\n%x", again, b)
			}
			walk(&r.Pattern)
		}
		if p, d := ParseRecurrencePattern(b); p != nil {
			if again, _ := p.MarshalBinary(); len(d) == 0 && !bytes.Equal(again, b) {
				t.Fatalf("rewritten pattern\n%x\n%x", again, b)
			}
		}
	})
}

func walk(p *RecurrencePattern) {
	n := 0
	for range p.Days() {
		if n++; n > 50 {
			break
		}
	}
	p.Allows(date(2021, 1, 1, 0))
	p.FirstDateTimeFor(date(2021, 1, 1, 0))
	// UNTIL walks the whole series.
	if p.EndType != EndByDate {
		p.RRule(time.Hour)
	}
}

func FuzzTimeZone(f *testing.F) {
	b, _ := (&TimeZoneDefinition{KeyName: "z", Rules: []TimeZoneRule{pacific}}).MarshalBinary()
	f.Add(b)
	s, _ := (&TimeZoneStruct{Rule: pacific}).MarshalBinary()
	f.Add(s)
	f.Fuzz(func(t *testing.T, b []byte) {
		if z, d := ParseTimeZoneDefinition(b); z != nil {
			if again, _ := z.MarshalBinary(); len(d) == 0 && !bytes.Equal(again, b) {
				t.Fatalf("rewritten\n%x\n%x", again, b)
			}
			if r, ok := z.Effective(); ok {
				newTimeZone("", z, z.Rules, r).Offset(date(2021, 1, 1, 0))
			}
		}
		if s, d := ParseTimeZoneStruct(b); s != nil {
			if again, _ := s.MarshalBinary(); len(d) == 0 && !bytes.Equal(again, b) {
				t.Fatalf("rewritten struct\n%x\n%x", again, b)
			}
			newTimeZone("", nil, []TimeZoneRule{s.Rule}, s.Rule).Offset(date(2021, 6, 1, 0))
		}
	})
}

// FuzzNamedProperties gives every view named and tagged properties of any type
// and content.
func FuzzNamedProperties(f *testing.F) {
	rec, _ := series().MarshalBinary()
	classes := []string{"IPM.Appointment", "IPM.Task", "IPM.Contact", "IPM.DistList", "IPM.StickyNote", "IPM.Activity"}
	keys := []Key{PidLidAppointmentRecur, PidLidTimeZoneStruct, PidLidAppointmentTimeZoneDefinitionRecur,
		PidLidTaskRecurrence, PidLidDistributionListStream, PidLidDistributionListMembers,
		PidLidDistributionListOneOffMembers, PidLidAppointmentStartWhole, PidLidEmail1EmailAddress, PidNameKeywords,
		PidTagRtfCompressed, PidTagReplyRecipientEntries, PidTagTransportMessageHeaders, PidTagSubject,
		PidTagUserX509Certificate, PidTagBirthday}
	types := []PropType{TypeBinary, TypeUnicode, TypeString8, TypeTime, TypeInt32, TypeMulti | TypeBinary,
		TypeMulti | TypeUnicode, TypeBoolean, TypeFloat64}
	f.Add(uint8(0), uint8(0), uint8(0), rec)
	f.Add(uint8(3), uint8(5), uint8(5), OneOff{Name: "n"}.EntryID())
	f.Fuzz(func(t *testing.T, class, key, kind uint8, value []byte) {
		m := NewMessage()
		m.Props.Add(String(PidTagMessageClass, classes[int(class)%len(classes)]))
		for i := range 3 {
			m.Props.Add(NewProperty(keys[(int(key)+i*5)%len(keys)], types[(int(kind)+i)%len(types)], value))
		}
		m.Appointment()
		m.Task()
		m.Contact()
		m.DistributionList()
		m.Note()
		m.Journal()
		m.Kind()
		m.Subject()
		m.From()
		m.ReplyTo()
		m.References()
		m.TextBody()
		m.HTMLBody()
		m.RTFBody()
		m.Defects()
	})
}
