package bench_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	ics "github.com/arran4/golang-ical"
	goical "github.com/emersion/go-ical"
	govcard "github.com/emersion/go-vcard"
	salt "github.com/saltfishpr/ical"
	"github.com/teambition/rrule-go"
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
)

// --- ICS

type event struct {
	UID, Summary, Description, Location string
	Start, End                          string // wall clock, as written
	Attendees                           []string
}

const wall = "20060102T150405"

func events(n int) []event {
	r := rng(7)
	out := make([]event, n)
	for i := range out {
		start := time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC).Add(time.Duration(i) * 7 * time.Hour)
		out[i] = event{
			UID:         fmt.Sprintf("event-%d@example.org", i),
			Summary:     sentence(r, 5),
			Description: sentence(r, 30) + "; with, punctuation\nand a second line",
			Location:    "Room " + sentence(r, 2),
			Start:       start.Format(wall) + "Z",
			End:         start.Add(time.Hour).Format(wall) + "Z",
			Attendees:   []string{"mailto:ada@example.com", "mailto:grace@example.org"},
		}
	}
	return out
}

var icsEscaper = strings.NewReplacer("\\", "\\\\", ";", "\\;", ",", "\\,", "\n", "\\n")

// fold writes one content line, folded at 75 octets between characters.
func fold(b *strings.Builder, line string) {
	for len(line) > 75 {
		n := 75
		for line[n]&0xC0 == 0x80 {
			n--
		}
		b.WriteString(line[:n] + "\r\n")
		line = " " + line[n:]
	}
	b.WriteString(line + "\r\n")
}

func icsFile(list []event) []byte {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//example//bench//EN\r\n")
	for _, e := range list {
		b.WriteString("BEGIN:VEVENT\r\n")
		fold(&b, "UID:"+e.UID)
		fold(&b, "DTSTAMP:20260101T000000Z")
		fold(&b, "DTSTART:"+e.Start)
		fold(&b, "DTEND:"+e.End)
		fold(&b, "SUMMARY:"+icsEscaper.Replace(e.Summary))
		fold(&b, "DESCRIPTION:"+icsEscaper.Replace(e.Description))
		fold(&b, "LOCATION:"+icsEscaper.Replace(e.Location))
		for _, a := range e.Attendees {
			fold(&b, `ATTENDEE;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;CN="Someone Example":`+a)
		}
		b.WriteString("BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:Reminder\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	return []byte(b.String())
}

func icsOurs(data []byte) ([]event, error) {
	c, err := calendar.Parse(data)
	if err != nil {
		return nil, err
	}
	var out []event
	for _, e := range c.Events() {
		g := event{
			UID: e.UID(), Summary: e.Summary(), Description: e.Description(), Location: e.Location(),
			Start: e.Start().String(), End: e.End().String(),
		}
		for _, a := range e.Attendees() {
			g.Attendees = append(g.Attendees, a.Address)
		}
		out = append(out, g)
	}
	return out, nil
}

func icsGolangIcal(data []byte) ([]event, error) {
	c, err := ics.ParseCalendar(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var out []event
	for _, e := range c.Events() {
		get := func(p ics.ComponentProperty) string {
			if v := e.GetProperty(p); v != nil {
				return v.Value
			}
			return ""
		}
		g := event{
			UID: e.Id(), Summary: get(ics.ComponentPropertySummary), Description: get(ics.ComponentPropertyDescription),
			Location: get(ics.ComponentPropertyLocation), Start: get(ics.ComponentPropertyDtStart), End: get(ics.ComponentPropertyDtEnd),
		}
		for _, a := range e.Attendees() {
			g.Attendees = append(g.Attendees, a.Value)
		}
		out = append(out, g)
	}
	return out, nil
}

func icsGoIcal(data []byte) ([]event, error) {
	c, err := goical.NewDecoder(bytes.NewReader(data)).Decode()
	if err != nil {
		return nil, err
	}
	var out []event
	for _, e := range c.Events() {
		var g event
		var errs [6]error
		g.UID, errs[0] = e.Props.Text(goical.PropUID)
		g.Summary, errs[1] = e.Props.Text(goical.PropSummary)
		g.Description, errs[2] = e.Props.Text(goical.PropDescription)
		g.Location, errs[3] = e.Props.Text(goical.PropLocation)
		start, err4 := e.Props.DateTime(goical.PropDateTimeStart, time.UTC)
		end, err5 := e.Props.DateTime(goical.PropDateTimeEnd, time.UTC)
		errs[4], errs[5] = err4, err5
		if err := errors.Join(errs[:]...); err != nil {
			return nil, err
		}
		g.Start, g.End = start.Format(wall)+"Z", end.Format(wall)+"Z"
		for _, a := range e.Props.Values(goical.PropAttendee) {
			g.Attendees = append(g.Attendees, a.Value)
		}
		out = append(out, g)
	}
	return out, nil
}

func icsSalt(data []byte) ([]event, error) {
	c, err := salt.ParseCalendar(data)
	if err != nil {
		return nil, err
	}
	var out []event
	for _, e := range c.Events() {
		start, ok1 := e.DateTime("DTSTART")
		end, ok2 := e.DateTime("DTEND")
		if !ok1 || !ok2 {
			return nil, errors.New("no start or end")
		}
		g := event{
			UID: e.Text("UID"), Summary: e.Text("SUMMARY"), Description: e.Text("DESCRIPTION"), Location: e.Text("LOCATION"),
			Start: start.UTC().Format(wall) + "Z", End: end.UTC().Format(wall) + "Z",
		}
		for _, a := range e.PropertiesByName("ATTENDEE") {
			g.Attendees = append(g.Attendees, a.Value)
		}
		out = append(out, g)
	}
	return out, nil
}

// The write rows build a calendar from the data a program holds and encode it.

func buildOurs(list []event) ([]byte, error) {
	c := calendar.New()
	root := c.Document().Root.Components("VCALENDAR")[0]
	at := func(s string) cl.Time {
		t, _ := cl.ParseTime(s, "")
		return t
	}
	stamp := at("20260101T000000Z")
	for _, e := range list {
		line, err := cl.NewComponent("VEVENT")
		if err != nil {
			return nil, err
		}
		if err := root.Add(line); err != nil {
			return nil, err
		}
		v := c.Component(line)
		err = errors.Join(
			v.SetText("UID", e.UID), v.SetTime("DTSTAMP", stamp), v.SetTime("DTSTART", at(e.Start)), v.SetTime("DTEND", at(e.End)),
			v.SetText("SUMMARY", e.Summary), v.SetText("DESCRIPTION", e.Description), v.SetText("LOCATION", e.Location))
		if err != nil {
			return nil, err
		}
		for _, a := range e.Attendees {
			p, err := cl.NewProperty("ATTENDEE", a)
			if err != nil {
				return nil, err
			}
			if err := line.AddProperty(p); err != nil {
				return nil, err
			}
		}
	}
	var b bytes.Buffer
	_, err := c.WriteTo(&b)
	return b.Bytes(), err
}

func buildGolangIcal(list []event) ([]byte, error) {
	c := ics.NewCalendar()
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, e := range list {
		start, _ := time.Parse(wall+"Z", e.Start)
		end, _ := time.Parse(wall+"Z", e.End)
		v := c.AddEvent(e.UID)
		v.SetDtStampTime(stamp)
		v.SetStartAt(start)
		v.SetEndAt(end)
		v.SetSummary(e.Summary)
		v.SetDescription(e.Description)
		v.SetLocation(e.Location)
		for _, a := range e.Attendees {
			v.AddAttendee(strings.TrimPrefix(a, "mailto:"))
		}
	}
	var b bytes.Buffer
	err := c.SerializeTo(&b)
	return b.Bytes(), err
}

func buildGoIcal(list []event) ([]byte, error) {
	c := goical.NewCalendar()
	c.Props.SetText(goical.PropVersion, "2.0")
	c.Props.SetText(goical.PropProductID, "-//example//bench//EN")
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, e := range list {
		start, _ := time.Parse(wall+"Z", e.Start)
		end, _ := time.Parse(wall+"Z", e.End)
		v := goical.NewEvent()
		v.Props.SetText(goical.PropUID, e.UID)
		v.Props.SetDateTime(goical.PropDateTimeStamp, stamp)
		v.Props.SetDateTime(goical.PropDateTimeStart, start)
		v.Props.SetDateTime(goical.PropDateTimeEnd, end)
		v.Props.SetText(goical.PropSummary, e.Summary)
		v.Props.SetText(goical.PropDescription, e.Description)
		v.Props.SetText(goical.PropLocation, e.Location)
		for _, a := range e.Attendees {
			p := goical.NewProp(goical.PropAttendee)
			p.Value = a
			v.Props.Add(p)
		}
		c.Children = append(c.Children, v.Component)
	}
	var b bytes.Buffer
	err := goical.NewEncoder(&b).Encode(c)
	return b.Bytes(), err
}

func buildSalt(list []event) ([]byte, error) {
	c := salt.NewCalendar("-//example//bench//EN")
	stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, e := range list {
		start, _ := time.Parse(wall+"Z", e.Start)
		end, _ := time.Parse(wall+"Z", e.End)
		v := salt.NewEvent(e.UID, stamp)
		v.AddDateTime("DTSTART", start).AddDateTime("DTEND", end).
			AddText("SUMMARY", e.Summary).AddText("DESCRIPTION", e.Description).AddText("LOCATION", e.Location)
		for _, a := range e.Attendees {
			v.AddCalAddress("ATTENDEE", a, nil)
		}
		c.AddComponent(v)
	}
	return []byte(c.String()), nil
}

// --- Recurrence

type recurrence struct {
	name, rule string
	zone       string
	start      time.Time
	want       []time.Time
}

func recurrences() ([]recurrence, error) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		return nil, err
	}
	start := time.Date(2026, 1, 5, 9, 30, 0, 0, ny)
	weekly := recurrence{name: "weekly-500", rule: "FREQ=WEEKLY;BYDAY=MO,WE,FR;COUNT=500", zone: "America/New_York", start: start}
	for d := 0; len(weekly.want) < 500; d++ {
		t := time.Date(2026, 1, 5+d, 9, 30, 0, 0, ny)
		if w := t.Weekday(); w == time.Monday || w == time.Wednesday || w == time.Friday {
			weekly.want = append(weekly.want, t.UTC())
		}
	}
	monthly := recurrence{name: "last-friday-120", rule: "FREQ=MONTHLY;BYDAY=-1FR;COUNT=120", zone: "America/New_York", start: time.Date(2026, 1, 30, 9, 30, 0, 0, ny)}
	for m := 0; len(monthly.want) < 120; m++ {
		t := time.Date(2026, time.Month(2+m), 0, 9, 30, 0, 0, ny) // last day of the month
		t = t.AddDate(0, 0, -((int(t.Weekday()) - int(time.Friday) + 7) % 7))
		monthly.want = append(monthly.want, time.Date(t.Year(), t.Month(), t.Day(), 9, 30, 0, 0, ny).UTC())
	}
	return []recurrence{weekly, monthly}, nil
}

func expandOurs(r recurrence) ([]time.Time, error) {
	c, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:r@example.org\r\nDTSTART;TZID=" + r.zone + ":" +
		r.start.Format(wall) + "\r\nRRULE:" + r.rule + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for o := range c.Expand().All() {
		out = append(out, o.StartUTC)
	}
	return out, nil
}

func expandRrule(r recurrence) ([]time.Time, error) {
	rule, err := rrule.StrToRRule(r.rule)
	if err != nil {
		return nil, err
	}
	rule.DTStart(r.start)
	return rule.All(), nil
}

func expandSalt(r recurrence) ([]time.Time, error) {
	rule, err := salt.ParseRecurrenceRule(r.rule)
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for t := range rule.Expand(r.start) {
		out = append(out, t)
	}
	return out, nil
}

// --- vCard

type card struct {
	Name, Family, Given, Email, Phone, Org, Note string
}

func cards(n int) []card {
	r := rng(8)
	out := make([]card, n)
	for i := range out {
		p := people[i%len(people)]
		given, family, _ := strings.Cut(p.Name, " ")
		out[i] = card{
			Name: p.Name, Family: family, Given: given, Email: p.Addr,
			Phone: fmt.Sprintf("+1-555-01%02d", i%100), Org: "Example, Inc.",
			Note: sentence(r, 20) + "\nsecond line; with, punctuation",
		}
	}
	return out
}

// RFC 6350 section 3.4: a semicolon in a single text value is written as it is.
var vcEscaper = strings.NewReplacer("\\", "\\\\", ",", "\\,", "\n", "\\n")

func vcardFile(list []card) []byte {
	var b strings.Builder
	for _, c := range list {
		b.WriteString("BEGIN:VCARD\r\nVERSION:4.0\r\n")
		fold(&b, "FN:"+vcEscaper.Replace(c.Name))
		fold(&b, "N:"+c.Family+";"+c.Given+";;;")
		fold(&b, "EMAIL;TYPE=work;PREF=1:"+c.Email)
		fold(&b, "TEL;TYPE=cell:"+c.Phone)
		fold(&b, "ORG:"+vcEscaper.Replace(c.Org))
		fold(&b, "NOTE:"+vcEscaper.Replace(c.Note))
		b.WriteString("END:VCARD\r\n")
	}
	return []byte(b.String())
}

func vcardOurs(data []byte) ([]card, error) {
	f, err := contact.Parse(data)
	if err != nil {
		return nil, err
	}
	var out []card
	for _, c := range f.Cards() {
		g := card{Name: c.FormattedName()}
		if n := c.Names(); len(n) > 0 {
			g.Family, g.Given = strings.Join(n[0].Family, ","), strings.Join(n[0].Given, ",")
		}
		if v := c.Emails(); len(v) > 0 {
			g.Email = v[0].Value
		}
		if v := c.Phones(); len(v) > 0 {
			g.Phone = v[0].Value
		}
		if v := c.Organizations(); len(v) > 0 {
			g.Org = v[0][0]
		}
		if v := c.Notes(); len(v) > 0 {
			g.Note = v[0]
		}
		out = append(out, g)
	}
	return out, nil
}

func vcardGo(data []byte) ([]card, error) {
	d := govcard.NewDecoder(bytes.NewReader(data))
	var out []card
	for {
		c, err := d.Decode()
		if err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		g := card{
			Name: c.Value(govcard.FieldFormattedName), Email: c.Value(govcard.FieldEmail), Phone: c.Value(govcard.FieldTelephone),
			Org: c.Value(govcard.FieldOrganization), Note: c.Value(govcard.FieldNote),
		}
		if n := c.Name(); n != nil {
			g.Family, g.Given = n.FamilyName, n.GivenName
		}
		out = append(out, g)
	}
}

func buildCardsOurs(list []card) ([]byte, error) {
	f := contact.New()
	for _, c := range list {
		v, err := f.Add(contact.Version40)
		if err != nil {
			return nil, err
		}
		err = v.SetText("FN", c.Name)
		for _, p := range [][2]string{
			{"N", cl.EscapeText(c.Family) + ";" + cl.EscapeText(c.Given) + ";;;"}, {"EMAIL", c.Email}, {"TEL", c.Phone},
		} {
			if _, e := v.Set(p[0], p[1]); e != nil {
				err = e
			}
		}
		if err = errors.Join(err, v.SetText("ORG", c.Org), v.SetText("NOTE", c.Note)); err != nil {
			return nil, err
		}
	}
	var b bytes.Buffer
	_, err := f.WriteTo(&b)
	return b.Bytes(), err
}

func buildCardsGo(list []card) ([]byte, error) {
	var b bytes.Buffer
	e := govcard.NewEncoder(&b)
	for _, c := range list {
		v := govcard.Card{}
		v.SetValue(govcard.FieldVersion, "4.0")
		v.SetValue(govcard.FieldFormattedName, c.Name)
		v.SetName(&govcard.Name{FamilyName: c.Family, GivenName: c.Given})
		v.SetValue(govcard.FieldEmail, c.Email)
		v.SetValue(govcard.FieldTelephone, c.Phone)
		v.SetValue(govcard.FieldOrganization, c.Org)
		v.SetValue(govcard.FieldNote, c.Note)
		if err := e.Encode(v); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

var sinkBytes []byte

// compare makes a contender that reads something and compares it whole.
func compare[T any](name string, read func() (T, error), want T) contender {
	return contender{
		name: name,
		check: func() error {
			got, err := read()
			if err != nil {
				return err
			}
			return same(got, want)
		},
		run: func() error {
			_, err := read()
			return err
		},
	}
}

// writer makes a contender whose output has to read back whole in this library
// and in an independent one.
func writer[T any](name string, write func() ([]byte, error), want T, readers ...func([]byte) (T, error)) contender {
	return contender{
		name: name,
		check: func() error {
			out, err := write()
			if err != nil {
				return err
			}
			for i, read := range readers {
				got, err := read(out)
				if err != nil {
					return fmt.Errorf("reader %d: %w", i, err)
				}
				if err := same(got, want); err != nil {
					return fmt.Errorf("reader %d: %w", i, err)
				}
			}
			return nil
		},
		run: func() (err error) {
			sinkBytes, err = write()
			return err
		},
	}
}

func init() {
	register("ParseICS", func() ([]row, error) {
		want := events(200)
		data := icsFile(want)
		r := row{name: "200-events", bytes: int64(len(data))}
		for _, l := range []struct {
			name string
			read func([]byte) ([]event, error)
		}{{ours, icsOurs}, {"golang-ical", icsGolangIcal}, {"go-ical", icsGoIcal}, {"saltfishpr-ical", icsSalt}} {
			r.contenders = append(r.contenders, compare(l.name, func() ([]event, error) { return l.read(data) }, want))
		}
		return []row{r}, nil
	})

	register("WriteICS", func() ([]row, error) {
		want := events(200)
		r := row{name: "200-events"}
		for _, l := range []struct {
			name  string
			write func([]event) ([]byte, error)
		}{{ours, buildOurs}, {"golang-ical", buildGolangIcal}, {"go-ical", buildGoIcal}, {"saltfishpr-ical", buildSalt}} {
			r.contenders = append(r.contenders, writer(l.name, func() ([]byte, error) { return l.write(want) }, want, icsOurs, icsGoIcal))
		}
		return []row{r}, nil
	})

	register("Recurrence", func() ([]row, error) {
		list, err := recurrences()
		if err != nil {
			return nil, err
		}
		var rows []row
		for _, rec := range list {
			r := row{name: rec.name}
			for _, l := range []struct {
				name   string
				expand func(recurrence) ([]time.Time, error)
			}{{ours, expandOurs}, {"rrule-go", expandRrule}, {"saltfishpr-ical", expandSalt}} {
				r.contenders = append(r.contenders, contender{
					name: l.name,
					check: func() error {
						times, err := l.expand(rec)
						if err != nil {
							return err
						}
						return same(utc(times), utc(rec.want))
					},
					run: func() (err error) {
						sinkTimes, err = l.expand(rec)
						return err
					},
				})
			}
			rows = append(rows, r)
		}
		return rows, nil
	})

	register("ParseVCard", func() ([]row, error) {
		want := cards(200)
		data := vcardFile(want)
		return []row{{name: "200-cards", bytes: int64(len(data)), contenders: []contender{
			compare(ours, func() ([]card, error) { return vcardOurs(data) }, want),
			compare("go-vcard", func() ([]card, error) { return vcardGo(data) }, want),
		}}}, nil
	})

	register("WriteVCard", func() ([]row, error) {
		want := cards(200)
		r := row{name: "200-cards"}
		for _, l := range []struct {
			name  string
			write func([]card) ([]byte, error)
		}{{ours, buildCardsOurs}, {"go-vcard", buildCardsGo}} {
			r.contenders = append(r.contenders, writer(l.name, func() ([]byte, error) { return l.write(want) }, slices.Clone(want), vcardOurs, vcardGo))
		}
		return []row{r}, nil
	})
}

var sinkTimes []time.Time

// utc turns instants into text, since libraries differ in the zone the values
// they return carry.
func utc(times []time.Time) []string {
	out := make([]string, len(times))
	for i, t := range times {
		out[i] = t.UTC().Format(wall)
	}
	return out
}
