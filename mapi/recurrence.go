package mapi

import (
	"encoding/binary"

	"recursiveai.org/go/onemail/item"
)

// RecurFrequency is how often a series recurs.
type RecurFrequency uint16

// The frequencies.
const (
	FrequencyDaily   RecurFrequency = 0x200A
	FrequencyWeekly  RecurFrequency = 0x200B
	FrequencyMonthly RecurFrequency = 0x200C
	FrequencyYearly  RecurFrequency = 0x200D
)

// PatternType says which days of a period a series falls on.
type PatternType uint16

// The pattern types. The Hijri ones are read and written but not expanded.
const (
	PatternDay           PatternType = 0x0
	PatternWeek          PatternType = 0x1
	PatternMonth         PatternType = 0x2
	PatternMonthNth      PatternType = 0x3
	PatternMonthEnd      PatternType = 0x4
	PatternHijriMonth    PatternType = 0xA
	PatternHijriMonthNth PatternType = 0xB
	PatternHijriMonthEnd PatternType = 0xC
)

// EndType says how a series ends. Some writers use 0xFFFFFFFF for
// [EndNever].
type EndType uint32

// The end types.
const (
	EndByDate  EndType = 0x2021
	EndByCount EndType = 0x2022
	EndNever   EndType = 0x2023
)

// RecurrencePattern is the RecurrencePattern structure (MS-OXOCAL section
// 2.2.1.44.1): the value of PidLidTaskRecurrence, and the start of
// PidLidAppointmentRecur. Numbers are as stored.
type RecurrencePattern struct {
	ReaderVersion, WriterVersion uint16
	Frequency                    RecurFrequency
	PatternType                  PatternType
	CalendarType                 uint16
	FirstDateTime                uint32
	// Period is in minutes for a daily pattern, in weeks for a weekly one and
	// in months for the others.
	Period      uint32
	SlidingFlag uint32
	// Weekdays has bit 0 for Sunday to bit 6 for Saturday.
	Weekdays   uint32
	DayOfMonth uint32
	// Nth is 1 to 4, or 5 for the last.
	Nth             uint32
	EndType         EndType
	OccurrenceCount uint32
	// FirstDayOfWeek is 0 for Sunday.
	FirstDayOfWeek uint32
	// DeletedDates and ModifiedDates are the days of instances removed or
	// changed; a changed instance is in both lists.
	DeletedDates, ModifiedDates []Minutes
	StartDate, EndDate          Minutes
}

func newBlobReader(b []byte) *blobReader { return &blobReader{data: b} }

// ParseRecurrencePattern reads a RecurrencePattern, such as the value of
// PidLidTaskRecurrence. It never fails on damage: what had to be left out is
// reported, and the pattern is nil when not even its fixed part is there.
func ParseRecurrencePattern(b []byte, opts ...BlobOption) (*RecurrencePattern, []item.Defect) {
	r := newBlobReader(b)
	p, ok := readPattern(r, newBlobConfig(opts))
	if !ok {
		return nil, r.defects
	}
	r.trailing()
	return p, r.defects
}

func readPattern(r *blobReader, c blobConfig) (*RecurrencePattern, bool) {
	p := &RecurrencePattern{ReaderVersion: r.u16(), WriterVersion: r.u16()}
	p.Frequency = RecurFrequency(r.u16())
	p.PatternType = PatternType(r.u16())
	p.CalendarType = r.u16()
	p.FirstDateTime, p.Period, p.SlidingFlag = r.u32(), r.u32(), r.u32()
	if r.failed {
		return nil, false
	}
	if p.ReaderVersion != 0x3004 {
		r.report(DefectUnexpectedVersion, 0)
	}
	if p.WriterVersion != 0x3004 {
		r.report(DefectUnexpectedVersion, 2)
	}
	if p.Frequency < FrequencyDaily || p.Frequency > FrequencyYearly {
		r.report(DefectValueOutOfRange, 4)
	}
	switch p.PatternType {
	case PatternDay:
	case PatternWeek:
		p.Weekdays = r.u32()
	case PatternMonth, PatternMonthEnd, PatternHijriMonth, PatternHijriMonthEnd:
		p.DayOfMonth = r.u32()
	case PatternMonthNth, PatternHijriMonthNth:
		p.Weekdays, p.Nth = r.u32(), r.u32()
	default:
		// The size of what follows depends on the type, so reading stops.
		r.report(DefectValueOutOfRange, 6)
		r.failed = true
		return nil, false
	}
	at := r.at
	p.EndType = EndType(r.u32())
	p.OccurrenceCount, p.FirstDayOfWeek = r.u32(), r.u32()
	if r.failed {
		return p, true
	}
	if (p.EndType < EndByDate || p.EndType > EndNever) && p.EndType != 0xFFFFFFFF {
		r.report(DefectValueOutOfRange, at)
	}
	if p.Weekdays > 0x7F || p.FirstDayOfWeek > 6 || p.Nth > 5 {
		r.report(DefectValueOutOfRange, at)
	}
	for _, list := range []*[]Minutes{&p.DeletedDates, &p.ModifiedDates} {
		at := r.at
		stated := r.u32()
		n, cut := r.count(uint64(stated), 4, c.limits.InstanceDates, at)
		if n > 0 {
			*list = make([]Minutes, n)
		}
		for i := range n {
			(*list)[i] = Minutes(r.u32())
		}
		if cut {
			r.failed = true
		}
	}
	p.StartDate, p.EndDate = Minutes(r.u32()), Minutes(r.u32())
	return p, true
}

// MarshalBinary returns the structure as PidLidTaskRecurrence holds it.
func (p *RecurrencePattern) MarshalBinary() ([]byte, error) { return p.append(nil), nil }

func (p *RecurrencePattern) append(b []byte) []byte {
	le := binary.LittleEndian
	for _, v := range []uint16{p.ReaderVersion, p.WriterVersion, uint16(p.Frequency), uint16(p.PatternType), p.CalendarType} {
		b = le.AppendUint16(b, v)
	}
	u32 := func(v ...uint32) {
		for _, x := range v {
			b = le.AppendUint32(b, x)
		}
	}
	u32(p.FirstDateTime, p.Period, p.SlidingFlag)
	switch p.PatternType {
	case PatternWeek:
		u32(p.Weekdays)
	case PatternMonth, PatternMonthEnd, PatternHijriMonth, PatternHijriMonthEnd:
		u32(p.DayOfMonth)
	case PatternMonthNth, PatternHijriMonthNth:
		u32(p.Weekdays, p.Nth)
	}
	u32(uint32(p.EndType), p.OccurrenceCount, p.FirstDayOfWeek)
	for _, list := range [][]Minutes{p.DeletedDates, p.ModifiedDates} {
		u32(uint32(len(list)))
		for _, m := range list {
			u32(uint32(m))
		}
	}
	u32(uint32(p.StartDate), uint32(p.EndDate))
	return b
}

// OverrideFlags says which fields a modified instance changes.
type OverrideFlags uint16

// The flags.
const (
	OverrideSubject OverrideFlags = 1 << iota
	OverrideMeetingType
	OverrideReminderDelta
	OverrideReminderSet
	OverrideLocation
	OverrideBusyStatus
	OverrideAttachment
	OverrideSubType
	OverrideColor
	// OverrideBody marks a changed body, which the embedded message holds.
	OverrideBody
)

// Exception is one modified instance of a series: its ExceptionInfo and
// ExtendedException records (MS-OXOCAL sections 2.2.1.44.2 and 2.2.1.44.4).
// Times are in the series' time zone. A field other than the times counts only
// when Overrides has its flag.
type Exception struct {
	Start, End, OriginalStart Minutes
	Overrides                 OverrideFlags

	Subject       string
	MeetingType   uint32
	ReminderDelta uint32
	ReminderSet   bool
	Location      string
	BusyStatus    uint32
	Attachment    bool
	SubType       uint32
	Color         uint32
	// ChangeHighlight is stored when the writer version is 0x3009 or later.
	ChangeHighlight uint32

	// What was read and has no field, so that writing changes nothing.
	narrowSubject, narrowLocation storedString
	wideSubject, wideLocation     storedString
	highlightRest, block1, block2 []byte
}

// storedString is a string as read, with the text it stands for. Writing keeps
// the bytes as long as the text is unchanged.
type storedString struct {
	raw  []byte
	text string
}

// AppointmentRecurrence is the value of PidLidAppointmentRecur (MS-OXOCAL
// section 2.2.1.44.5): the pattern, the time of day and the modified
// instances.
type AppointmentRecurrence struct {
	Pattern RecurrencePattern

	ReaderVersion2, WriterVersion2 uint32
	// StartTimeOffset and EndTimeOffset are minutes after midnight.
	StartTimeOffset, EndTimeOffset uint32
	Exceptions                     []Exception

	block1, block2 []byte
}

// ParseAppointmentRecurrence reads the value of PidLidAppointmentRecur. It
// never fails on damage: what could be read is kept and the rest reported, and
// the result is nil when not even the pattern's fixed part is there.
func ParseAppointmentRecurrence(b []byte, opts ...BlobOption) (*AppointmentRecurrence, []item.Defect) {
	r := newBlobReader(b)
	c := newBlobConfig(opts)
	p, ok := readPattern(r, c)
	if !ok {
		return nil, r.defects
	}
	a := &AppointmentRecurrence{Pattern: *p}
	at := r.at
	a.ReaderVersion2, a.WriterVersion2 = r.u32(), r.u32()
	a.StartTimeOffset, a.EndTimeOffset = r.u32(), r.u32()
	if r.failed {
		return a, r.defects
	}
	if a.ReaderVersion2 != 0x3006 || a.WriterVersion2 < 0x3006 || a.WriterVersion2 > 0x3009 {
		r.report(DefectUnexpectedVersion, at)
	}
	at = r.at
	n, cut := r.count(uint64(r.u16()), 14, c.limits.Exceptions, at)
	for range n {
		e := readExceptionInfo(r, c)
		if r.failed {
			break
		}
		a.Exceptions = append(a.Exceptions, e)
	}
	if cut || r.failed {
		return a, r.defects
	}
	a.block1 = r.block()
	for i := range a.Exceptions {
		if readExtended(r, &a.Exceptions[i], a.WriterVersion2); r.failed {
			return a, r.defects
		}
	}
	a.block2 = r.block()
	r.trailing()
	return a, r.defects
}

func readString8(r *blobReader, c blobConfig) storedString {
	at := r.at
	total, n := r.u16(), r.u16()
	if !r.failed && total != n+1 {
		r.report(DefectValueOutOfRange, at)
	}
	raw := r.take(int(n))
	text, _ := c.enc.Decode(raw)
	return storedString{raw, text}
}

func readExceptionInfo(r *blobReader, c blobConfig) Exception {
	e := Exception{Start: Minutes(r.u32()), End: Minutes(r.u32()), OriginalStart: Minutes(r.u32())}
	e.Overrides = OverrideFlags(r.u16())
	has := func(f OverrideFlags) bool { return e.Overrides&f != 0 }
	boolean := func() bool {
		at := r.at
		v := r.u32()
		if v > 1 {
			r.report(DefectValueOutOfRange, at)
		}
		return v != 0
	}
	if has(OverrideSubject) {
		e.narrowSubject = readString8(r, c)
		e.Subject = e.narrowSubject.text
	}
	if has(OverrideMeetingType) {
		e.MeetingType = r.u32()
	}
	if has(OverrideReminderDelta) {
		e.ReminderDelta = r.u32()
	}
	if has(OverrideReminderSet) {
		e.ReminderSet = boolean()
	}
	if has(OverrideLocation) {
		e.narrowLocation = readString8(r, c)
		e.Location = e.narrowLocation.text
	}
	if has(OverrideBusyStatus) {
		e.BusyStatus = r.u32()
	}
	if has(OverrideAttachment) {
		e.Attachment = boolean()
	}
	if has(OverrideSubType) {
		e.SubType = r.u32()
	}
	if has(OverrideColor) {
		e.Color = r.u32()
	}
	return e
}

func readExtended(r *blobReader, e *Exception, writer uint32) {
	if writer >= 0x3009 {
		b := r.block()
		if len(b) >= 4 {
			e.ChangeHighlight, e.highlightRest = binary.LittleEndian.Uint32(b), b[4:]
		} else if !r.failed {
			r.report(DefectValueOutOfRange, r.at-len(b)-4)
		}
	}
	e.block1 = r.block()
	if e.Overrides&(OverrideSubject|OverrideLocation) == 0 {
		return
	}
	// The times again.
	at := r.at
	for _, t := range []Minutes{e.Start, e.End, e.OriginalStart} {
		if v := Minutes(r.u32()); !r.failed && v != t {
			r.report(DefectValueOutOfRange, at)
		}
	}
	// The Unicode forms win over the code page ones.
	wide := func(text *string, stored *storedString) {
		raw := r.take(2 * int(r.u16()))
		if r.failed {
			return
		}
		*text = utf16String(raw)
		*stored = storedString{raw, *text}
	}
	if e.Overrides&OverrideSubject != 0 {
		wide(&e.Subject, &e.wideSubject)
	}
	if e.Overrides&OverrideLocation != 0 {
		wide(&e.Location, &e.wideLocation)
	}
	e.block2 = r.block()
	e.narrowSubject.text, e.narrowLocation.text = e.Subject, e.Location
}

// MarshalBinary returns the structure as PidLidAppointmentRecur holds it. Code
// page strings are in Windows-1252; see [AppointmentRecurrence.Append].
func (a *AppointmentRecurrence) MarshalBinary() ([]byte, error) { return a.Append(nil), nil }

// Append appends the structure to b. What was read is written back byte for
// byte where the structure was whole.
func (a *AppointmentRecurrence) Append(b []byte, opts ...BlobOption) []byte {
	c := newBlobConfig(opts)
	le := binary.LittleEndian
	b = a.Pattern.append(b)
	u32 := func(v ...uint32) {
		for _, x := range v {
			b = le.AppendUint32(b, x)
		}
	}
	flag := func(v bool) uint32 {
		if v {
			return 1
		}
		return 0
	}
	narrow := func(s string, as storedString) {
		raw := as.raw
		if raw == nil || as.text != s {
			raw, _ = c.enc.Encode(s)
		}
		raw = raw[:min(len(raw), 0xFFFE)]
		b = le.AppendUint16(le.AppendUint16(b, uint16(len(raw)+1)), uint16(len(raw)))
		b = append(b, raw...)
	}
	u32(a.ReaderVersion2, a.WriterVersion2, a.StartTimeOffset, a.EndTimeOffset)
	exceptions := a.Exceptions[:min(len(a.Exceptions), 0xFFFF)]
	b = le.AppendUint16(b, uint16(len(exceptions)))
	for _, e := range exceptions {
		u32(uint32(e.Start), uint32(e.End), uint32(e.OriginalStart))
		b = le.AppendUint16(b, uint16(e.Overrides))
		has := func(f OverrideFlags) bool { return e.Overrides&f != 0 }
		if has(OverrideSubject) {
			narrow(e.Subject, e.narrowSubject)
		}
		if has(OverrideMeetingType) {
			u32(e.MeetingType)
		}
		if has(OverrideReminderDelta) {
			u32(e.ReminderDelta)
		}
		if has(OverrideReminderSet) {
			u32(flag(e.ReminderSet))
		}
		if has(OverrideLocation) {
			narrow(e.Location, e.narrowLocation)
		}
		if has(OverrideBusyStatus) {
			u32(e.BusyStatus)
		}
		if has(OverrideAttachment) {
			u32(flag(e.Attachment))
		}
		if has(OverrideSubType) {
			u32(e.SubType)
		}
		if has(OverrideColor) {
			u32(e.Color)
		}
	}
	b = appendBlock(b, a.block1)
	for _, e := range exceptions {
		if a.WriterVersion2 >= 0x3009 {
			u32(uint32(4+len(e.highlightRest)), e.ChangeHighlight)
			b = append(b, e.highlightRest...)
		}
		b = appendBlock(b, e.block1)
		if e.Overrides&(OverrideSubject|OverrideLocation) == 0 {
			continue
		}
		u32(uint32(e.Start), uint32(e.End), uint32(e.OriginalStart))
		for _, s := range []struct {
			f      OverrideFlags
			text   string
			stored storedString
		}{{OverrideSubject, e.Subject, e.wideSubject}, {OverrideLocation, e.Location, e.wideLocation}} {
			if e.Overrides&s.f != 0 {
				w := s.stored.raw
				if w == nil || s.stored.text != s.text {
					w = utf16Bytes(s.text)
				}
				w = w[:min(len(w), 2*0xFFFF)]
				b = append(le.AppendUint16(b, uint16(len(w)/2)), w...)
			}
		}
		b = appendBlock(b, e.block2)
	}
	return appendBlock(b, a.block2)
}
