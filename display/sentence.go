package display

import (
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	cl "recursiveai.org/go/onemail/contentline"
)

var (
	weekdayOrder = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday}
	ordinals     = map[int]string{1: "first", 2: "second", 3: "third", 4: "fourth", 5: "fifth", -1: "last",
		-2: "second to last", -3: "third to last", -4: "fourth to last", -5: "fifth to last"}
)

const customRule = "Repeats (custom rule)"

// joinWords writes "a", "a and b" or "a, b and c".
func joinWords(w []string) string {
	if len(w) < 2 {
		return strings.Join(w, "")
	}
	return strings.Join(w[:len(w)-1], ", ") + " and " + w[len(w)-1]
}

func every(interval int, one, unit string) string {
	if interval <= 1 {
		return one
	}
	return "Every " + strconv.Itoa(interval) + " " + unit + "s"
}

// describeRule gives an English sentence for a rule, only when the sentence
// says exactly what the rule does. The start is the series' first time.
func describeRule(r cl.Rule, start cl.Time) (string, bool) {
	if len(r.BySecond)+len(r.ByMinute)+len(r.ByHour)+len(r.ByYearDay)+len(r.ByWeekNo)+len(r.Other) > 0 ||
		r.RScale != "" || r.Skip != "" || r.Count > 0 && r.Until.Kind != 0 ||
		len(r.ByDay) > 14 || len(r.ByMonthDay) > 31 || len(r.ByMonth) > 1 || len(r.BySetPos) > 1 {
		return "", false
	}
	// Days of the week by ordinal.
	var days [7]bool
	plain := true
	for _, d := range r.ByDay {
		days[d.Day] = true
		plain = plain && d.Ordinal == 0
	}
	var dayNames []string
	for _, d := range weekdayOrder {
		if days[d] {
			dayNames = append(dayNames, d.String())
		}
	}
	weekdays := len(dayNames) == 5 && !days[time.Saturday] && !days[time.Sunday]
	noDates := len(r.ByMonthDay) == 0 && len(r.ByMonth) == 0 && len(r.BySetPos) == 0
	noBy := noDates && len(r.ByDay) == 0
	var out string
	switch r.Freq {
	case cl.Hourly:
		if !noBy {
			return "", false
		}
		out = every(r.Interval, "Hourly", "hour")
	case cl.Minutely:
		if !noBy {
			return "", false
		}
		out = every(r.Interval, "Every minute", "minute")
	case cl.Daily:
		switch {
		case noBy:
			out = every(r.Interval, "Daily", "day")
		case noDates && plain && weekdays && r.Interval <= 1:
			out = "Every weekday"
		default:
			return "", false
		}
	case cl.Weekly:
		if !noDates || !plain || start.Kind == 0 {
			return "", false
		}
		if len(dayNames) == 0 {
			dayNames = []string{start.Wall.Weekday().String()}
		}
		// With an interval, which week a day falls in depends on where weeks
		// start. Monday and Sunday starts agree unless a Sunday is involved.
		if r.Interval > 1 && len(dayNames) > 1 && r.HasWeekStart && r.WeekStart != time.Monday &&
			(r.WeekStart != time.Sunday || days[time.Sunday] || start.Wall.Weekday() == time.Sunday) {
			return "", false
		}
		out = every(r.Interval, "Weekly", "week") + " on " + joinWords(dayNames)
	case cl.Monthly:
		if len(r.ByMonth) > 0 {
			return "", false
		}
		on, ok := describeMonthDays(r, start, plain, dayNames, weekdays, days)
		if !ok {
			return "", false
		}
		out = every(r.Interval, "Monthly", "month") + " on " + on
	case cl.Yearly:
		on, ok := describeYearDays(r, start, plain)
		if !ok {
			return "", false
		}
		out = every(r.Interval, "Yearly", "year") + " on " + on
	default:
		return "", false
	}
	switch {
	case r.Count == 1:
		out += ", 1 time"
	case r.Count > 1:
		out += ", " + strconv.Itoa(r.Count) + " times"
	case r.Until.Kind != 0:
		out += ", until " + r.Until.Wall.Format("2 Jan 2006")
	}
	return out, true
}

func describeMonthDays(r cl.Rule, start cl.Time, plain bool, dayNames []string, weekdays bool, days [7]bool) (string, bool) {
	switch {
	case len(r.ByDay) == 0 && len(r.BySetPos) == 0:
		list := r.ByMonthDay
		if len(list) == 0 {
			if start.Kind == 0 {
				return "", false
			}
			list = []int{start.Wall.Day()}
		}
		var words []string
		for _, d := range list {
			switch {
			case d > 0:
				words = append(words, "day "+strconv.Itoa(d))
			case d == -1:
				words = append(words, "the last day")
			case ordinals[d] != "":
				words = append(words, "the "+ordinals[d]+" day")
			default:
				return "", false
			}
		}
		return joinWords(words), true
	case len(r.ByMonthDay) > 0:
	case len(r.BySetPos) == 0:
		var words []string
		for _, d := range r.ByDay {
			if ordinals[d.Ordinal] == "" {
				return "", false
			}
			words = append(words, "the "+ordinals[d.Ordinal]+" "+d.Day.String())
		}
		return joinWords(words), true
	case plain && ordinals[r.BySetPos[0]] != "":
		what := ""
		switch {
		case len(dayNames) == 1:
			what = dayNames[0]
		case weekdays:
			what = "weekday"
		case len(dayNames) == 2 && days[time.Saturday] && days[time.Sunday]:
			what = "weekend day"
		case len(dayNames) == 7:
			what = "day"
		default:
			return "", false
		}
		return "the " + ordinals[r.BySetPos[0]] + " " + what, true
	}
	return "", false
}

func describeYearDays(r cl.Rule, start cl.Time, plain bool) (string, bool) {
	if len(r.BySetPos) > 0 || start.Kind == 0 {
		return "", false
	}
	month := start.Wall.Month()
	if len(r.ByMonth) == 1 {
		if r.ByMonth[0] < 1 || r.ByMonth[0] > 12 {
			return "", false
		}
		month = time.Month(r.ByMonth[0])
	}
	if len(r.ByDay) > 0 {
		if len(r.ByMonth) != 1 || len(r.ByDay) != 1 || len(r.ByMonthDay) > 0 || plain || ordinals[r.ByDay[0].Ordinal] == "" {
			return "", false
		}
		return "the " + ordinals[r.ByDay[0].Ordinal] + " " + r.ByDay[0].Day.String() + " of " + month.String(), true
	}
	list := r.ByMonthDay
	if len(list) == 0 {
		list = []int{start.Wall.Day()}
	} else if len(r.ByMonth) == 0 {
		return "", false // every month of the year
	}
	if len(list) == 1 && list[0] == -1 {
		return "the last day of " + month.String(), true
	}
	var words []string
	for _, d := range list {
		if d < 1 {
			return "", false
		}
		words = append(words, strconv.Itoa(d))
	}
	return joinWords(words) + " " + month.String(), true
}

// describeSeries returns the recurrence sentence of a component: "" when it
// does not repeat, and ok false when it repeats in a way no sentence says.
func describeSeries(c *calendar.Component) (string, bool) {
	rules := c.Properties("RRULE")
	rdates := len(c.Properties("RDATE"))
	switch {
	case len(rules) == 0 && rdates == 0:
		return "", false
	case len(rules) == 0:
		return "Repeats on selected dates", true
	case len(rules) == 1 && rdates == 0 && len(c.Rules()) == 1:
		rule := c.Rules()[0]
		start := c.Start()
		// UNTIL is given in UTC for a zoned series; its date is the zone's.
		if rule.Until.Kind == cl.TimeUTC && start.Kind == cl.TimeZoned {
			if z, ok := c.Calendar().Zones().Resolve(start.TZID); ok {
				rule.Until.Wall = z.Local(rule.Until.Wall)
			}
		}
		if s, ok := describeRule(rule, start); ok {
			return s, true
		}
	}
	return customRule, false
}
