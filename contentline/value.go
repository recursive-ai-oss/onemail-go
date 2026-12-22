package contentline

import (
	"strconv"
	"strings"
	"time"
)

// TimeKind is the form of a [Time].
type TimeKind uint8

// The forms of a date or date-time (RFC 5545 sections 3.3.4 and 3.3.5).
const (
	// TimeDate is a day with no time.
	TimeDate TimeKind = iota + 1
	// TimeFloating is a wall-clock time in whatever zone the reader is in.
	TimeFloating
	// TimeUTC is an instant.
	TimeUTC
	// TimeZoned is a wall-clock time in the zone named by TZID.
	TimeZoned
)

// Time is a DATE or DATE-TIME value. The zero value means no time.
type Time struct {
	Kind TimeKind
	// Wall is the date and time as written, held in time.UTC whatever the
	// zone. It is an instant only for TimeUTC.
	Wall time.Time
	// TZID is the zone name of a zoned time, as written; it is not resolved.
	TZID string
}

// IsZero reports that there is no time.
func (t Time) IsZero() bool { return t.Kind == 0 }

// String returns the value as written in a content line, without its TZID.
func (t Time) String() string {
	switch t.Kind {
	case TimeDate:
		return t.Wall.Format("20060102")
	case TimeUTC:
		return t.Wall.Format("20060102T150405Z")
	case TimeFloating, TimeZoned:
		return t.Wall.Format("20060102T150405")
	}
	return ""
}

// number reads a fixed run of digits, or -1.
func number(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return -1
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// Date returns the given day in UTC, and false for one that does not exist.
func date(y, m, d int) (time.Time, bool) {
	if y < 0 || m < 1 || m > 12 || d < 1 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return t, t.Day() == d
}

// ParseTime reads a DATE or DATE-TIME. tzid is the property's TZID parameter,
// or ""; it applies only to a date-time without "Z". A leap second is read as
// second 59.
func ParseTime(text, tzid string) (Time, bool) {
	if len(text) != 8 && len(text) != 15 && len(text) != 16 {
		return Time{}, false
	}
	day, ok := date(number(text[:4]), number(text[4:6]), number(text[6:8]))
	if !ok {
		return Time{}, false
	}
	if len(text) == 8 {
		return Time{Kind: TimeDate, Wall: day}, true
	}
	if upper(text[8]) != 'T' || len(text) == 16 && upper(text[15]) != 'Z' {
		return Time{}, false
	}
	h, m, s := number(text[9:11]), number(text[11:13]), number(text[13:15])
	if h < 0 || h > 23 || m < 0 || m > 59 || s < 0 || s > 60 {
		return Time{}, false
	}
	t := Time{Wall: day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(min(s, 59))*time.Second)}
	switch {
	case len(text) == 16:
		t.Kind = TimeUTC
	case tzid != "":
		t.Kind, t.TZID = TimeZoned, tzid
	default:
		t.Kind = TimeFloating
	}
	return t, true
}

// maxDurationUnit bounds each part of a duration so that arithmetic on it
// cannot overflow.
const maxDurationUnit = 1_000_000_000

// Duration is a DURATION value with its units as written (RFC 5545 section
// 3.3.6). Weeks and days are nominal: they keep the wall-clock time across a
// clock change.
type Duration struct {
	Negative                             bool
	Weeks, Days, Hours, Minutes, Seconds int
}

// Nominal returns the duration's whole days, weeks included, signed.
func (d Duration) Nominal() int {
	n := d.Weeks*7 + d.Days
	if d.Negative {
		return -n
	}
	return n
}

// Exact returns the time part of the duration, signed.
func (d Duration) Exact() time.Duration {
	s := int64(d.Hours)*3600 + int64(d.Minutes)*60 + int64(d.Seconds)
	s = min(s, 1<<33)
	if d.Negative {
		s = -s
	}
	return time.Duration(s) * time.Second
}

// String returns the value in the content-line form.
func (d Duration) String() string {
	var b strings.Builder
	if d.Negative {
		b.WriteByte('-')
	}
	b.WriteByte('P')
	part := func(n int, unit byte) {
		if n != 0 {
			b.WriteString(strconv.Itoa(n))
			b.WriteByte(unit)
		}
	}
	part(d.Weeks, 'W')
	part(d.Days, 'D')
	if d.Hours != 0 || d.Minutes != 0 || d.Seconds != 0 {
		b.WriteByte('T')
		part(d.Hours, 'H')
		part(d.Minutes, 'M')
		part(d.Seconds, 'S')
	}
	if d.Weeks == 0 && d.Days == 0 && d.Hours == 0 && d.Minutes == 0 && d.Seconds == 0 {
		b.WriteString("T0S")
	}
	return b.String()
}

// ParseDuration reads a DURATION. Weeks may be combined with other parts.
func ParseDuration(text string) (Duration, bool) {
	var d Duration
	s := text
	if s != "" && (s[0] == '+' || s[0] == '-') {
		d.Negative = s[0] == '-'
		s = s[1:]
	}
	if len(s) < 2 || upper(s[0]) != 'P' {
		return Duration{}, false
	}
	s = s[1:]
	inTime, parts, rank := false, 0, 0
	for s != "" {
		if upper(s[0]) == 'T' && !inTime {
			inTime, s = true, s[1:]
			parts = 0
			continue
		}
		n, i := 0, 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			n = n*10 + int(s[i]-'0')
			if n > maxDurationUnit {
				return Duration{}, false
			}
			i++
		}
		if i == 0 || i == len(s) {
			return Duration{}, false
		}
		var r int
		var dst *int
		switch unit := upper(s[i]); {
		case unit == 'W' && !inTime:
			r, dst = 1, &d.Weeks
		case unit == 'D' && !inTime:
			r, dst = 2, &d.Days
		case unit == 'H' && inTime:
			r, dst = 3, &d.Hours
		case unit == 'M' && inTime:
			r, dst = 4, &d.Minutes
		case unit == 'S' && inTime:
			r, dst = 5, &d.Seconds
		default:
			return Duration{}, false
		}
		if r <= rank {
			return Duration{}, false
		}
		rank, *dst, s = r, n, s[i+1:]
		parts++
	}
	if parts == 0 {
		return Duration{}, false
	}
	return d, true
}

// Period is a PERIOD value: a start with either an end or a duration (RFC 5545
// section 3.3.9).
type Period struct {
	Start Time
	// End is zero when the period states a Duration.
	End      Time
	Duration Duration
}

// String returns the value in the content-line form.
func (p Period) String() string {
	if p.End.IsZero() {
		return p.Start.String() + "/" + p.Duration.String()
	}
	return p.Start.String() + "/" + p.End.String()
}

// ParsePeriod reads a PERIOD.
func ParsePeriod(text, tzid string) (Period, bool) {
	a, b, ok := strings.Cut(text, "/")
	if !ok {
		return Period{}, false
	}
	var p Period
	if p.Start, ok = ParseTime(a, tzid); !ok || p.Start.Kind == TimeDate {
		return Period{}, false
	}
	if p.End, ok = ParseTime(b, tzid); ok {
		return p, p.End.Kind != TimeDate
	}
	p.Duration, ok = ParseDuration(b)
	return p, ok
}

// UTCOffset is a UTC-OFFSET value.
type UTCOffset struct {
	Negative                bool
	Hours, Minutes, Seconds int
}

// Total returns the offset in seconds east of UTC.
func (o UTCOffset) Total() int {
	n := o.Hours*3600 + o.Minutes*60 + o.Seconds
	if o.Negative {
		return -n
	}
	return n
}

// ParseUTCOffset reads "+hhmm" or "+hhmmss".
func ParseUTCOffset(text string) (UTCOffset, bool) {
	if len(text) != 5 && len(text) != 7 || text[0] != '+' && text[0] != '-' {
		return UTCOffset{}, false
	}
	o := UTCOffset{Negative: text[0] == '-', Hours: number(text[1:3]), Minutes: number(text[3:5])}
	if len(text) == 7 {
		o.Seconds = number(text[5:])
	}
	if o.Hours < 0 || o.Hours > 23 || o.Minutes < 0 || o.Minutes > 59 || o.Seconds < 0 || o.Seconds > 59 {
		return UTCOffset{}, false
	}
	return o, true
}

// PartialDate is a vCard date, time or date-time, any part of which may be
// left out (RFC 6350 section 4.3).
type PartialDate struct {
	// Year, Month and Day are 0 when absent.
	Year, Month, Day int
	// Hour, Minute and Second are -1 when absent.
	Hour, Minute, Second int
	// Offset is the zone as written, such as "Z" or "-0500", or "".
	Offset string
}

// ParsePartialDate reads a vCard date in the basic or extended form:
// "19960415", "1996-04", "--0415", "---15", "19961022T1400-0500", "T102200Z".
func ParsePartialDate(text string) (PartialDate, bool) {
	d := PartialDate{Hour: -1, Minute: -1, Second: -1}
	day, clock, hasTime := strings.Cut(text, "T")
	if !hasTime {
		day, clock, hasTime = strings.Cut(text, "t")
	}
	if day == "" && !hasTime {
		return d, false
	}
	ok := true
	part := func(s string, lo, hi int) int {
		n := number(s)
		if n < lo || n > hi {
			ok = false
		}
		return n
	}
	shape := func(s string) string {
		b := []byte(s)
		for i, c := range b {
			if c >= '0' && c <= '9' {
				b[i] = '9'
			}
		}
		return string(b)
	}
	switch shape(day) {
	case "":
	case "9999":
		d.Year = part(day, 0, 9999)
	case "999999":
		ok = false
	case "99999999":
		d.Year, d.Month, d.Day = part(day[:4], 0, 9999), part(day[4:6], 1, 12), part(day[6:], 1, 31)
	case "9999-99":
		d.Year, d.Month = part(day[:4], 0, 9999), part(day[5:], 1, 12)
	case "9999-99-99":
		d.Year, d.Month, d.Day = part(day[:4], 0, 9999), part(day[5:7], 1, 12), part(day[8:], 1, 31)
	case "--99":
		d.Month = part(day[2:], 1, 12)
	case "--9999":
		d.Month, d.Day = part(day[2:4], 1, 12), part(day[4:], 1, 31)
	case "--99-99":
		d.Month, d.Day = part(day[2:4], 1, 12), part(day[5:], 1, 31)
	case "---99":
		d.Day = part(day[3:], 1, 31)
	default:
		ok = false
	}
	if ok && d.Year > 0 && d.Month > 0 && d.Day > 0 {
		_, ok = date(d.Year, d.Month, d.Day)
	}
	if ok && d.Year == 0 && d.Month > 0 && d.Day > 0 {
		_, ok = date(2000, d.Month, d.Day)
	}
	if !hasTime || !ok {
		return d, ok
	}
	if i := strings.IndexAny(clock, "Zz+"); i >= 0 {
		clock, d.Offset = clock[:i], clock[i:]
	} else if i := strings.LastIndexByte(clock, '-'); i > 0 && clock[i-1] != '-' {
		clock, d.Offset = clock[:i], clock[i:]
	}
	if d.Offset != "" {
		switch shape(d.Offset[1:]) {
		case "":
			if upper(d.Offset[0]) != 'Z' {
				return d, false
			}
		case "99", "9999", "99:99":
			if upper(d.Offset[0]) == 'Z' {
				return d, false
			}
		default:
			return d, false
		}
	}
	// Leading hyphens stand for the parts left out.
	skip := 0
	for skip < 2 && skip < len(clock) && clock[skip] == '-' {
		skip++
	}
	digits := strings.ReplaceAll(clock[skip:], ":", "")
	if len(digits) == 0 || len(digits)%2 != 0 || len(digits)/2+skip > 3 {
		return d, false
	}
	fields := [3]*int{&d.Hour, &d.Minute, &d.Second}
	maxima := [3]int{23, 59, 60}
	for i := 0; i < len(digits)/2; i++ {
		*fields[skip+i] = part(digits[2*i:2*i+2], 0, maxima[skip+i])
	}
	return d, ok
}
