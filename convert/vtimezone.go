package convert

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/mapi"
)

// zone is a time zone taken from an item, with the name the calendar gives it.
type zone struct {
	id string
	tz mapi.TimeZone
}

// local returns the wall clock time of an instant.
func (z *zone) local(t time.Time) time.Time {
	if z == nil || t.IsZero() {
		return t
	}
	return z.tz.Local(t)
}

// utc returns the instant of a wall clock time. A time that a change of clocks
// skips or repeats takes the offset of the instant next to it.
func (z *zone) utc(wall time.Time) time.Time {
	if z == nil {
		return wall
	}
	return wall.Add(-z.tz.Offset(wall.Add(-z.tz.Offset(wall))))
}

// zoneName makes a name usable as a TZID both as a value and as a parameter.
func zoneName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\\' || r == ';' || r == ',' || r == '"' {
			return ' '
		}
		return r
	}, cleanLine(s)))
}

func offsetZoneName(r mapi.TimeZoneRule) string {
	m := -int64(r.Bias)
	return "UTC" + utcOffset(m)[:3] + ":" + utcOffset(m)[3:]
}

// zone returns the zone the first usable property of keys defines, else that of
// PidLidTimeZoneStruct, else nil for an item that states none.
func (ic *icalConv) zone(m *mapi.Message, path string, keys ...mapi.PropertyName) *zone {
	description := zoneName(text1(m, mapi.PidLidTimeZoneDescription))
	for _, k := range keys {
		b, ok := m.Binary(k)
		if !ok {
			continue
		}
		d, defects := mapi.ParseTimeZoneDefinition(b, ic.c.blob(&m.Object)...)
		ic.r.blobDefects(k, path, defects)
		if d == nil || len(d.Rules) == 0 {
			continue
		}
		rule, _ := d.Effective()
		id := zoneName(d.KeyName)
		if id == "" {
			id = description
		}
		if id == "" {
			id = offsetZoneName(rule)
		}
		rules := slices.Clone(d.Rules)
		slices.SortStableFunc(rules, func(a, b mapi.TimeZoneRule) int { return int(a.Year) - int(b.Year) })
		return &zone{id: id, tz: mapi.TimeZone{ID: id, Definition: d, Rules: rules, Rule: rule}}
	}
	b, ok := m.Binary(mapi.PidLidTimeZoneStruct)
	if !ok {
		return nil
	}
	s, defects := mapi.ParseTimeZoneStruct(b)
	ic.r.blobDefects(mapi.PidLidTimeZoneStruct, path, defects)
	if s == nil {
		return nil
	}
	if description == "" {
		description = offsetZoneName(s.Rule)
	}
	return &zone{id: description, tz: mapi.TimeZone{ID: description, Rules: []mapi.TimeZoneRule{s.Rule}, Rule: s.Rule}}
}

// utcOffset writes minutes east of UTC as a UTC-OFFSET. An offset of a day or
// more, which only a damaged rule gives, is written as zero.
func utcOffset(minutes int64) string {
	sign := byte('+')
	if minutes < 0 {
		sign, minutes = '-', -minutes
	}
	if minutes >= 24*60 {
		sign, minutes = '+', 0
	}
	return fmt.Sprintf("%c%02d%02d", sign, minutes/60, minutes%60)
}

var icalDays = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// changes reports whether a rule's date names a day of the year.
func changes(t mapi.SystemTime) bool {
	if t.Month < 1 || t.Month > 12 || t.Day < 1 || t.Hour > 23 || t.Minute > 59 || t.Second > 59 {
		return false
	}
	return t.Year != 0 && t.Day <= 31 || t.Year == 0 && t.Day <= 5 && t.DayOfWeek <= 6
}

// onset is the local time of a change of clocks in a year.
func onset(t mapi.SystemTime, year int) time.Time {
	first := time.Date(year, time.Month(t.Month), 1, int(t.Hour), int(t.Minute), int(t.Second), 0, time.UTC)
	if t.Year != 0 {
		return first.AddDate(0, 0, int(t.Day)-1)
	}
	day := 1 + (int(t.DayOfWeek)-int(first.Weekday())+7)%7 + 7*(int(t.Day)-1)
	if day > first.AddDate(0, 1, -1).Day() {
		day -= 7
	}
	return first.AddDate(0, 0, day-1)
}

// writeZone adds the VTIMEZONE of a zone (RFC 5545 section 3.6.5): for each
// rule its observances from the year it takes effect until the next rule does.
// The first rule covers every earlier year (MS-OXOCAL section 2.2.1.41), which
// is written from 1601, the first year a FILETIME can name.
func writeZone(cal *cl.Component, z *zone) {
	tz := child(cal, "VTIMEZONE")
	line(tz, "TZID", z.id)
	rules := z.tz.Rules
	previous := int64(0)
	if len(rules) > 0 {
		previous = -int64(rules[0].Bias) - int64(rules[0].StandardBias)
	}
	observance := func(name string, start time.Time, from, to int64) *cl.Component {
		o := child(tz, name)
		line(o, "DTSTART", start.Format(icalLocal))
		line(o, "TZOFFSETFROM", utcOffset(from))
		line(o, "TZOFFSETTO", utcOffset(to))
		return o
	}
	for i := range rules {
		r := &rules[i]
		from, last := 1601, 0
		if i > 0 {
			from = min(max(int(r.Year), 1601), 9999)
		}
		if i+1 < len(rules) {
			last = min(int(rules[i+1].Year)-1, 9999)
			if last < from {
				continue
			}
		}
		standard := -int64(r.Bias) - int64(r.StandardBias)
		daylight := -int64(r.Bias) - int64(r.DaylightBias)
		if !changes(r.StandardDate) || !changes(r.DaylightDate) {
			observance("STANDARD", time.Date(from, 1, 1, 0, 0, 0, 0, time.UTC), previous, standard)
			previous = standard
			continue
		}
		for _, half := range []struct {
			name     string
			date     mapi.SystemTime
			from, to int64
		}{{"STANDARD", r.StandardDate, daylight, standard}, {"DAYLIGHT", r.DaylightDate, standard, daylight}} {
			date := half.date
			if date.Year != 0 {
				observance(half.name, onset(date, int(date.Year)), half.from, half.to)
				continue
			}
			o := observance(half.name, onset(date, from), half.from, half.to)
			nth := int(date.Day)
			if nth == 5 {
				nth = -1
			}
			rule := fmt.Sprintf("FREQ=YEARLY;BYDAY=%d%s;BYMONTH=%d", nth, icalDays[date.DayOfWeek], date.Month)
			if last != 0 {
				// UNTIL is in UTC (RFC 5545 section 3.6.5).
				until := onset(date, last).Add(-time.Duration(half.from) * time.Minute)
				rule += ";UNTIL=" + until.Format(icalUTC)
			}
			line(o, "RRULE", rule)
		}
		previous = standard
	}
}
