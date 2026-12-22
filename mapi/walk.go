package mapi

import (
	"fmt"
	"iter"
	"math/bits"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// Days are counted from 1 January 1601, a Monday.
var day1601 = time.Date(1601, 1, 1, 0, 0, 0, 0, time.UTC)

// lastDay is past the latest day a series reaches: the end of 4500, the last
// year of [NeverEnds].
var lastDay = dayNumber(time.Date(4501, 1, 1, 0, 0, 0, 0, time.UTC))

func dayNumber(t time.Time) int {
	wall := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return int((wall.Unix() - day1601.Unix()) / 86400)
}

func dayDate(n int) time.Time { return day1601.AddDate(0, 0, n) }

// weekday returns the day of the week of a day number, 0 being Sunday.
func weekday(n int) int { return ((n+1)%7 + 7) % 7 }

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// gregorian reports whether the pattern's calendar counts Gregorian months.
// The Japanese, Taiwanese, Korean and Thai calendars differ only in the year.
func (p *RecurrencePattern) gregorian() bool {
	switch p.CalendarType {
	case 0, 1, 2, 3, 4, 5, 7, 9, 10, 11, 12:
		return p.PatternType < PatternHijriMonth
	}
	return false
}

// usable returns the pattern's period in its own unit, or 0 when the pattern
// describes no days that can be worked out.
func (p *RecurrencePattern) usable() int {
	if !p.gregorian() {
		return 0
	}
	// A period longer than every series is damage.
	if uint64(p.Period) > uint64(lastDay)*1440 || p.PatternType != PatternDay && p.Period > uint32(lastDay) {
		return 0
	}
	n := int(p.Period)
	switch p.PatternType {
	case PatternDay:
		return n / 1440
	case PatternWeek:
		if p.Weekdays&0x7F == 0 || p.FirstDayOfWeek > 6 {
			return 0
		}
	case PatternMonth, PatternMonthEnd:
		if p.PatternType == PatternMonth && p.DayOfMonth == 0 {
			return 0
		}
	case PatternMonthNth:
		if p.Weekdays&0x7F == 0 || p.Nth < 1 || p.Nth > 5 {
			return 0
		}
	default:
		return 0
	}
	return n
}

// monthDay returns the day a monthly pattern picks in the month that starts on
// day number first.
func (p *RecurrencePattern) monthDay(first int) int {
	length := dayDate(first).AddDate(0, 1, -1).Day()
	switch p.PatternType {
	case PatternMonth:
		return first + min(int(p.DayOfMonth), length) - 1
	case PatternMonthEnd:
		return first + length - 1
	}
	var matching [31]int
	n := 0
	for d := range length {
		if p.Weekdays>>weekday(first+d)&1 != 0 {
			matching[n] = first + d
			n++
		}
	}
	// Each weekday comes at least four times, so there are at least four.
	if p.Nth >= 5 {
		return matching[n-1]
	}
	return matching[p.Nth-1]
}

func monthIndex(t time.Time) int { return (t.Year()-1601)*12 + int(t.Month()) - 1 }

func monthStart(index int) int {
	return dayNumber(time.Date(1601+floorDiv(index, 12), time.Month(index-floorDiv(index, 12)*12+1), 1, 0, 0, 0, 0, time.UTC))
}

// from calls yield for the days of the pattern from day number start, in
// order, ignoring the series' end.
func (p *RecurrencePattern) from(start int, yield func(int) bool) {
	period := p.usable()
	if period <= 0 {
		return
	}
	anchor := int(p.FirstDateTime / 1440)
	switch p.PatternType {
	case PatternDay:
		for d := start + ((anchor-start)%period+period)%period; d < lastDay; d += period {
			if !yield(d) {
				return
			}
		}
	case PatternWeek:
		first := int(p.FirstDayOfWeek)
		week := func(n int) int { return floorDiv(n+1-first, 7) }
		w := week(start)
		w += ((week(anchor)-w)%period + period) % period
		for ; w*7+first-1 < lastDay; w += period {
			// The first day of week w.
			for d := w*7 + first - 1; d < w*7+first+6; d++ {
				if d >= start && d < lastDay && p.Weekdays>>weekday(d)&1 != 0 && !yield(d) {
					return
				}
			}
		}
	default:
		m := monthIndex(dayDate(start))
		m += ((monthIndex(dayDate(anchor))-m)%period + period) % period
		for ; m >= 0 && m < (4501-1601)*12; m += period {
			if d := p.monthDay(monthStart(m)); d >= start && !yield(d) {
				return
			}
		}
	}
}

// Days returns the days of the series in order, at midnight UTC, as MS-OXOCAL
// section 2.2.1.44.1 works them out. Removed and changed instances are not
// applied. A series without an end runs to the year 4500. Patterns of the lunar
// calendars give no days.
func (p *RecurrencePattern) Days() iter.Seq[time.Time] {
	return func(yield func(time.Time) bool) {
		end, count := lastDay, int(^uint(0)>>1)
		switch p.EndType {
		case EndByDate:
			end = int(p.EndDate / 1440)
		case EndByCount:
			count = int(p.OccurrenceCount)
		}
		if count <= 0 {
			return
		}
		p.from(int(p.StartDate/1440), func(d int) bool {
			if d > end || !yield(dayDate(d)) {
				return false
			}
			count--
			return count > 0
		})
	}
}

// FirstDay returns the first day of the series.
func (p *RecurrencePattern) FirstDay() (time.Time, bool) {
	for d := range p.Days() {
		return d, true
	}
	return time.Time{}, false
}

// Allows reports whether the pattern has an instance on the day of t, wherever
// the series starts and ends.
func (p *RecurrencePattern) Allows(t time.Time) bool {
	want, found := dayNumber(t), false
	p.from(want, func(d int) bool {
		found = d == want
		return false
	})
	return found
}

// FirstDateTimeFor returns the FirstDateTime of a series of this pattern that
// starts on the day of start (MS-OXOCAL section 2.2.1.44.1.1).
func (p *RecurrencePattern) FirstDateTimeFor(start time.Time) uint32 {
	n := dayNumber(start)
	switch p.PatternType {
	case PatternDay:
		if p.Period == 0 {
			return 0
		}
		return uint32((int64(n) * 1440) % int64(p.Period))
	case PatternWeek:
		if p.Period == 0 {
			return 0
		}
		week := n - (weekday(n)+7-int(p.FirstDayOfWeek%7))%7
		return uint32((int64(week) * 1440) % (int64(p.Period) * 7 * 1440))
	}
	if p.Period == 0 {
		return 0
	}
	return uint32(monthStart(int(int64(monthIndex(start))%int64(p.Period))) * 1440)
}

var ruleDays = [7]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

func byDay(mask uint32) string {
	days := make([]string, 0, bits.OnesCount32(mask&0x7F))
	for i, d := range ruleDays {
		if mask>>i&1 != 0 {
			days = append(days, d)
		}
	}
	return strings.Join(days, ",")
}

// RRule returns the iCalendar recurrence rule (RFC 5545) of the pattern by the
// templates of MS-OXCICAL section 2.1.3.2.2, without the "RRULE:" name.
// startTime is the time of day of the series, after midnight, which UNTIL
// carries as local time. ok is false when the pattern has no rule, and the
// defects say why, or how the rule differs from the pattern.
func (p *RecurrencePattern) RRule(startTime time.Duration) (rule string, defects []item.Defect, ok bool) {
	report := func(code item.Code) {
		defects = append(defects, item.Defect{Family: Family, Code: code, Offset: -1})
	}
	period := p.usable()
	first, found := p.FirstDay()
	if !p.gregorian() {
		report(DefectUnsupportedCalendar)
		return "", defects, false
	}
	if period <= 0 || !found {
		report(DefectValueOutOfRange)
		return "", defects, false
	}
	var parts []string
	add := func(name string, v any) { parts = append(parts, name+"="+fmt.Sprint(v)) }
	yearly := p.Frequency == FrequencyYearly && period%12 == 0
	freq := "MONTHLY"
	switch {
	case p.PatternType == PatternDay:
		freq = "DAILY"
	case p.PatternType == PatternWeek:
		freq = "WEEKLY"
	case yearly:
		freq, period = "YEARLY", period/12
	}
	add("FREQ", freq)
	switch p.EndType {
	case EndByCount:
		add("COUNT", p.OccurrenceCount)
	case EndByDate:
		last := first
		for d := range p.Days() {
			last = d
		}
		add("UNTIL", last.Add(startTime%(24*time.Hour)).Format("20060102T150405"))
	}
	if period != 1 {
		add("INTERVAL", period)
	}
	month := func() {
		if yearly {
			add("BYMONTH", int(first.Month()))
		}
	}
	switch p.PatternType {
	case PatternWeek:
		add("BYDAY", byDay(p.Weekdays))
		add("WKST", ruleDays[p.FirstDayOfWeek])
	case PatternMonth, PatternMonthEnd:
		month()
		day := int(p.DayOfMonth)
		if p.PatternType == PatternMonthEnd || day >= 31 {
			day = -1
		} else if day >= 29 && (!yearly || first.Month() == time.February) {
			report(DefectAmbiguousShortMonth)
		}
		add("BYMONTHDAY", day)
	case PatternMonthNth:
		add("BYDAY", byDay(p.Weekdays))
		month()
		if p.Nth >= 5 {
			add("BYSETPOS", -1)
		} else {
			add("BYSETPOS", p.Nth)
		}
	}
	if d := int(p.StartDate / 1440); !p.Allows(dayDate(d)) {
		report(DefectAmbiguousFirstInstance)
	}
	return strings.Join(parts, ";"), defects, true
}
