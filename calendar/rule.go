package calendar

import (
	"cmp"
	"math/bits"
	"slices"
	"sort"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
)

// Wall-clock times are handled as seconds since the Unix epoch of the reading
// taken as UTC.
var maxSecond = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).Unix()

// ruleGen yields the wall-clock times of one rule from its start, in order,
// without COUNT or UNTIL (RFC 5545 section 3.3.10). It works period by period.
// A period is a set of days crossed with sets of hours, minutes and seconds,
// indexed rather than listed, so that one step does a bounded amount of work.
type ruleGen struct {
	r      cl.Rule // with the parts taken from the start filled in
	start  int64
	isDate bool
	k      int64 // period number

	days       []int64
	hs, ms, ss []int
	saved      [3][]int // the full sets while a short period narrows them
	pick       []int    // positions chosen by BYSETPOS
	// The weekdays BYDAY names without and with a number, one bit each, so that
	// most days are settled without searching the list.
	everyWeek, numbered uint8
	// For each weekday, a bit for each number BYDAY gives it, counted from the
	// front and from the back. No day has a number past 53.
	fromStart, fromEnd [7]uint64
	weekdaysOnly       bool // BYDAY without numbers is the only day part
	i, n               int

	empty, maxEmpty int
	budget          *int // shared allowance of empty work, when not nil
	limited         bool // ended by maxEmpty
	loads           int  // periods looked at
	exhausted       bool // ended by the budget
	done            bool
}

func sorted(v []int) []int {
	out := slices.Clone(v)
	slices.Sort(out)
	return out
}

func newRuleGen(r cl.Rule, start int64, isDate bool, maxEmpty int) ruleGen {
	t := time.Unix(start, 0).UTC()
	if r.Interval < 1 {
		r.Interval = 1
	}
	if len(r.ByDay) > 0 {
		hasOrdinal := slices.ContainsFunc(r.ByDay, func(d cl.WeekdayNum) bool { return d.Ordinal != 0 })
		if hasOrdinal && (r.Freq != cl.Monthly && r.Freq != cl.Yearly || len(r.ByWeekNo) > 0) {
			days := slices.Clone(r.ByDay)
			for i := range days {
				days[i].Ordinal = 0
			}
			r.ByDay = days
		}
	}
	g := ruleGen{start: start, isDate: isDate, maxEmpty: maxEmpty}
	noDay := len(r.ByDay) == 0 && len(r.ByMonthDay) == 0
	switch r.Freq {
	case cl.Yearly:
		if noDay && len(r.ByYearDay) == 0 {
			if len(r.ByWeekNo) > 0 {
				r.ByDay = []cl.WeekdayNum{{Day: t.Weekday()}}
			} else {
				if len(r.ByMonth) == 0 {
					r.ByMonth = []int{int(t.Month())}
				}
				r.ByMonthDay = []int{t.Day()}
			}
		}
	case cl.Monthly:
		if noDay {
			r.ByMonthDay = []int{t.Day()}
		}
	case cl.Weekly:
		if len(r.ByDay) == 0 {
			r.ByDay = []cl.WeekdayNum{{Day: t.Weekday()}}
		}
	}
	// Sorted, so that matching a day is a search and not a walk.
	r.ByMonthDay, r.ByYearDay, r.ByWeekNo = sorted(r.ByMonthDay), sorted(r.ByYearDay), sorted(r.ByWeekNo)
	r.ByDay = slices.Clone(r.ByDay)
	slices.SortFunc(r.ByDay, compareDays)
	for _, d := range r.ByDay {
		if d.Ordinal == 0 {
			g.everyWeek |= 1 << uint(d.Day)
		} else {
			g.numbered |= 1 << uint(d.Day)
			if uint(d.Day) < 7 && d.Ordinal > -64 && d.Ordinal < 64 {
				if d.Ordinal > 0 {
					g.fromStart[d.Day] |= 1 << d.Ordinal
				} else {
					g.fromEnd[d.Day] |= 1 << -d.Ordinal
				}
			}
		}
	}
	g.weekdaysOnly = g.everyWeek != 0 && g.numbered == 0 &&
		len(r.ByMonth)+len(r.ByMonthDay)+len(r.ByYearDay)+len(r.ByWeekNo) == 0
	if !r.HasWeekStart {
		r.WeekStart = time.Monday
	}
	// A time part expands where the frequency is coarser than it and limits
	// otherwise; an absent expanding part takes the start's value.
	times := func(v []int, finer cl.Frequency, own int) []int {
		if len(v) > 0 {
			return sorted(v)
		}
		if r.Freq >= finer {
			return []int{own}
		}
		return nil
	}
	if isDate {
		g.hs, g.ms, g.ss = []int{0}, []int{0}, []int{0}
		r.ByHour, r.ByMinute, r.BySecond = nil, nil, nil
	} else {
		g.hs = times(r.ByHour, cl.Daily, t.Hour())
		g.ms = times(r.ByMinute, cl.Hourly, t.Minute())
		g.ss = slices.DeleteFunc(times(r.BySecond, cl.Minutely, t.Second()), func(s int) bool { return s > 59 })
	}
	g.r = r
	return g
}

func compareDays(a, b cl.WeekdayNum) int {
	return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Ordinal, b.Ordinal))
}

// ignoresOrdinals reports a BYDAY number where the frequency allows none.
func ignoresOrdinals(r cl.Rule) bool {
	return (r.Freq != cl.Monthly && r.Freq != cl.Yearly || len(r.ByWeekNo) > 0) &&
		slices.ContainsFunc(r.ByDay, func(d cl.WeekdayNum) bool { return d.Ordinal != 0 })
}

// next returns the next instance at or after the start.
func (g *ruleGen) next() (int64, bool) {
	for !g.done {
		for g.i < g.n {
			w := g.nth(g.i)
			if w < g.start {
				// Instances are in order: find the first at or after the start
				// without walking to it.
				g.i += sort.Search(g.n-g.i, func(j int) bool { return g.nth(g.i+j) >= g.start })
				continue
			}
			g.i++
			if w > maxSecond {
				g.done = true
				return 0, false
			}
			g.empty = 0
			return w, true
		}
		g.load()
	}
	return 0, false
}

// load loads the next period, and reports whether there is one to read.
func (g *ruleGen) load() bool {
	if g.done {
		return false
	}
	if g.empty >= g.maxEmpty {
		g.limited, g.done = true, true
		return false
	}
	g.empty++
	g.loads++
	if !g.fill() {
		g.done = true
	} else if g.budget != nil && g.n == 0 {
		// Looking through a year's days costs more than through one.
		cost := 1
		if g.r.Freq == cl.Yearly {
			cost = 12
		}
		if *g.budget -= cost; *g.budget < 0 {
			g.exhausted, g.done = true, true
		}
	}
	return !g.done
}

// maxAround is far more periods than lie around any time in a rule whose
// onsets can be looked up.
const maxAround = 4 * maxZoneEmpty

// around returns the last instance at or before limit and the first after it.
// A period's instances are searched, not walked, so a dense rule costs no more
// than a sparse one, and no more than maxAround periods are looked at.
func (g *ruleGen) around(limit int64) (prev, next int64, hasPrev, hasNext bool) {
	for g.load() {
		if g.loads > maxAround {
			g.limited = true
			break
		}
		if g.n == 0 {
			continue
		}
		g.empty = 0
		first := sort.Search(g.n, func(i int) bool { return g.nth(i) >= g.start })
		after := sort.Search(g.n, func(i int) bool { return g.nth(i) > limit })
		if after > first {
			prev, hasPrev = g.nth(after-1), true
		}
		if i := max(first, after); i < g.n {
			if w := g.nth(i); w <= maxSecond {
				next, hasNext = w, true
			}
			return
		}
	}
	return
}

// nth returns the i-th instance of the loaded period.
func (g *ruleGen) nth(i int) int64 {
	if g.pick != nil {
		i = g.pick[i]
	}
	nm, ns := len(g.ms), len(g.ss)
	per := len(g.hs) * nm * ns
	rest := i % per
	return g.days[i/per] + int64(g.hs[rest/(nm*ns)]*3600+g.ms[rest/ns%nm]*60+g.ss[rest%ns])
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func dayOf(t int64) int64 { return floorDiv(t, day) * day }

func (g *ruleGen) weekStart(d int64) int64 {
	wd := time.Unix(d, 0).UTC().Weekday()
	return d - int64((int(wd)-int(g.r.WeekStart)+7)%7)*day
}

// step returns the unit and length of a sub-day period, and where periods are
// counted from.
func (g *ruleGen) step() (unit, step, base int64) {
	unit = 1
	switch g.r.Freq {
	case cl.Hourly:
		unit = 3600
	case cl.Minutely:
		unit = 60
	}
	return unit, unit * int64(g.r.Interval), floorDiv(g.start, unit) * unit
}

// seek skips the periods that end before target. It must not be used with
// COUNT.
func (g *ruleGen) seek(target int64) {
	if target <= g.start {
		return
	}
	target = min(target, maxSecond)
	a, b := time.Unix(g.start, 0).UTC(), time.Unix(target, 0).UTC()
	n := int64(g.r.Interval)
	var k int64
	switch g.r.Freq {
	case cl.Yearly:
		k = int64(b.Year()-a.Year()) / n
	case cl.Monthly:
		k = int64((b.Year()-a.Year())*12+int(b.Month())-int(a.Month())) / n
	case cl.Weekly:
		k = (target - g.start) / (7 * day) / n
	case cl.Daily:
		k = (target - g.start) / day / n
	default:
		_, step, base := g.step()
		k = (target - base) / step
	}
	g.k = max(g.k, k-1)
}

// fill loads period k and moves to the next, and reports whether the period
// begins within the years that can be written.
func (g *ruleGen) fill() bool {
	r := &g.r
	k := g.k
	g.k++
	g.days, g.pick, g.i, g.n = g.days[:0], nil, 0, 0
	if g.saved[0] != nil || g.saved[1] != nil || g.saved[2] != nil {
		g.hs, g.ms, g.ss = g.saved[0], g.saved[1], g.saved[2]
		g.saved = [3][]int{}
	}
	t := time.Unix(g.start, 0).UTC()
	n := int64(r.Interval)
	// named is the weekdays a day must be one of.
	named := g.everyWeek | g.numbered
	if named == 0 {
		named = 0x7f
	}
	try := func(d int64) {
		if named&(1<<uint(weekdayOf(d))) != 0 && (g.weekdaysOnly || g.match(d, dateOf(d))) {
			g.days = append(g.days, d)
		}
	}
	month := func(y, m int) {
		if len(r.ByMonth) > 0 && !slices.Contains(r.ByMonth, m) {
			return
		}
		// The dates of a month follow from its first, without converting each.
		first, c := firstOf(y, m)
		yearDay, weekday := c.yearDay, c.weekday
		// A single weekday is found once and then comes every seventh day.
		from, step := 0, 1
		if named&(named-1) == 0 {
			from, step = (bits.TrailingZeros8(uint8(named))-int(weekday)+7)%7, 7
		}
		for i := from; i < c.monthDays; i += step {
			wd := time.Weekday((int(weekday) + i) % 7)
			if named&(1<<uint(wd)) != 0 {
				d := first + int64(i)*day
				c.monthDay, c.yearDay, c.weekday = i+1, yearDay+i, wd
				if g.weekdaysOnly || g.match(d, c) {
					g.days = append(g.days, d)
				}
			}
		}
	}
	switch r.Freq {
	case cl.Yearly:
		y := int64(t.Year()) + k*n
		if y > 9999 {
			return false
		}
		for m := 1; m <= 12; m++ {
			month(int(y), m)
		}
	case cl.Monthly:
		m := int64(t.Year())*12 + int64(t.Month()) - 1 + k*n
		if m/12 > 9999 {
			return false
		}
		month(int(m/12), int(m%12)+1)
	case cl.Weekly:
		d := g.weekStart(dayOf(g.start)) + 7*day*k*n
		if d > maxSecond {
			return false
		}
		for j := range int64(7) {
			try(d + j*day)
		}
	case cl.Daily:
		d := dayOf(g.start) + day*k*n
		if d > maxSecond {
			return false
		}
		try(d)
	default:
		return g.fillShort(k)
	}
	g.count()
	return true
}

// fillShort loads an hour, minute or second. Where a whole day, hour or minute
// is ruled out, it moves straight past it.
func (g *ruleGen) fillShort(k int64) bool {
	r := &g.r
	unit, step, base := g.step()
	t := base + k*step
	if t > maxSecond {
		return false
	}
	skipTo := func(next int64) { g.k = max(g.k, (next-base+step-1)/step) }
	d := dayOf(t)
	if !g.match(d, dateOf(d)) {
		skipTo(d + day)
		return true
	}
	sec := int(t - d)
	h, m, s := sec/3600, sec/60%60, sec%60
	if g.isDate {
		g.days = append(g.days, d)
		g.count()
		// A day is one instance however often the rule steps within it.
		skipTo(d + day)
		return true
	}
	if len(r.ByHour) > 0 && !slices.Contains(r.ByHour, h) {
		if unit < 3600 {
			skipTo(d + int64(h+1)*3600)
		}
		return true
	}
	if unit < 3600 && len(r.ByMinute) > 0 && !slices.Contains(r.ByMinute, m) {
		if unit < 60 {
			skipTo(d + int64(sec/60+1)*60)
		}
		return true
	}
	if unit < 60 && len(r.BySecond) > 0 && !slices.Contains(r.BySecond, s) {
		return true
	}
	// Narrow the sets to this period's own values until the next one.
	g.saved = [3][]int{g.hs, g.ms, g.ss}
	g.hs = []int{h}
	if unit < 3600 {
		g.ms = []int{m}
	}
	if unit < 60 {
		g.ss = []int{s}
	}
	g.days = append(g.days, d)
	g.count()
	return true
}

// count sets the number of instances of the loaded period and applies BYSETPOS.
func (g *ruleGen) count() {
	g.n = len(g.days) * len(g.hs) * len(g.ms) * len(g.ss)
	if len(g.r.BySetPos) == 0 || g.n == 0 {
		return
	}
	pick := []int{}
	for _, p := range g.r.BySetPos {
		if p > 0 {
			p--
		} else {
			p += g.n
		}
		if p >= 0 && p < g.n {
			pick = append(pick, p)
		}
	}
	slices.Sort(pick)
	g.pick = slices.Compact(pick)
	g.n = len(g.pick)
}

// weekdayOf is the weekday of the day starting at d; 1 January 1970 was a
// Thursday.
func weekdayOf(d int64) time.Weekday {
	return time.Weekday((floorDiv(d, day)%7 + 11) % 7)
}

// date is what the day parts of a rule ask about one day.
type date struct {
	year, month, monthDay, yearDay, monthDays, yearDays int
	weekday                                             time.Weekday
}

func dateOf(d int64) date {
	t := time.Unix(d, 0).UTC()
	y, m, md := t.Date()
	c := date{year: y, month: int(m), monthDay: md, yearDay: t.YearDay(), weekday: t.Weekday(), monthDays: 31, yearDays: 365}
	leap := y%4 == 0 && (y%100 != 0 || y%400 == 0)
	if leap {
		c.yearDays = 366
	}
	switch m {
	case time.April, time.June, time.September, time.November:
		c.monthDays = 30
	case time.February:
		c.monthDays = 28
		if leap {
			c.monthDays = 29
		}
	}
	return c
}

// firstOf is what dateOf says of the first day of a month, and where that day
// starts.
func firstOf(y, m int) (int64, date) {
	// Count in years that begin in March, so that a leap day comes last.
	yy, mm := int64(y), int64(m)-3
	if mm < 0 {
		yy, mm = yy-1, mm+12
	}
	era := floorDiv(yy, 400)
	yoe := yy - era*400
	days := era*146097 + yoe*365 + yoe/4 - yoe/100 + (153*mm+2)/5 - 719468
	c := date{year: y, month: m, monthDay: 1, yearDay: yearDaysBefore[m-1] + 1, weekday: weekdayOf(days * day),
		monthDays: yearDaysBefore[m] - yearDaysBefore[m-1], yearDays: 365}
	if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
		c.yearDays = 366
		if m == 2 {
			c.monthDays = 29
		} else if m > 2 {
			c.yearDay++
		}
	}
	return days * day, c
}

var yearDaysBefore = [13]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334, 365}

// either reports whether a list names the n-th of count, from either end. An
// empty list names them all.
func either(list []int, n, count int) bool {
	if len(list) == 0 {
		return true
	}
	_, fromStart := slices.BinarySearch(list, n)
	_, fromEnd := slices.BinarySearch(list, n-count-1)
	return fromStart || fromEnd
}

// match applies the day parts to one day, c being the date of d.
func (g *ruleGen) match(d int64, c date) bool {
	r := &g.r
	if len(r.ByMonth) > 0 && !slices.Contains(r.ByMonth, c.month) {
		return false
	}
	if !either(r.ByMonthDay, c.monthDay, c.monthDays) || !either(r.ByYearDay, c.yearDay, c.yearDays) {
		return false
	}
	if len(r.ByWeekNo) > 0 {
		// Week 1 is the first with four or more days in the year.
		firstWeek := func(year int) int64 {
			return g.weekStart(time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC).Unix())
		}
		ws := g.weekStart(d)
		wy := time.Unix(ws+3*day, 0).UTC().Year()
		first := firstWeek(wy)
		if !either(r.ByWeekNo, int((ws-first)/(7*day))+1, int((firstWeek(wy+1)-first)/(7*day))) {
			return false
		}
	}
	if len(r.ByDay) == 0 {
		return true
	}
	bit := uint8(1) << uint(c.weekday)
	if g.everyWeek&bit != 0 {
		return true
	}
	if g.numbered&bit == 0 {
		return false
	}
	// Numbered weekdays count within the month, or the year for a yearly rule
	// without BYMONTH.
	pos, count := c.monthDay, c.monthDays
	if r.Freq == cl.Yearly && len(r.ByMonth) == 0 {
		pos, count = c.yearDay, c.yearDays
	}
	return g.fromStart[c.weekday]&(1<<((pos-1)/7+1)) != 0 || g.fromEnd[c.weekday]&(1<<((count-pos)/7+1)) != 0
}
