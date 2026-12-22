package convert

import (
	"math"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

type zoneYear struct {
	id   string
	year int
}

// exceptionClass is the class of the message that holds a changed instance
// (MS-OXOCAL section 2.2.10.1).
const exceptionClass = "IPM.OLE.CLASS.{00061055-0000-0000-C000-000000000046}"

// rule works out the rule a zone follows in one year: its offsets and, when it
// changes twice, when. It reports false once the calendar has asked for too
// many.
func (ic *importCal) rule(z *calendar.Zone, year int) (mapi.TimeZoneRule, bool) {
	key := zoneYear{z.ID, year}
	if r, ok := ic.sampled[key]; ok {
		return r, true
	}
	if ic.samples <= 0 {
		return mapi.TimeZoneRule{}, false
	}
	ic.samples--

	type change struct {
		at            time.Time
		before, after time.Duration
	}
	var changes []change
	from := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	offset := z.Offset(from)
	for t := from; t.Year() == year && len(changes) < 3; t = t.AddDate(0, 0, 1) {
		next := t.AddDate(0, 0, 1)
		after := z.Offset(next)
		if after == offset {
			continue
		}
		low, high := t, next
		for high.Sub(low) > time.Minute {
			mid := low.Add(high.Sub(low) / 2).Truncate(time.Minute)
			if z.Offset(mid) == offset {
				low = mid
			} else {
				high = mid
			}
		}
		changes = append(changes, change{high, offset, after})
		offset = after
	}

	minutes := func(d time.Duration) int32 { return int32(d / time.Minute) }
	r := mapi.TimeZoneRule{Year: uint16(year)}
	if len(changes) == 2 && changes[0].after == changes[1].before && changes[1].after == changes[0].before {
		standard := min(changes[0].before, changes[0].after)
		daylight := max(changes[0].before, changes[0].after)
		r.Bias, r.DaylightBias = -minutes(standard), -minutes(daylight-standard)
		for _, c := range changes {
			// The date of a change is read on the clock in force before it.
			wall := c.at.Add(c.before)
			week := (wall.Day()-1)/7 + 1
			if wall.AddDate(0, 0, 7).Month() != wall.Month() {
				week = 5
			}
			date := mapi.SystemTime{Month: uint16(wall.Month()), DayOfWeek: uint16(wall.Weekday()), Day: uint16(week),
				Hour: uint16(wall.Hour()), Minute: uint16(wall.Minute())}
			if c.after > c.before {
				r.DaylightDate = date
			} else {
				r.StandardDate = date
			}
		}
	} else {
		r.Bias = -minutes(z.Offset(time.Date(year, 7, 1, 0, 0, 0, 0, time.UTC)))
	}
	ic.sampled[key] = r
	return r, true
}

func sameRule(a, b mapi.TimeZoneRule) bool {
	return a.Bias == b.Bias && a.DaylightBias == b.DaylightBias && a.StandardDate == b.StandardDate && a.DaylightDate == b.DaylightDate
}

// definition returns the time zone definition of a zone from one year to
// another, with a rule for each year the rules change (MS-OXOCAL section
// 2.2.1.41).
func (e *eventImport) definition(z *calendar.Zone, first, last int) *mapi.TimeZoneDefinition {
	// The structure holds years from 1601 in 16 bits.
	first = max(min(first, 30_000), 1601)
	last = max(min(last, first+200), first)
	// The key name is the Windows name of the zone (MS-OXOCAL section
	// 2.2.1.41): Outlook shows the item in its own zone when it does not know
	// the name.
	d := &mapi.TimeZoneDefinition{KeyName: z.ID}
	if name, ok := calendar.WindowsZone(z.ID); ok {
		d.KeyName = name
	}
	for year := first; year <= last; year++ {
		r, ok := e.rule(z, year)
		if !ok {
			e.lose("VTIMEZONE", item.LossApproximated, CodeLimitExceeded, "too many years of time zone rules")
			break
		}
		if len(d.Rules) > 0 && sameRule(d.Rules[len(d.Rules)-1], r) {
			continue
		}
		if len(d.Rules) >= e.c.limits.MaxTimeZoneRules {
			e.lose("VTIMEZONE", item.LossApproximated, CodeLimitExceeded, "more time zone rules than the limit allows")
			break
		}
		d.Rules = append(d.Rules, r)
	}
	if len(d.Rules) == 0 {
		return nil
	}
	// TZRULE_FLAG_EFFECTIVE_TZREG.
	d.Rules[0].Flags = 2
	return d
}

func definitionProperty(o *mapi.Object, k mapi.Key, d *mapi.TimeZoneDefinition) {
	if d == nil {
		return
	}
	if b, err := d.MarshalBinary(); err == nil {
		set(o, mapi.Binary(k, b))
	}
}

// zoneProperties records the zones a single appointment was set in.
func (e *eventImport) zoneProperties(o *mapi.Object, start, end *calendar.Zone, year int) {
	definitionProperty(o, mapi.PidLidAppointmentTimeZoneDefinitionStartDisplay, e.definition(start, year, year))
	if end == nil {
		end = start
	}
	definitionProperty(o, mapi.PidLidAppointmentTimeZoneDefinitionEndDisplay, e.definition(end, year, year))
	// The structure older clients read holds the zone of the start.
	if d := e.definition(start, year, year); d != nil {
		zoneStruct(o, d.Rules[0])
	}
}

func zoneStruct(o *mapi.Object, rule mapi.TimeZoneRule) {
	s := mapi.TimeZoneStruct{Rule: rule}
	if b, err := s.MarshalBinary(); err == nil {
		set(o, mapi.Binary(mapi.PidLidTimeZoneStruct, b))
	}
}

func ruleWeekdays(days []cl.WeekdayNum) (mask uint32, ordinals int, ordinal int) {
	for _, d := range days {
		mask |= 1 << int(d.Day)
		if d.Ordinal != 0 {
			ordinals++
			ordinal = d.Ordinal
		}
	}
	return mask, ordinals, ordinal
}

// patternOf returns the Outlook pattern of a rule whose series starts on the
// given wall clock time, by the templates of MS-OXCICAL section 2.1.3.2.2. The
// pattern does not end. When there is none, why says which part has no place.
func patternOf(r cl.Rule, start time.Time) (p *mapi.RecurrencePattern, why string) {
	switch {
	case r.Freq < cl.Daily:
		return nil, "a frequency below a day"
	case len(r.BySecond) > 0 || len(r.ByYearDay) > 0 || len(r.ByWeekNo) > 0 || r.RScale != "" || r.Skip != "" || len(r.Other) > 0:
		return nil, "parts outside the templates"
	case len(r.ByHour) > 1 || len(r.ByMinute) > 1 || len(r.ByMonthDay) > 1 || len(r.ByMonth) > 1 || len(r.BySetPos) > 1:
		return nil, "several values where one is allowed"
	}
	p = &mapi.RecurrencePattern{ReaderVersion: 0x3004, WriterVersion: 0x3004, FirstDayOfWeek: 1, EndType: mapi.EndNever}
	if r.HasWeekStart {
		p.FirstDayOfWeek = uint32(r.WeekStart)
	}
	interval := max(r.Interval, 1)
	mask, ordinals, ordinal := ruleWeekdays(r.ByDay)
	unused := func() (*mapi.RecurrencePattern, string) { return nil, "a part the frequency has no use for" }

	freq := r.Freq
	// A yearly BYMONTHDAY with no BYMONTH is in every month (RFC 5545 section
	// 3.3.10).
	if freq == cl.Yearly && len(r.ByMonth) == 0 && len(r.ByMonthDay) == 1 && len(r.ByDay) == 0 && interval == 1 {
		freq = cl.Monthly
	}
	switch freq {
	case cl.Daily:
		if len(r.ByMonth) > 0 || len(r.ByMonthDay) > 0 || len(r.BySetPos) > 0 || ordinals > 0 || mask != 0 && interval != 1 {
			return unused()
		}
		if interval > 999 {
			return nil, "an interval beyond Outlook's"
		}
		p.Frequency, p.PatternType, p.Period = mapi.FrequencyDaily, mapi.PatternDay, uint32(interval)*1440
		if mask != 0 {
			p.Frequency, p.PatternType, p.Period, p.Weekdays = mapi.FrequencyWeekly, mapi.PatternWeek, 1, mask
		}
	case cl.Weekly:
		if len(r.ByMonth) > 0 || len(r.ByMonthDay) > 0 || len(r.BySetPos) > 0 || ordinals > 0 {
			return unused()
		}
		if interval > 99 {
			return nil, "an interval beyond Outlook's"
		}
		if mask == 0 {
			mask = 1 << int(start.Weekday())
		}
		p.Frequency, p.PatternType, p.Period, p.Weekdays = mapi.FrequencyWeekly, mapi.PatternWeek, uint32(interval), mask
	default:
		month := int(start.Month())
		if freq == cl.Monthly {
			if len(r.ByMonth) > 0 {
				return unused()
			}
			if interval > 99 {
				return nil, "an interval beyond Outlook's"
			}
			p.Frequency, p.Period = mapi.FrequencyMonthly, uint32(interval)
		} else {
			if len(r.ByMonth) == 0 && len(r.ByDay) > 0 {
				return nil, "the year's own weekday count"
			}
			if interval > 8 {
				return nil, "an interval beyond Outlook's"
			}
			// RFC 5545 section 3.3.10: with no BYMONTH, a yearly BYMONTHDAY is in
			// every month of its years. Only every year has a monthly pattern.
			if len(r.ByMonth) == 0 && len(r.ByMonthDay) > 0 {
				return nil, "a day of every month, not every year"
			}
			if len(r.ByMonth) == 1 {
				month = r.ByMonth[0]
			}
			p.Frequency, p.Period = mapi.FrequencyYearly, uint32(interval)*12
		}
		switch {
		case len(r.ByDay) > 0:
			nth := ordinal
			switch {
			case len(r.ByMonthDay) > 0 || ordinals > 1 || ordinals == 1 && (len(r.ByDay) > 1 || len(r.BySetPos) > 0):
				return unused()
			case ordinals == 0 && len(r.BySetPos) == 1:
				nth = r.BySetPos[0]
			case ordinals == 0:
				return nil, "weekdays with no position in the month"
			}
			if nth == -1 {
				nth = 5
			} else if nth < 1 || nth > 4 {
				return nil, "a weekday position outside first to fourth and last"
			}
			p.PatternType, p.Weekdays, p.Nth = mapi.PatternMonthNth, mask, uint32(nth)
		default:
			if len(r.BySetPos) > 0 {
				return unused()
			}
			dayOfMonth := start.Day()
			if len(r.ByMonthDay) == 1 {
				dayOfMonth = r.ByMonthDay[0]
			}
			switch {
			case dayOfMonth == -1:
				p.PatternType, p.DayOfMonth = mapi.PatternMonthEnd, 31
			case dayOfMonth >= 1 && dayOfMonth <= 31:
				p.PatternType, p.DayOfMonth = mapi.PatternMonth, uint32(dayOfMonth)
			default:
				return nil, "a day counted from the end of the month"
			}
		}
		if freq == cl.Yearly {
			if month < 1 || month > 12 {
				return nil, "no such month"
			}
			// The first day of the pattern is in the month of the rule.
			year := start.Year()
			if month < int(start.Month()) {
				year++
			}
			if month != int(start.Month()) {
				start = time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
			}
		}
	}
	p.StartDate = mapi.MinutesOf(day(start))
	p.FirstDateTime = p.FirstDateTimeFor(start)
	return p, ""
}

// endPattern ends a pattern as its rule says. until is the latest start of an
// instance, as wall clock time, and offset the time of day of the series. It
// returns the last day of the series, the zero time when it has no end.
func (e *eventImport) endPattern(p *mapi.RecurrencePattern, r cl.Rule, until time.Time, offset time.Duration) (time.Time, bool) {
	if r.Count == 0 && until.IsZero() {
		p.EndType, p.EndDate, p.OccurrenceCount = mapi.EndNever, mapi.NeverEnds, 10
		return time.Time{}, true
	}
	var last time.Time
	n := 0
	for d := range p.Days() {
		if !until.IsZero() && d.Add(offset).After(until) {
			break
		}
		last, n = d, n+1
		if e.walk--; e.walk < 0 {
			return time.Time{}, false
		}
		if r.Count > 0 && n >= r.Count {
			break
		}
	}
	if n == 0 {
		return time.Time{}, false
	}
	p.EndType = mapi.EndByCount
	if r.Count == 0 {
		p.EndType = mapi.EndByDate
	}
	p.EndDate, p.OccurrenceCount = mapi.MinutesOf(last), uint32(n)
	return last, true
}

// onPattern reports whether a day is one of the series.
func onPattern(p *mapi.RecurrencePattern, last, d time.Time) bool {
	m := mapi.MinutesOf(day(d))
	return d.Year() >= 1601 && d.Year() <= 4500 && m >= p.StartDate && (last.IsZero() || !d.After(last.Add(24*time.Hour-1))) && p.Allows(d)
}

// recurrence returns the rule of a component, or reports why there is none.
func (e *eventImport) recurrence(v *calendar.Component) (cl.Rule, bool) {
	lines := e.props(v, "RRULE")
	if len(lines) == 0 {
		return cl.Rule{}, false
	}
	if len(lines) > 1 {
		e.lose("RRULE", item.LossDropped, CodeMultipleRRules, "an item has one recurrence")
		return cl.Rule{}, false
	}
	rules := v.Rules()
	if len(rules) != 1 {
		e.lose("RRULE", item.LossDropped, CodeRecurrenceNotMapped, "the rule cannot be read")
		return cl.Rule{}, false
	}
	return rules[0], true
}

// dates returns the values of EXDATE or RDATE, no more than the limit.
func (e *eventImport) dates(list []cl.Time, name string) []cl.Time {
	if len(list) > e.c.limits.MaxInstanceDates {
		e.lose(name, item.LossDropped, CodeLimitExceeded, "more dates than the limit allows")
		return list[:e.c.limits.MaxInstanceDates]
	}
	return list
}

// series makes the item a recurring appointment when the rule fits, and
// reports whether it did.
func (e *eventImport) series(m *mapi.Message, v *calendar.Component, overrides []*calendar.Component, d *details) bool {
	e.props(v, "EXDATE")
	e.props(v, "RDATE")
	exdates := e.dates(v.ExceptionDates(), "EXDATE")
	rdates := e.dates(v.Dates(), "RDATE")
	if len(v.Periods()) > 0 {
		e.lose("RDATE", item.LossDropped, CodeRDatePeriodNotCarried, "an instance has the length of its series")
	}
	unused := func() bool {
		if len(exdates) > 0 || len(rdates) > 0 {
			e.lose("EXDATE", item.LossDropped, CodeDatesWithoutRecurrence, "there is no series for the dates")
		}
		return false
	}
	rule, ok := e.recurrence(v)
	if !ok {
		return unused()
	}
	refuse := func(why string) bool {
		e.lose("RRULE", item.LossDropped, CodeRecurrenceNotMapped, why)
		return unused()
	}

	// The series keeps wall clock times of its zone, in whole minutes.
	local := wallIn(d.zone, d.start)
	length := d.end.Sub(d.start)
	if d.zone != nil && !d.allDay {
		length = wallIn(d.zone, d.end).Sub(local)
	}
	if local.Year() < 1601 || local.Year() > 4500 {
		return refuse("the series starts outside the years Outlook holds")
	}
	hour, minute := local.Hour(), local.Minute()
	if len(rule.ByHour) == 1 && !d.allDay {
		hour = rule.ByHour[0]
	}
	if len(rule.ByMinute) == 1 && !d.allDay {
		minute = rule.ByMinute[0]
	}
	if local.Second() != 0 || length%time.Minute != 0 {
		e.lose("DTSTART", item.LossApproximated, CodeSubMinuteTimeDropped, "a series keeps whole minutes")
	}
	offset := time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute
	if d.allDay {
		offset = 0
	}
	p, why := patternOf(rule, day(local))
	if p == nil {
		return refuse(why)
	}
	var until time.Time
	if !rule.Until.IsZero() {
		switch rule.Until.Kind {
		case cl.TimeUTC:
			until = wallIn(d.zone, rule.Until.Wall)
		case cl.TimeDate:
			until = rule.Until.Wall.Add(24*time.Hour - time.Second)
		default:
			until = rule.Until.Wall
		}
	}
	last, ok := e.endPattern(p, rule, until, offset)
	if !ok {
		if e.walk < 0 {
			e.lose("RRULE", item.LossDropped, CodeLimitExceeded, "the series of the calendar are too long")
		}
		return refuse("the series has no instance that can be stored")
	}
	first, found := p.FirstDay()
	if !found {
		return refuse("the pattern has no day")
	}
	switch {
	case !first.Equal(day(local)):
		e.lose("RRULE", item.LossApproximated, CodeAmbiguousFirstInstance, "DTSTART is not a day of the pattern")
	case !d.allDay && (hour != local.Hour() || minute != local.Minute()):
		// BYHOUR or BYMINUTE moves the series off the time it starts at.
		e.lose("RRULE", item.LossApproximated, CodeAmbiguousFirstInstance, "DTSTART is not at the time of the rule")
	}
	if p.PatternType == mapi.PatternMonth && p.DayOfMonth > 28 && (p.Frequency == mapi.FrequencyMonthly || first.Month() == time.February) {
		e.lose("RRULE", item.LossApproximated, CodeAmbiguousShortMonth, "Outlook takes the last day of a month too short")
	}

	blob := mapi.AppointmentRecurrence{Pattern: *p, ReaderVersion2: 0x3006, WriterVersion2: 0x3009,
		StartTimeOffset: uint32(offset / time.Minute), EndTimeOffset: uint32(offset/time.Minute) + uint32(minutesBetween(time.Unix(0, 0), time.Unix(0, 0).Add(length)))}

	// at returns a date of the calendar as wall clock time of the series.
	at := func(t cl.Time, name string) time.Time {
		if t.Kind == cl.TimeDate || t.Kind == cl.TimeFloating {
			return t.Wall
		}
		u, _ := e.instant(t, name)
		return wallIn(d.zone, u)
	}
	var deleted, modified []mapi.Minutes
	gone := map[mapi.Minutes]bool{}
	var removed []time.Time // the days of the EXDATEs, in order
	for _, t := range exdates {
		w := at(t, "EXDATE")
		if !onPattern(p, last, w) {
			e.lose("EXDATE", item.LossDropped, CodeExdateNotOnPattern, "the series does not occur on that day")
			continue
		}
		if key := mapi.MinutesOf(day(w)); !gone[key] {
			gone[key] = true
			deleted = append(deleted, key)
			removed = append(removed, day(w))
		}
	}

	messages := map[mapi.Minutes]*mapi.Message{} // by the start of the exception
	room := func() bool {
		if len(blob.Exceptions) < min(e.c.limits.MaxExceptions, math.MaxUint16) {
			return true
		}
		e.lose("RECURRENCE-ID", item.LossDropped, CodeLimitExceeded, "more changed instances than the limit allows")
		return false
	}
	changed := map[mapi.Minutes]bool{} // by original day
	for _, o := range overrides {
		e.prop(o, "RECURRENCE-ID")
		rid := o.RecurrenceID()
		original := at(rid, "RECURRENCE-ID")
		key := mapi.MinutesOf(day(original))
		if o.Component.Property("DTSTART") == nil || o.Start().IsZero() {
			e.lose("RECURRENCE-ID", item.LossDropped, CodeOverrideWithoutTimes, "a changed instance states its times")
			continue
		}
		if !onPattern(p, last, original) || changed[key] {
			e.lose("RECURRENCE-ID", item.LossDropped, CodeOverrideNotOnPattern, "the series does not occur on that day")
			continue
		}
		if line := o.Component.Property("RECURRENCE-ID"); line != nil {
			if r, _ := line.Param("RANGE"); strings.EqualFold(r, "THISANDFUTURE") {
				e.lose("RECURRENCE-ID", item.LossApproximated, CodeRangeThisAndFutureNotCarried, "only the one instance is changed")
			}
		}
		if !room() {
			break
		}
		changed[key] = true
		x, inner := e.override(o, d, day(original).Add(offset))
		blob.Exceptions = append(blob.Exceptions, x)
		messages[x.Start] = inner
		if !gone[key] {
			gone[key] = true
			deleted = append(deleted, key)
		}
		modified = append(modified, mapi.MinutesOf(day(x.Start.Time())))
	}
	// An added date stands for the new place of a removed instance.
	moved := 0
	for _, t := range rdates {
		for moved < len(removed) && changed[mapi.MinutesOf(removed[moved])] {
			moved++
		}
		if moved >= len(removed) || !room() {
			e.lose("RDATE", item.LossDropped, CodeRDateWithoutException, "an added instance replaces a removed one")
			break
		}
		w := at(t, "RDATE")
		if t.Kind == cl.TimeDate {
			w = w.Add(offset)
		}
		original := removed[moved].Add(offset)
		x := mapi.Exception{Start: mapi.MinutesOf(w), End: mapi.MinutesOf(w.Add(length)), OriginalStart: mapi.MinutesOf(original)}
		blob.Exceptions = append(blob.Exceptions, x)
		modified = append(modified, mapi.MinutesOf(day(w)))
		changed[mapi.MinutesOf(removed[moved])] = true
		moved++
	}
	slices.Sort(deleted)
	slices.Sort(modified)
	slices.SortStableFunc(blob.Exceptions, func(a, b mapi.Exception) int { return int(int64(a.Start) - int64(b.Start)) })
	blob.Pattern.DeletedDates, blob.Pattern.ModifiedDates = deleted, modified

	o := &m.Object
	instant := func(wall time.Time) time.Time {
		if d.zone == nil {
			return wall
		}
		u, _ := d.zone.UTC(wall)
		return u
	}
	start := instant(first.Add(offset))
	end := instant(first.Add(offset + length))
	kind := int32(1)
	switch p.Frequency {
	case mapi.FrequencyWeekly:
		kind = 2
	case mapi.FrequencyMonthly:
		kind = 3
	case mapi.FrequencyYearly:
		kind = 4
	}
	set(o,
		mapi.Time(mapi.PidLidAppointmentStartWhole, start), mapi.Time(mapi.PidLidAppointmentEndWhole, end),
		mapi.Time(mapi.PidLidCommonStart, start), mapi.Time(mapi.PidLidCommonEnd, end),
		mapi.Time(mapi.PidTagStartDate, start), mapi.Time(mapi.PidTagEndDate, end),
		mapi.Time(mapi.PidLidClipStart, instant(first)),
		mapi.Bool(mapi.PidLidRecurring, true), mapi.Int32(mapi.PidLidRecurrenceType, kind),
		mapi.Binary(mapi.PidLidAppointmentRecur, blob.Append(nil)))
	if !last.IsZero() {
		set(o, mapi.Time(mapi.PidLidClipEnd, instant(last)))
	}

	if z := d.zone; z != nil && !d.allDay {
		lastYear := first.Year() + 30
		if !last.IsZero() {
			lastYear = last.Year()
		}
		definition := e.definition(z, first.Year(), lastYear)
		definitionProperty(o, mapi.PidLidAppointmentTimeZoneDefinitionStartDisplay, definition)
		definitionProperty(o, mapi.PidLidAppointmentTimeZoneDefinitionEndDisplay, definition)
		if definition != nil {
			recur := *definition
			recur.Rules = slices.Clone(definition.Rules)
			// TZRULE_FLAG_RECUR_CURRENT_TZREG as well.
			recur.Rules[0].Flags = 3
			definitionProperty(o, mapi.PidLidAppointmentTimeZoneDefinitionRecur, &recur)
			zoneStruct(o, recur.Rules[0])
			set(o, mapi.String(mapi.PidLidTimeZoneDescription, z.ID))
		}
	}

	for _, x := range blob.Exceptions {
		inner := messages[x.Start]
		if inner == nil {
			continue
		}
		delete(messages, x.Start)
		a := mapi.NewAttachment(
			mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)),
			mapi.Bool(mapi.PidTagAttachmentHidden, true),
			mapi.Int32(mapi.PidTagAttachmentFlags, 2), // afException
			mapi.Time(mapi.PidTagExceptionReplaceTime, instant(x.OriginalStart.Time())),
			mapi.Time(mapi.PidTagExceptionStartTime, x.Start.Time()),
			mapi.Time(mapi.PidTagExceptionEndTime, x.End.Time()))
		set(&inner.Object, mapi.Time(mapi.PidLidExceptionReplaceTime, instant(x.OriginalStart.Time())),
			mapi.Time(mapi.PidLidAppointmentStartWhole, instant(x.Start.Time())),
			mapi.Time(mapi.PidLidAppointmentEndWhole, instant(x.End.Time())))
		a.SetMessage(inner)
		m.AddAttachment(a)
	}
	return true
}

// override reads a changed instance: what differs from the series, and the
// message that holds it.
func (e *eventImport) override(v *calendar.Component, series *details, original time.Time) (mapi.Exception, *mapi.Message) {
	d := &details{}
	e.times(v, d)
	wall := func(t time.Time) time.Time {
		if d.allDay {
			return t
		}
		return wallIn(series.zone, t)
	}
	x := mapi.Exception{Start: mapi.MinutesOf(wall(d.start)), End: mapi.MinutesOf(wall(d.end)), OriginalStart: mapi.MinutesOf(original)}
	inner := mapi.NewMessage()
	set(&inner.Object, mapi.String(mapi.PidTagMessageClass, exceptionClass))

	// A changed instance repeats what it takes from its series, within a limit,
	// so that a small calendar cannot make an enormous item.
	inherit := func(s string) string {
		if len(s) > e.repeated {
			e.lose("RECURRENCE-ID", item.LossApproximated, CodeLimitExceeded, "later changed instances do not repeat the series")
			return ""
		}
		e.repeated -= len(s)
		return s
	}
	subject, location := series.subject, series.location
	if v.Component.Property("SUMMARY") == nil {
		subject = inherit(subject)
	}
	if v.Component.Property("LOCATION") == nil {
		location = inherit(location)
	}
	if e.prop(v, "SUMMARY") != nil {
		if s := v.Summary(); s != series.subject {
			subject, x.Subject = s, s
			x.Overrides |= mapi.OverrideSubject
		} else {
			subject = inherit(s)
		}
	}
	setSubject(&inner.Object, subject)
	if e.prop(v, "LOCATION") != nil {
		if s := v.Location(); s != series.location {
			location, x.Location = s, s
			x.Overrides |= mapi.OverrideLocation
		} else {
			location = inherit(s)
		}
	}
	setText(&inner.Object, mapi.PidLidLocation, location)
	plain, html := e.describe(v)
	if v.Component.Property("DESCRIPTION") == nil {
		plain = inherit(series.body)
	} else if plain != series.body {
		x.Overrides |= mapi.OverrideBody
	}
	setBody(&inner.Object, plain, html)
	busy := e.busyStatus(v)
	if busy != series.busy {
		x.BusyStatus = uint32(busy)
		x.Overrides |= mapi.OverrideBusyStatus
	}
	set(&inner.Object, mapi.Int32(mapi.PidLidBusyStatus, int32(busy)))
	delta, reminder := e.alarm(v, d.start, d.end)
	if reminder != series.reminder {
		x.ReminderSet = reminder
		x.Overrides |= mapi.OverrideReminderSet
	}
	if reminder && delta != series.delta {
		x.ReminderDelta = uint32(delta)
		x.Overrides |= mapi.OverrideReminderDelta
	}
	if d.allDay != series.allDay {
		if d.allDay {
			x.SubType = 1
		}
		x.Overrides |= mapi.OverrideSubType
	}
	e.common(&inner.Object, v)
	// What a changed instance repeats from its series is carried there.
	for _, name := range []string{"UID", "DTSTAMP", "ORGANIZER", "ATTENDEE", "SEQUENCE", "STATUS",
		"X-MICROSOFT-CDO-ALLDAYEVENT", "X-MICROSOFT-CDO-APPT-SEQUENCE", "X-MICROSOFT-CDO-INTENDEDSTATUS"} {
		e.props(v, name)
	}
	e.sweep(v)
	return x, inner
}

// taskRecurrence gives a task its recurrence.
func (e *eventImport) taskRecurrence(m *mapi.Message, v *calendar.Component, start time.Time) {
	rule, ok := e.recurrence(v)
	if !ok {
		return
	}
	drop := func(why string) { e.lose("RRULE", item.LossDropped, CodeRecurrenceNotMapped, why) }
	if start.IsZero() {
		drop("the task has no start")
		return
	}
	p, why := patternOf(rule, start)
	if p == nil {
		drop(why)
		return
	}
	var until time.Time
	if !rule.Until.IsZero() {
		until = day(rule.Until.Wall)
	}
	if _, ok := e.endPattern(p, rule, until, 0); !ok {
		drop("the series has no instance that can be stored")
		return
	}
	b, err := p.MarshalBinary()
	if err != nil {
		drop("the pattern cannot be stored")
		return
	}
	set(&m.Object, mapi.Bool(mapi.PidLidTaskFRecurring, true), mapi.Binary(mapi.PidLidTaskRecurrence, b))
}
