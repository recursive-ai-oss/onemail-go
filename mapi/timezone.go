package mapi

import (
	"encoding/binary"
	"slices"
	"time"

	"recursiveai.org/go/onemail/item"
)

// SystemTime is the SYSTEMTIME structure of a time zone rule. A zero Year makes
// Month, DayOfWeek and Day mean a yearly rule: the Day-th such weekday of the
// month, 5 being the last. A zero Month means no change.
type SystemTime struct {
	Year, Month, DayOfWeek, Day, Hour, Minute, Second, Milliseconds uint16
}

// TimeZoneRule is one rule of a time zone: a TZRule (MS-OXOCAL section
// 2.2.1.41.1), or the content of PidLidTimeZoneStruct, which has no flags and
// no year. Biases are minutes to add to local time to get UTC.
type TimeZoneRule struct {
	// Flags is 1 for the rule of the recurrence's zone and 2 for the one in
	// effect.
	Flags uint16
	// Year is the first year the rule holds.
	Year                             uint16
	Bias, StandardBias, DaylightBias int32
	// StandardDate is when standard time starts, in daylight local time, and
	// DaylightDate when daylight time starts, in standard local time.
	StandardDate, DaylightDate SystemTime

	reserved []byte // the unused bytes of a TZRule, as read
}

// TimeZoneDefinition is the PidLidAppointmentTimeZoneDefinition* structure
// (MS-OXOCAL section 2.2.1.41): a named zone and its rules by year.
type TimeZoneDefinition struct {
	KeyName string
	Rules   []TimeZoneRule

	extra []byte // header bytes beyond the ones defined
	name  []byte // the key name as read
}

// TimeZoneStruct is the value of PidLidTimeZoneStruct (MS-OXOCAL section
// 2.2.1.39).
type TimeZoneStruct struct {
	// Rule holds the biases and dates; Flags and Year are not stored.
	Rule TimeZoneRule
	// StandardYear and DaylightYear repeat the year of the two dates.
	StandardYear, DaylightYear uint16
}

const timeZoneStructSize = 48

func (r *blobReader) systemTime() SystemTime {
	return SystemTime{r.u16(), r.u16(), r.u16(), r.u16(), r.u16(), r.u16(), r.u16(), r.u16()}
}

func appendSystemTime(b []byte, t SystemTime) []byte {
	for _, v := range []uint16{t.Year, t.Month, t.DayOfWeek, t.Day, t.Hour, t.Minute, t.Second, t.Milliseconds} {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}

func (r *blobReader) biases(z *TimeZoneRule) {
	z.Bias, z.StandardBias, z.DaylightBias = int32(r.u32()), int32(r.u32()), int32(r.u32())
}

func appendBiases(b []byte, z *TimeZoneRule) []byte {
	for _, v := range []int32{z.Bias, z.StandardBias, z.DaylightBias} {
		b = binary.LittleEndian.AppendUint32(b, uint32(v))
	}
	return b
}

// ParseTimeZoneStruct reads PidLidTimeZoneStruct. The result is nil when the
// value is shorter than the structure.
func ParseTimeZoneStruct(b []byte) (*TimeZoneStruct, []item.Defect) {
	r := newBlobReader(b)
	s := &TimeZoneStruct{}
	r.biases(&s.Rule)
	s.StandardYear = r.u16()
	s.Rule.StandardDate = r.systemTime()
	s.DaylightYear = r.u16()
	s.Rule.DaylightDate = r.systemTime()
	if r.failed {
		return nil, r.defects
	}
	r.trailing()
	return s, r.defects
}

// MarshalBinary returns the structure.
func (s *TimeZoneStruct) MarshalBinary() ([]byte, error) {
	b := appendBiases(make([]byte, 0, timeZoneStructSize), &s.Rule)
	b = binary.LittleEndian.AppendUint16(b, s.StandardYear)
	b = appendSystemTime(b, s.Rule.StandardDate)
	b = binary.LittleEndian.AppendUint16(b, s.DaylightYear)
	return appendSystemTime(b, s.Rule.DaylightDate), nil
}

// ParseTimeZoneDefinition reads a time zone definition. It keeps the rules that
// are whole, and is nil when the header is not there.
func ParseTimeZoneDefinition(b []byte, opts ...BlobOption) (*TimeZoneDefinition, []item.Defect) {
	r := newBlobReader(b)
	c := newBlobConfig(opts)
	version := r.take(2)
	size := int(r.u16())
	header := r.take(size)
	if r.failed {
		return nil, r.defects
	}
	if version[0] != 2 || version[1] != 1 {
		r.report(DefectUnexpectedVersion, 0)
	}
	h := newBlobReader(header)
	if h.u16() != 2 && !h.failed {
		r.report(DefectValueOutOfRange, 4)
	}
	name := h.take(2 * int(h.u16()))
	n := h.u16()
	if h.failed {
		r.report(DefectTruncated, 4)
		return nil, r.defects
	}
	d := &TimeZoneDefinition{KeyName: utf16String(name), extra: h.data[h.at:], name: name}
	// A rule is 66 bytes.
	rules, _ := r.count(uint64(n), 66, c.limits.TimeZoneRules, 4+h.at-2)
	for range rules {
		at := r.at
		v := r.take(2)
		if size := r.u16(); size != 0x3E {
			r.report(DefectValueOutOfRange, at+2)
		}
		z := TimeZoneRule{Flags: r.u16(), Year: r.u16(), reserved: r.take(14)}
		r.biases(&z)
		z.StandardDate, z.DaylightDate = r.systemTime(), r.systemTime()
		if r.failed {
			return d, r.defects
		}
		if v[0] != 2 || v[1] != 1 {
			r.report(DefectUnexpectedVersion, at)
		}
		d.Rules = append(d.Rules, z)
	}
	if rules == int(n) {
		r.trailing()
	}
	return d, r.defects
}

// MarshalBinary returns the structure.
func (d *TimeZoneDefinition) MarshalBinary() ([]byte, error) {
	le := binary.LittleEndian
	name := d.name
	if name == nil || utf16String(name) != d.KeyName {
		name = utf16Bytes(d.KeyName)
	}
	name = name[:min(len(name), 2*0x7000)]
	extra := d.extra[:min(len(d.extra), 0x1000)]
	rules := d.Rules[:min(len(d.Rules), 0xFFFF)]
	b := []byte{2, 1}
	b = le.AppendUint16(b, uint16(6+len(name)+len(extra)))
	b = le.AppendUint16(b, 2)
	b = le.AppendUint16(b, uint16(len(name)/2))
	b = append(b, name...)
	b = le.AppendUint16(b, uint16(len(rules)))
	b = append(b, extra...)
	for i := range rules {
		z := &rules[i]
		b = append(b, 2, 1)
		for _, v := range []uint16{0x3E, z.Flags, z.Year} {
			b = le.AppendUint16(b, v)
		}
		reserved := make([]byte, 14)
		copy(reserved, z.reserved)
		b = append(b, reserved...)
		b = appendBiases(b, z)
		b = appendSystemTime(appendSystemTime(b, z.StandardDate), z.DaylightDate)
	}
	return b, nil
}

// Effective returns the rule marked as in effect (TZRULE_FLAG_EFFECTIVE_TZREG),
// else the last one, and false when there is none.
func (d *TimeZoneDefinition) Effective() (TimeZoneRule, bool) {
	for _, z := range d.Rules {
		if z.Flags&2 != 0 {
			return z, true
		}
	}
	if len(d.Rules) == 0 {
		return TimeZoneRule{}, false
	}
	return d.Rules[len(d.Rules)-1], true
}

// TimeZone is a zone as an item carries it: rules by year.
type TimeZone struct {
	// ID is a name for the zone: the key name of the definition, else the
	// item's description of it, else one made from the offset.
	ID string
	// Definition is the definition the item holds, or nil.
	Definition *TimeZoneDefinition
	// Rules are in the order of the years they start.
	Rules []TimeZoneRule
	// Rule is the rule in effect.
	Rule TimeZoneRule
}

func newTimeZone(id string, d *TimeZoneDefinition, rules []TimeZoneRule, effective TimeZoneRule) *TimeZone {
	sorted := slices.Clone(rules)
	slices.SortStableFunc(sorted, func(a, b TimeZoneRule) int { return int(a.Year) - int(b.Year) })
	return &TimeZone{ID: id, Definition: d, Rules: sorted, Rule: effective}
}

// rule returns the rule of a year: the last that starts in it or before, else
// the first.
func (z *TimeZone) rule(year int) TimeZoneRule {
	i, _ := slices.BinarySearchFunc(z.Rules, year+1, func(r TimeZoneRule, y int) int { return int(r.Year) - y })
	if len(z.Rules) == 0 {
		return z.Rule
	}
	return z.Rules[max(i-1, 0)]
}

// transition returns the local time at which a rule's date falls in a year,
// and false for a date that names no day.
func transition(t SystemTime, year int) (time.Time, bool) {
	if t.Month < 1 || t.Month > 12 || t.Day < 1 || t.Hour > 23 || t.Minute > 59 || t.Second > 59 {
		return time.Time{}, false
	}
	first := time.Date(year, time.Month(t.Month), 1, int(t.Hour), int(t.Minute), int(t.Second), 0, time.UTC)
	days := first.AddDate(0, 1, -1).Day()
	if t.Year != 0 {
		// An absolute date holds in its own year only.
		if int(t.Year) != year || int(t.Day) > days {
			return time.Time{}, false
		}
		return first.AddDate(0, 0, int(t.Day)-1), true
	}
	if t.DayOfWeek > 6 || t.Day > 5 {
		return time.Time{}, false
	}
	day := 1 + (int(t.DayOfWeek)-int(first.Weekday())+7)%7 + 7*(int(t.Day)-1)
	if day > days {
		day -= 7
	}
	return first.AddDate(0, 0, day-1), true
}

// offset returns the minutes east of UTC at an instant.
func (z *TimeZone) offset(utc time.Time) int {
	year := utc.Add(-time.Duration(z.rule(utc.Year()).Bias) * time.Minute).Year()
	r := z.rule(year)
	standard := -int(r.Bias) - int(r.StandardBias)
	daylight := -int(r.Bias) - int(r.DaylightBias)
	start, ok1 := transition(r.DaylightDate, year)
	end, ok2 := transition(r.StandardDate, year)
	if !ok1 || !ok2 {
		return standard
	}
	start = start.Add(-time.Duration(standard) * time.Minute)
	end = end.Add(-time.Duration(daylight) * time.Minute)
	after, before := !utc.Before(start), utc.Before(end)
	// South of the equator daylight time spans the new year.
	if start.Before(end) && after && before || !start.Before(end) && (after || before) {
		return daylight
	}
	return standard
}

// Offset returns how far the zone is ahead of UTC at an instant. Offsets of a
// day or more, which only damaged rules give, are taken as zero.
func (z *TimeZone) Offset(t time.Time) time.Duration {
	m := z.offset(t.UTC())
	if m <= -24*60 || m >= 24*60 {
		return 0
	}
	return time.Duration(m) * time.Minute
}

// Local returns the wall clock time of an instant in the zone, as a time in
// UTC.
func (z *TimeZone) Local(t time.Time) time.Time { return t.UTC().Add(z.Offset(t)) }

// Observance is one of the two times of a zone's rule, as a calendar describes
// it.
type Observance struct {
	// Daylight marks daylight saving time.
	Daylight bool
	// Year is the first year of the rule; 0 when the zone states none.
	Year int
	// OffsetFrom and OffsetTo are how far the zone is ahead of UTC before and
	// after the change.
	OffsetFrom, OffsetTo time.Duration
	// Date says when in a year the change happens, in the local time before
	// it. It is zero for a zone that never changes.
	Date SystemTime
}

// Observances returns the changes each rule makes, standard time first. A rule
// without daylight time gives one, with a zero Date.
func (z *TimeZone) Observances() []Observance {
	var out []Observance
	for _, r := range z.Rules {
		minutes := func(v int32) time.Duration { return time.Duration(v) * time.Minute }
		standard, daylight := -minutes(r.Bias)-minutes(r.StandardBias), -minutes(r.Bias)-minutes(r.DaylightBias)
		if r.StandardDate.Month == 0 || r.DaylightDate.Month == 0 {
			out = append(out, Observance{Year: int(r.Year), OffsetFrom: standard, OffsetTo: standard})
			continue
		}
		out = append(out,
			Observance{Year: int(r.Year), OffsetFrom: daylight, OffsetTo: standard, Date: r.StandardDate},
			Observance{Daylight: true, Year: int(r.Year), OffsetFrom: standard, OffsetTo: daylight, Date: r.DaylightDate})
	}
	return out
}
