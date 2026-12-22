package contentline

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/internal/ascii"
)

// Frequency is the FREQ part of a recurrence rule, from the finest.
type Frequency uint8

// The frequencies.
const (
	Secondly Frequency = iota + 1
	Minutely
	Hourly
	Daily
	Weekly
	Monthly
	Yearly
)

var frequencyNames = [...]string{"", "SECONDLY", "MINUTELY", "HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"}

// String returns the name as written in a rule.
func (f Frequency) String() string {
	if int(f) >= len(frequencyNames) {
		return ""
	}
	return frequencyNames[f]
}

var dayNames = [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// dayName returns the two-letter name a rule uses for a weekday.
func dayName(d time.Weekday) string { return dayNames[((int(d)%7)+7)%7] }

func parseDay(s string) (time.Weekday, bool) {
	for i, n := range dayNames {
		if equalFold(s, n) {
			return time.Weekday(i), true
		}
	}
	return 0, false
}

// WeekdayNum is one entry of BYDAY: a weekday, with the number of the one
// meant in the month or year when Ordinal is not 0.
type WeekdayNum struct {
	Ordinal int
	Day     time.Weekday
}

// RulePart is a part of a rule this package does not know.
type RulePart struct{ Name, Value string }

// Rule is a RECUR value (RFC 5545 section 3.3.10).
type Rule struct {
	Freq Frequency
	// Interval is at least 1.
	Interval int
	// Count is 0 when the rule states none.
	Count int
	// Until is zero when the rule states none.
	Until Time

	BySecond, ByMinute, ByHour []int
	ByDay                      []WeekdayNum
	ByMonthDay, ByYearDay      []int
	ByWeekNo, ByMonth          []int
	BySetPos                   []int

	// WeekStart counts only when HasWeekStart is set; weeks otherwise start on
	// Monday.
	WeekStart    time.Weekday
	HasWeekStart bool
	// RScale and Skip are the RFC 7529 parts, as written. Only the Gregorian
	// calendar can be expanded.
	RScale, Skip string
	// Other holds unknown parts.
	Other []RulePart
}

// maxRuleNumber bounds INTERVAL and COUNT.
const maxRuleNumber = 1<<31 - 1

// maxRuleBytes bounds the text of one rule.
const maxRuleBytes = 64 << 10

func ruleInts(s string, lo, hi int) ([]int, bool) {
	var out []int
	seen := map[int]bool{}
	for _, item := range strings.Split(s, ",") {
		n, err := strconv.Atoi(item)
		if err != nil || n < lo || n > hi || n == 0 && lo < 0 {
			return nil, false
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, true
}

// ParseRule reads a recurrence rule. tzid applies to a local UNTIL. A rule
// without a known FREQ, with a part given twice or with a number out of range
// is refused. Repeated list values are dropped.
func ParseRule(text, tzid string) (Rule, bool) {
	r := Rule{Interval: 1}
	if len(text) > maxRuleBytes {
		return Rule{}, false
	}
	var seen []string
	for _, part := range strings.Split(text, ";") {
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			return Rule{}, false
		}
		key := ascii.UpperASCII(name)
		switch key {
		case "FREQ":
			i := slices.Index(frequencyNames[:], ascii.UpperASCII(value))
			ok = i > 0
			r.Freq = Frequency(max(i, 0))
		case "INTERVAL", "COUNT":
			n, err := strconv.Atoi(value)
			ok = err == nil && n >= 1 && n <= maxRuleNumber
			if key == "COUNT" {
				r.Count = n
			} else {
				r.Interval = n
			}
		case "UNTIL":
			r.Until, ok = ParseTime(value, tzid)
		case "BYSECOND":
			r.BySecond, ok = ruleInts(value, 0, 60)
		case "BYMINUTE":
			r.ByMinute, ok = ruleInts(value, 0, 59)
		case "BYHOUR":
			r.ByHour, ok = ruleInts(value, 0, 23)
		case "BYMONTHDAY":
			r.ByMonthDay, ok = ruleInts(value, -31, 31)
		case "BYYEARDAY":
			r.ByYearDay, ok = ruleInts(value, -366, 366)
		case "BYWEEKNO":
			r.ByWeekNo, ok = ruleInts(value, -53, 53)
		case "BYMONTH":
			r.ByMonth, ok = ruleInts(value, 1, 12)
		case "BYSETPOS":
			r.BySetPos, ok = ruleInts(value, -366, 366)
		case "BYDAY":
			for _, item := range strings.Split(value, ",") {
				if len(item) < 2 {
					return Rule{}, false
				}
				d, dayOK := parseDay(item[len(item)-2:])
				w := WeekdayNum{Day: d}
				if num := item[:len(item)-2]; num != "" {
					n, err := strconv.Atoi(num)
					dayOK = dayOK && err == nil && n != 0 && n >= -53 && n <= 53
					w.Ordinal = n
				}
				if !dayOK {
					return Rule{}, false
				}
				if !slices.Contains(r.ByDay, w) {
					r.ByDay = append(r.ByDay, w)
				}
			}
		case "WKST":
			r.WeekStart, ok = parseDay(value)
			r.HasWeekStart = ok
		case "RSCALE":
			r.RScale = value
		case "SKIP":
			r.Skip = value
		default:
			r.Other = append(r.Other, RulePart{name, value})
			continue
		}
		if !ok || slices.Contains(seen, key) {
			return Rule{}, false
		}
		seen = append(seen, key)
	}
	return r, r.Freq != 0
}

// String returns the rule as written in a content line.
func (r Rule) String() string {
	var b strings.Builder
	b.WriteString("FREQ=" + r.Freq.String())
	if r.RScale != "" {
		b.WriteString(";RSCALE=" + r.RScale)
	}
	if !r.Until.IsZero() {
		b.WriteString(";UNTIL=" + r.Until.String())
	}
	if r.Count > 0 {
		b.WriteString(";COUNT=" + strconv.Itoa(r.Count))
	}
	if r.Interval > 1 {
		b.WriteString(";INTERVAL=" + strconv.Itoa(r.Interval))
	}
	list := func(name string, v []int) {
		for i, n := range v {
			if i == 0 {
				b.WriteString(";" + name + "=")
			} else {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(n))
		}
	}
	list("BYSECOND", r.BySecond)
	list("BYMINUTE", r.ByMinute)
	list("BYHOUR", r.ByHour)
	for i, d := range r.ByDay {
		if i == 0 {
			b.WriteString(";BYDAY=")
		} else {
			b.WriteByte(',')
		}
		if d.Ordinal != 0 {
			b.WriteString(strconv.Itoa(d.Ordinal))
		}
		b.WriteString(dayName(d.Day))
	}
	list("BYMONTHDAY", r.ByMonthDay)
	list("BYYEARDAY", r.ByYearDay)
	list("BYWEEKNO", r.ByWeekNo)
	list("BYMONTH", r.ByMonth)
	list("BYSETPOS", r.BySetPos)
	if r.HasWeekStart {
		b.WriteString(";WKST=" + dayName(r.WeekStart))
	}
	if r.Skip != "" {
		b.WriteString(";SKIP=" + r.Skip)
	}
	for _, p := range r.Other {
		b.WriteString(";" + p.Name + "=" + p.Value)
	}
	return b.String()
}
