package convert

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// Converted is one item of a conversion that makes several, with what making
// it did not carry.
type Converted struct {
	Item   *mapi.Message
	Report item.LossReport
}

// FromICalendar converts the first event or task of a calendar, with the
// overrides of its series, to an Outlook item by the rules of MS-OXCICAL. A
// calendar with neither gives an empty appointment and says so in the report.
//
// The option is [WithLimits]. Use [FromICalendarAll] for every item.
func FromICalendar(cal *calendar.Calendar, opts ...Option) (*mapi.Message, item.LossReport, error) {
	c := newConfig(opts)
	one := *c
	one.limits.MaxMessages = 1
	all := fromCalendar(&one, cal)
	if len(all) == 0 {
		var r reporter
		r.Add(item.Loss{Family: item.FamilyICalendar, Name: "VCALENDAR", Kind: item.LossDropped, Code: CodeNoEventOrTask,
			Reason: "there is no VEVENT or VTODO"})
		m := mapi.NewMessage()
		m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"))
		return m, r.Report(), nil
	}
	return all[0].Item, all[0].Report, nil
}

// FromICalendarAll converts every item of a calendar, in document order: one
// for each UID of the events, the overrides of a series becoming its exception
// attachments, and one for each task. No more than [Limits.MaxMessages] are
// made; the report of the last one says when items were left out. A calendar
// with no event or task gives none.
func FromICalendarAll(cal *calendar.Calendar, opts ...Option) ([]Converted, error) {
	return fromCalendar(newConfig(opts), cal), nil
}

// seriesGroup is the events of one UID, or one task.
type seriesGroup struct {
	master    *calendar.Component
	overrides []*calendar.Component
	extra     []*calendar.Component
	task      bool
}

// importCal is what the items of one calendar share.
type importCal struct {
	c      *config
	method calendar.Method
	zones  *calendar.Zones
	// sampled holds the rule of a zone in a year, once worked out.
	sampled map[zoneYear]mapi.TimeZoneRule
	// samples and walk bound the work all the items of a calendar can cause.
	samples, walk int
	// repeated is what is left of Limits.MaxRepeatedBytes.
	repeated int
}

// The work one calendar can cause: years of zone rules worked out, and days of
// series patterns walked.
const (
	maxZoneSamples = 1_000
	maxWalk        = 4_000_000
)

func fromCalendar(c *config, cal *calendar.Calendar) []Converted {
	var order []*seriesGroup
	byUID := map[string]*seriesGroup{}
	for _, it := range cal.Items() {
		switch it.Kind() {
		case item.KindTask:
			order = append(order, &seriesGroup{master: it, task: true})
		case item.KindAppointment:
			uid := it.UID()
			g := byUID[uid]
			if g == nil || uid == "" {
				g = &seriesGroup{}
				order = append(order, g)
				byUID[uid] = g
			}
			switch {
			case !it.RecurrenceID().IsZero():
				g.overrides = append(g.overrides, it)
			case g.master == nil:
				g.master = it
			default:
				g.extra = append(g.extra, it)
			}
		}
	}
	ic := &importCal{c: c, method: cal.Method(), zones: cal.Zones(), sampled: map[zoneYear]mapi.TimeZoneRule{},
		samples: maxZoneSamples, walk: maxWalk, repeated: c.limits.MaxRepeatedBytes}
	var out []Converted
	for i, g := range order {
		if i >= c.limits.MaxMessages {
			break
		}
		e := &eventImport{importCal: ic, used: map[*cl.Property]bool{}}
		var m *mapi.Message
		if g.task {
			m = e.task(g.master)
		} else {
			m = e.event(g)
		}
		if i == c.limits.MaxMessages-1 && len(order) > c.limits.MaxMessages && c.limits.MaxMessages > 1 {
			e.lose("VCALENDAR", item.LossDropped, CodeLimitExceeded, "more items than the limit allows")
		}
		out = append(out, Converted{Item: m, Report: e.r.Report()})
	}
	return out
}

// eventImport is the conversion of one item.
type eventImport struct {
	*importCal
	r    reporter
	used map[*cl.Property]bool
}

func (e *eventImport) lose(name string, kind item.LossKind, code item.Code, reason string) {
	e.r.Add(item.Loss{Family: item.FamilyICalendar, Name: name, Kind: kind, Code: code, Reason: reason})
}

// prop returns the first property of a name and marks it as carried.
func (e *eventImport) prop(v *calendar.Component, name string) *cl.Property {
	p := v.Component.Property(name)
	if p != nil {
		e.used[p] = true
	}
	return p
}

// props returns every property of a name and marks them as carried.
func (e *eventImport) props(v *calendar.Component, name string) []*cl.Property {
	list := v.Component.Properties(name)
	for _, p := range list {
		e.used[p] = true
	}
	return list
}

func (e *eventImport) value(v *calendar.Component, name string) (string, bool) {
	if p := e.prop(v, name); p != nil {
		return strings.TrimSpace(p.Value()), true
	}
	return "", false
}

// sweep reports the properties and components of v that nothing was made from.
func (e *eventImport) sweep(v *calendar.Component) {
	for _, it := range v.Component.Nodes() {
		switch x := it.(type) {
		case *cl.Property:
			if x.Kind() == cl.LineProperty && !e.used[x] && x.Name() != "" {
				e.lose(ascii.UpperASCII(x.Name()), item.LossDropped, CodeNoMAPIMapping, "has no property of an Outlook item")
			}
		case *cl.Component:
			if !x.Is("VALARM") {
				e.lose(ascii.UpperASCII(x.Name()), item.LossDropped, CodeNoMAPIMapping, "has no property of an Outlook item")
			}
		}
	}
}

// instant resolves a time to an instant. The zone is nil for a time in UTC, a
// date and a floating time.
func (e *eventImport) instant(t cl.Time, name string) (time.Time, *calendar.Zone) {
	if t.IsZero() {
		return time.Time{}, nil
	}
	if t.Kind == cl.TimeUTC {
		return t.Wall, nil
	}
	if t.TZID != "" {
		if z, ok := e.zones.Resolve(t.TZID); ok {
			u, _ := z.UTC(t.Wall)
			return u, z
		}
		e.lose(name, item.LossApproximated, CodeUnknownTimeZone, "the zone is neither defined nor known")
		return t.Wall, nil
	}
	e.lose(name, item.LossApproximated, CodeFloatingTimeAssumedUTC, "a time without a zone is stored as UTC")
	return t.Wall, nil
}

// wall returns an instant as the wall clock of a zone.
func wallIn(z *calendar.Zone, t time.Time) time.Time {
	if z == nil || t.IsZero() {
		return t
	}
	return z.Local(t)
}

func crlfText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
}

// calendarAddress returns the SMTP address of a calendar user address.
func calendarAddress(a calendar.Attendee) string {
	s := strings.TrimSpace(a.Address)
	if len(s) > 7 && strings.EqualFold(s[:7], "mailto:") {
		return strings.TrimSpace(s[7:])
	}
	return ""
}

// objectIDClass starts every global object ID (MS-OXOCAL section 2.2.1.27).
var objectIDClass = []byte{0x04, 0, 0, 0, 0x82, 0, 0xE0, 0, 0x74, 0xC5, 0xB7, 0x10, 0x1A, 0x82, 0xE0, 0x08}

// globalID returns the global object ID of a UID (MS-OXCICAL section
// 2.1.3.1.1.20.26): a UID that is one in hexadecimal is decoded, any other is
// carried after "vCal-Uid".
func globalID(uid string) []byte {
	if len(uid) >= 80 && len(uid)%2 == 0 {
		if b, err := hex.DecodeString(uid); err == nil && string(b[:16]) == string(objectIDClass) {
			return b
		}
	}
	data := append([]byte("vCal-Uid\x01\x00\x00\x00"), uid...)
	id := append([]byte{}, objectIDClass...)
	id = append(id, make([]byte, 20)...)
	id = binary.LittleEndian.AppendUint32(id, uint32(len(data)))
	return append(id, data...)
}

// withInstance puts the date of an instance into a global object ID.
func withInstance(id []byte, day time.Time) []byte {
	out := slices.Clone(id)
	out[16], out[17], out[18], out[19] = byte(day.Year()>>8), byte(day.Year()), byte(day.Month()), byte(day.Day())
	return out
}

var (
	classValues = map[string]int32{"PUBLIC": 0, "X-PERSONAL": 1, "PRIVATE": 2, "CONFIDENTIAL": 3}
	busyValues  = map[string]mapi.BusyStatus{"FREE": 0, "TENTATIVE": 1, "BUSY": 2, "OOF": 3, "WORKINGELSEWHERE": 4}
	trackValues = map[string]mapi.ResponseStatus{
		"ACCEPTED": mapi.ResponseAccepted, "TENTATIVE": mapi.ResponseTentative, "DECLINED": mapi.ResponseDeclined,
	}
)

// details are the values a series and its changed instances share.
type details struct {
	subject, location, body, html string
	start, end                    time.Time
	zone, endZone                 *calendar.Zone
	allDay                        bool
	busy                          mapi.BusyStatus
	reminder                      bool
	delta                         int32
}

// priority maps PRIORITY to PidTagImportance (MS-OXCICAL section
// 2.1.3.1.1.20.17).
func (e *eventImport) priority(o *mapi.Object, v *calendar.Component) {
	outlook, ok := e.value(v, "X-MICROSOFT-CDO-IMPORTANCE")
	n, err := strconv.Atoi(outlook)
	if ok && err == nil && n >= 0 && n <= 2 {
		set(o, mapi.Int32(mapi.PidTagImportance, int32(n)))
		e.prop(v, "PRIORITY")
		return
	}
	if s, ok := e.value(v, "PRIORITY"); ok {
		n, err := strconv.Atoi(s)
		switch {
		case err != nil || n < 1 || n > 9:
		case n < 5:
			set(o, mapi.Int32(mapi.PidTagImportance, 2))
		case n == 5:
			set(o, mapi.Int32(mapi.PidTagImportance, 1))
		default:
			set(o, mapi.Int32(mapi.PidTagImportance, 0))
		}
	}
}

// common sets what events and tasks say alike.
func (e *eventImport) common(o *mapi.Object, v *calendar.Component) {
	if s, ok := e.value(v, "CLASS"); ok {
		if n, ok := classValues[ascii.UpperASCII(s)]; ok {
			set(o, mapi.Int32(mapi.PidTagSensitivity, n))
		} else {
			e.lose("CLASS", item.LossDropped, CodeClassNotMapped, "no sensitivity has this value")
		}
	}
	e.priority(o, v)
	e.props(v, "CATEGORIES")
	if list := v.Categories(); len(list) > 0 {
		set(o, mapi.Strings(mapi.PidNameKeywords, list...))
	}
	e.prop(v, "CREATED")
	if t := v.Created(); !t.IsZero() {
		set(o, mapi.Time(mapi.PidTagCreationTime, t.Wall))
	}
	e.prop(v, "LAST-MODIFIED")
	if t := v.LastModified(); !t.IsZero() {
		set(o, mapi.Time(mapi.PidTagLastModificationTime, t.Wall))
	}
}

// describe returns the body texts of a component.
func (e *eventImport) describe(v *calendar.Component) (plain, html string) {
	if e.prop(v, "DESCRIPTION") != nil {
		plain = crlfText(v.Description())
	}
	if p := v.Component.Property("X-ALT-DESC"); p != nil {
		if kind, _ := p.Param("FMTTYPE"); strings.EqualFold(kind, "text/html") {
			e.used[p] = true
			html = crlfText(cl.UnescapeText(p.Value()))
		}
	}
	return plain, html
}

// setBody stores the body texts.
func setBody(o *mapi.Object, plain, html string) {
	setText(o, mapi.PidTagBody, plain)
	if html != "" {
		set(o, mapi.Binary(mapi.PidTagHtml, []byte(html)), mapi.Int32(mapi.PidTagInternetCodepage, 65001))
	}
}

// trigger returns how many minutes before the start an alarm sounds.
func (e *eventImport) trigger(alarm *calendar.Component, start, end time.Time) (int32, bool) {
	p := alarm.Component.Property("TRIGGER")
	if p == nil {
		return 0, false
	}
	var before time.Duration
	if d, ok := cl.ParseDuration(strings.TrimSpace(p.Value())); ok {
		before = -d.Exact()
		if related, _ := p.Param("RELATED"); strings.EqualFold(related, "END") {
			e.lose("VALARM", item.LossApproximated, CodeAlarmRelatedToEnd, "a reminder is relative to the start")
			before -= end.Sub(start)
		}
	} else if t, ok := cl.ParseTime(strings.TrimSpace(p.Value()), ""); ok && !start.IsZero() {
		before = start.Sub(t.Wall)
	} else {
		return 0, false
	}
	if before < 0 {
		e.lose("VALARM", item.LossApproximated, CodeAlarmAfterStart, "a reminder cannot follow the start")
		before = 0
	}
	return int32(min(before/time.Minute, math.MaxInt32)), true
}

// alarm reads the reminder: the first alarm with a usable trigger.
func (e *eventImport) alarm(v *calendar.Component, start, end time.Time) (int32, bool) {
	var delta int32
	found := false
	for _, a := range v.Alarms() {
		if found {
			e.lose("VALARM", item.LossDropped, CodeAdditionalAlarms, "an item has one reminder")
			break
		}
		if delta, found = e.trigger(a, start, end); !found {
			e.lose("VALARM", item.LossDropped, CodeAlarmWithoutTrigger, "the alarm has no usable TRIGGER")
		}
	}
	return delta, found
}

func setReminder(o *mapi.Object, start time.Time, delta int32) {
	set(o, mapi.Bool(mapi.PidLidReminderSet, true), mapi.Int32(mapi.PidLidReminderDelta, delta))
	if !start.IsZero() {
		set(o, mapi.Time(mapi.PidLidReminderTime, start),
			mapi.Time(mapi.PidLidReminderSignalTime, start.Add(-time.Duration(delta)*time.Minute)))
	}
}

// times reads DTSTART and DTEND or DURATION.
func (e *eventImport) times(v *calendar.Component, d *details) {
	e.prop(v, "DTSTART")
	e.prop(v, "DTEND")
	e.prop(v, "DURATION")
	start := v.Start()
	d.allDay = start.Kind == cl.TimeDate && !start.IsZero()
	if start.IsZero() {
		e.lose("DTSTART", item.LossDropped, CodeMissingTime, "the event has no start; the item starts in 1970")
		d.start = time.Unix(0, 0).UTC()
		d.end = d.start
		return
	}
	d.start, d.zone = e.instant(start, "DTSTART")
	d.endZone = d.zone
	if end := v.End(); !end.IsZero() {
		d.end, d.endZone = e.instant(end, "DTEND")
	} else if length, ok := v.Duration(); ok && !length.Negative {
		// Days keep the wall clock time across a change of clocks.
		wall := start.Wall.AddDate(0, 0, length.Nominal())
		d.end = wall
		if d.zone != nil {
			d.end, _ = d.zone.UTC(wall)
		}
		d.end = d.end.Add(time.Duration(length.Hours)*time.Hour + time.Duration(length.Minutes)*time.Minute +
			time.Duration(length.Seconds)*time.Second)
	} else if d.allDay {
		d.end = d.start.AddDate(0, 0, 1)
	} else {
		d.end = d.start
	}
	if d.end.Before(d.start) {
		e.lose("DTEND", item.LossApproximated, CodeValueOutOfRange, "the end is before the start")
		d.end = d.start
	}
}

func minutesBetween(start, end time.Time) int32 {
	return int32(max(min((end.Unix()-start.Unix())/60, math.MaxInt32), 0))
}

// busyStatus reads the free or busy state (MS-OXCICAL section
// 2.1.3.1.1.20.4 and 2.1.3.1.1.20.28).
func (e *eventImport) busyStatus(v *calendar.Component) mapi.BusyStatus {
	transp, _ := e.value(v, "TRANSP")
	if s, ok := e.value(v, "X-MICROSOFT-CDO-BUSYSTATUS"); ok {
		if b, ok := busyValues[ascii.UpperASCII(s)]; ok {
			return b
		}
	}
	if strings.EqualFold(transp, "TRANSPARENT") {
		return mapi.BusyFree
	}
	if s, _ := e.value(v, "STATUS"); strings.EqualFold(s, "TENTATIVE") {
		return mapi.BusyStatus(1)
	}
	return mapi.BusyStatus(2)
}

// event converts the events of one UID.
func (e *eventImport) event(g *seriesGroup) *mapi.Message {
	v := g.master
	overrides := g.overrides
	alone := v == nil
	if alone {
		// An override without its series stands for one instance.
		v, overrides = overrides[0], overrides[1:]
		for range overrides {
			e.lose("RECURRENCE-ID", item.LossDropped, CodeOverrideWithoutSeries, "there is no series to change")
		}
		overrides = nil
	}
	for range g.extra {
		e.lose("UID", item.LossDropped, CodeDuplicateUIDNotConverted, "another event has this UID")
	}
	m := mapi.NewMessage()
	o := &m.Object

	d := &details{}
	e.times(v, d)
	summary, _ := e.value(v, "SUMMARY")
	if summary != "" {
		d.subject = v.Summary()
	}
	if e.prop(v, "LOCATION") != nil {
		d.location = v.Location()
	}
	d.body, d.html = e.describe(v)
	d.busy = e.busyStatus(v)

	e.prop(v, "UID")
	var id, clean []byte
	if uid := v.UID(); uid != "" {
		clean = globalID(uid)
		clear(clean[16:20])
		id = clean
	}

	// The class of the item (MS-OXCICAL section 2.1.3.1.1.1).
	class, counter := "IPM.Appointment", false
	var attendees []calendar.Attendee
	e.props(v, "ATTENDEE")
	attendees = v.Attendees()
	if len(attendees) > e.c.limits.MaxRecipients {
		e.lose("ATTENDEE", item.LossDropped, CodeLimitExceeded, "more attendees than the limit allows")
		attendees = attendees[:e.c.limits.MaxRecipients]
	}
	reply := e.method == "REPLY" || e.method == "COUNTER"
	switch e.method {
	case "", "PUBLISH":
	case "REQUEST":
		class = "IPM.Schedule.Meeting.Request"
	case "CANCEL":
		class = "IPM.Schedule.Meeting.Canceled"
	case "REPLY", "COUNTER":
		status := ""
		if len(attendees) > 0 {
			status = ascii.UpperASCII(attendees[0].Status)
		}
		switch {
		case e.method == "COUNTER":
			class, counter = "IPM.Schedule.Meeting.Resp.Tent", true
		case status == "ACCEPTED":
			class = "IPM.Schedule.Meeting.Resp.Pos"
		case status == "DECLINED":
			class = "IPM.Schedule.Meeting.Resp.Neg"
		default:
			class = "IPM.Schedule.Meeting.Resp.Tent"
		}
	default:
		e.lose("METHOD", item.LossApproximated, CodeMethodNotMapped, "no message class stands for this method")
	}
	set(o, mapi.String(mapi.PidTagMessageClass, class))
	setSubject(o, d.subject)
	setBody(o, d.body, d.html)
	setText(o, mapi.PidLidLocation, d.location)
	e.common(o, v)
	if id != nil {
		if rid := v.RecurrenceID(); alone && !rid.IsZero() {
			id = withInstance(id, rid.Wall)
		}
		set(o, mapi.Binary(mapi.PidLidGlobalObjectId, id), mapi.Binary(mapi.PidLidCleanGlobalObjectId, clean))
	}
	e.prop(v, "DTSTAMP")
	if t := v.Stamp(); !t.IsZero() {
		key := mapi.PidLidOwnerCriticalChange
		if reply {
			key = mapi.PidLidAttendeeCriticalChange
		}
		set(o, mapi.Time(key, t.Wall))
	}
	e.value(v, "X-MICROSOFT-CDO-ALLDAYEVENT")
	if s, ok := e.value(v, "X-MICROSOFT-CDO-INTENDEDSTATUS"); ok {
		if b, ok := busyValues[ascii.UpperASCII(s)]; ok {
			set(o, mapi.Int32(mapi.PidLidIntendedBusyStatus, int32(b)))
		}
	}
	sequence, hasSequence := v.Sequence()
	if e.prop(v, "SEQUENCE") == nil {
		hasSequence = false
	}
	if s, ok := e.value(v, "X-MICROSOFT-CDO-APPT-SEQUENCE"); ok && !hasSequence {
		if n, err := strconv.Atoi(s); err == nil {
			sequence, hasSequence = n, true
		}
	}
	if hasSequence && sequence >= 0 && sequence <= math.MaxInt32 {
		set(o, mapi.Int32(mapi.PidLidAppointmentSequence, int32(sequence)))
	}

	start, end := d.start, d.end
	if counter {
		set(o, mapi.Bool(mapi.PidLidAppointmentCounterProposal, true),
			mapi.Time(mapi.PidLidAppointmentProposedStartWhole, start),
			mapi.Time(mapi.PidLidAppointmentProposedEndWhole, end))
	}
	set(o,
		mapi.Time(mapi.PidLidAppointmentStartWhole, start), mapi.Time(mapi.PidLidAppointmentEndWhole, end),
		mapi.Time(mapi.PidLidCommonStart, start), mapi.Time(mapi.PidLidCommonEnd, end),
		mapi.Time(mapi.PidTagStartDate, start), mapi.Time(mapi.PidTagEndDate, end),
		mapi.Int32(mapi.PidLidAppointmentDuration, minutesBetween(start, end)),
		mapi.Bool(mapi.PidLidAppointmentSubType, d.allDay),
		mapi.Int32(mapi.PidLidBusyStatus, int32(d.busy)))
	if t := v.RecurrenceID(); alone && !t.IsZero() {
		e.prop(v, "RECURRENCE-ID")
		u, _ := e.instant(t, "RECURRENCE-ID")
		set(o, mapi.Time(mapi.PidLidExceptionReplaceTime, u))
	}

	d.delta, d.reminder = e.alarm(v, start, end)
	if d.reminder {
		setReminder(o, start, d.delta)
	}

	meeting := e.people(m, v, attendees, reply)
	state := int32(0)
	if meeting {
		state |= 1 // asfMeeting
	}
	if e.method == "REQUEST" || e.method == "CANCEL" {
		state |= 2 // asfReceived
	}
	status, _ := e.value(v, "STATUS")
	switch {
	case e.method == "CANCEL" || strings.EqualFold(status, "CANCELLED"):
		state |= 4 // asfCanceled
	case status != "":
		e.lose("STATUS", item.LossDropped, CodeStatusNotExported, "only CANCELLED is kept")
	}
	if state != 0 {
		set(o, mapi.Int32(mapi.PidLidAppointmentStateFlags, state))
	}

	if !e.series(m, v, overrides, d) {
		if d.zone != nil && !d.allDay {
			e.zoneProperties(o, d.zone, d.endZone, start.Year())
		}
		if len(overrides) > 0 {
			for range overrides {
				e.lose("RECURRENCE-ID", item.LossDropped, CodeOverrideWithoutSeries, "there is no series to change")
			}
		}
	}
	e.sweep(v)
	return m
}

func setSubject(o *mapi.Object, s string) {
	if s != "" {
		set(o, mapi.String(mapi.PidTagSubject, s), mapi.String(mapi.PidTagNormalizedSubject, s),
			mapi.String(mapi.PidTagSubjectPrefix, ""))
	}
}

// people adds the organizer and the attendees, and reports whether the item is
// a meeting.
func (e *eventImport) people(m *mapi.Message, v *calendar.Component, attendees []calendar.Attendee, reply bool) bool {
	o := &m.Object
	e.prop(v, "ORGANIZER")
	organizer, hasOrganizer := v.Organizer()
	var organizerAddress item.Address
	if hasOrganizer {
		if a := calendarAddress(organizer); a != "" {
			organizerAddress = item.Address{Name: organizer.CommonName, Addr: a}
		} else {
			hasOrganizer = false
			e.lose("ORGANIZER", item.LossDropped, CodeOrganizerNotMailto, "the organizer has no mail address")
		}
	}
	responseRequested, declined := 0, 0
	add := func(address item.Address, kind mapi.RecipientType, flags int32, track mapi.ResponseStatus) {
		r := mapi.NewRecipient(
			mapi.Int32(mapi.PidTagRecipientType, int32(kind)),
			mapi.String(mapi.PidTagDisplayName, displayName(address)),
			mapi.String(mapi.PidTagRecipientDisplayName, displayName(address)),
			mapi.Int32(mapi.PidTagRecipientFlags, flags),
			mapi.Int32(mapi.PidTagRecipientTrackStatus, int32(track)))
		if address.Addr != "" {
			set(&r.Object, mapi.String(mapi.PidTagAddressType, "SMTP"), mapi.String(mapi.PidTagEmailAddress, address.Addr),
				mapi.String(mapi.PidTagSmtpAddress, address.Addr))
		}
		m.AddRecipient(r)
	}

	if reply {
		// The sender of a response is the attendee who answers, and the one
		// it goes to is the organizer (RFC 5546 section 3.2.3).
		if len(attendees) > 1 {
			e.lose("ATTENDEE", item.LossDropped, CodeAdditionalAttendeesInReply, "a reply names the one who answers")
		}
		if len(attendees) > 0 {
			if a := calendarAddress(attendees[0]); a != "" {
				from := item.Address{Name: attendees[0].CommonName, Addr: a}
				setAuthor(o, from)
				setSentBy(o, attendees[0].SentBy)
			} else {
				e.lose("ATTENDEE", item.LossApproximated, CodeAttendeeWithoutAddress, "an attendee has no mail address")
			}
		}
		if hasOrganizer {
			add(organizerAddress, mapi.RecipientTo, 1, mapi.ResponseNone)
		}
		return true
	}

	meeting := len(attendees) > 0 || e.method == "REQUEST" || e.method == "CANCEL"
	if hasOrganizer {
		setAuthor(o, organizerAddress)
		setSentBy(o, organizer.SentBy)
		if meeting {
			add(organizerAddress, mapi.RecipientTo, 3, mapi.ResponseNone) // sendable and organizer
		}
	}
	for _, a := range attendees {
		address := item.Address{Name: a.CommonName, Addr: calendarAddress(a)}
		if address.Addr == "" {
			e.lose("ATTENDEE", item.LossApproximated, CodeAttendeeWithoutAddress, "an attendee has no mail address")
			if address.Name == "" {
				continue
			}
		}
		if hasOrganizer && address.Addr != "" && strings.EqualFold(address.Addr, organizerAddress.Addr) {
			continue
		}
		kind := mapi.RecipientTo
		switch role := ascii.UpperASCII(a.Role); role {
		case "", "REQ-PARTICIPANT":
		case "OPT-PARTICIPANT":
			kind = mapi.RecipientCc
		case "NON-PARTICIPANT":
			kind = mapi.RecipientCc
		default:
			e.lose("ATTENDEE;ROLE", item.LossApproximated, CodeAttendeeRoleNotCarried, "no recipient type stands for the role")
		}
		switch ascii.UpperASCII(a.UserType) {
		case "", "INDIVIDUAL":
			if ascii.UpperASCII(a.Role) == "NON-PARTICIPANT" {
				e.lose("ATTENDEE;ROLE", item.LossApproximated, CodeAttendeeRoleNotCarried, "no recipient type stands for the role")
			}
		case "RESOURCE":
			kind = mapi.RecipientBcc
		case "ROOM":
			kind = mapi.RecipientBcc
			e.lose("ATTENDEE;CUTYPE", item.LossApproximated, CodeAttendeeTypeApproximated, "a room is stored as a resource")
		default:
			e.lose("ATTENDEE;CUTYPE", item.LossApproximated, CodeAttendeeTypeApproximated, "the type of attendee is not kept")
		}
		track := mapi.ResponseNone
		switch status := ascii.UpperASCII(a.Status); status {
		case "", "NEEDS-ACTION":
		default:
			t, ok := trackValues[status]
			if !ok {
				e.lose("ATTENDEE;PARTSTAT", item.LossDropped, CodePartstatNotCarried, "no response status stands for it")
			}
			track = t
		}
		if a.RSVP {
			responseRequested++
		} else {
			declined++
		}
		if a.Property != nil {
			for _, p := range a.Property.Params() {
				switch ascii.UpperASCII(p.Name) {
				case "CN", "ROLE", "PARTSTAT", "CUTYPE", "RSVP":
				default:
					e.lose("ATTENDEE;"+ascii.UpperASCII(p.Name), item.LossDropped, CodeParameterNotMapped, "has no property of a recipient")
				}
			}
		}
		add(address, kind, 1, track)
	}
	if responseRequested > 0 {
		set(o, mapi.Bool(mapi.PidTagResponseRequested, true))
		if declined > 0 {
			e.lose("ATTENDEE;RSVP", item.LossApproximated, CodeRSVPIsPerMessage, "an item asks all for a response or none")
		}
	}
	return meeting
}

// taskGUID returns the 16 bytes of PidLidTaskGlobalId for a UID, and whether
// the UID comes back from them.
func taskGUID(uid string) ([]byte, bool) {
	if h, ok := strings.CutSuffix(uid, uidDomain); ok && len(h) == 32 && h == strings.ToLower(h) {
		if b, err := hex.DecodeString(h); err == nil {
			return b, true
		}
	}
	sum := sha256.Sum256([]byte(uid))
	return sum[:16], false
}

// task converts a VTODO (MS-OXCICAL and MS-OXOTASK).
func (e *eventImport) task(v *calendar.Component) *mapi.Message {
	m := mapi.NewMessage()
	o := &m.Object
	set(o, mapi.String(mapi.PidTagMessageClass, "IPM.Task"))
	e.prop(v, "SUMMARY")
	setSubject(o, v.Summary())
	plain, html := e.describe(v)
	setBody(o, plain, html)
	e.common(o, v)
	e.prop(v, "DTSTAMP")
	e.prop(v, "UID")
	if uid := v.UID(); uid != "" {
		id, exact := taskGUID(uid)
		set(o, mapi.Binary(mapi.PidLidTaskGlobalId, id))
		if !exact {
			e.lose("UID", item.LossApproximated, CodeUIDReplacedByGUID, "a task keeps an identifier of 16 bytes")
		}
	}

	// Task dates are days, kept at midnight.
	date := func(name string, t cl.Time) time.Time {
		if e.prop(v, name) == nil || t.IsZero() {
			return time.Time{}
		}
		if t.Kind != cl.TimeDate {
			e.lose(name, item.LossApproximated, CodeTimeOfDayDropped, "a task keeps the day")
		}
		return day(t.Wall)
	}
	start, due := date("DTSTART", v.Start()), date("DUE", v.Due())
	if !start.IsZero() {
		set(o, mapi.Time(mapi.PidLidTaskStartDate, start), mapi.Time(mapi.PidLidCommonStart, start))
	}
	if !due.IsZero() {
		set(o, mapi.Time(mapi.PidLidTaskDueDate, due), mapi.Time(mapi.PidLidCommonEnd, due))
	}

	status, stated := e.value(v, "STATUS")
	state := mapi.TaskNotStarted
	done := v.Completed()
	e.prop(v, "COMPLETED")
	switch ascii.UpperASCII(status) {
	case "NEEDS-ACTION":
	case "IN-PROCESS":
		state = mapi.TaskInProgress
	case "COMPLETED":
		state = mapi.TaskComplete
	case "CANCELLED":
		state = mapi.TaskDeferred
		e.lose("STATUS", item.LossApproximated, CodeTaskCancelledAsDeferred, "there is no cancelled task")
	default:
		if !done.IsZero() {
			state = mapi.TaskComplete
		}
		if stated {
			e.lose("STATUS", item.LossApproximated, CodeStatusNotCarried, "not a status of a to-do")
		}
	}
	set(o, mapi.Int32(mapi.PidLidTaskStatus, int32(state)), mapi.Bool(mapi.PidLidTaskComplete, state == mapi.TaskComplete))
	if state == mapi.TaskComplete {
		set(o, mapi.Float64(mapi.PidLidPercentComplete, 1))
	}
	if e.prop(v, "PERCENT-COMPLETE") != nil {
		if p, ok := v.PercentComplete(); ok && p >= 0 && p <= 100 {
			set(o, mapi.Float64(mapi.PidLidPercentComplete, float64(p)/100))
		}
	}
	if !done.IsZero() {
		set(o, mapi.Time(mapi.PidLidTaskDateCompleted, done.Wall))
	}

	from := start
	if from.IsZero() {
		from = due
	}
	e.taskReminder(o, v, from, due)
	e.taskRecurrence(m, v, start)
	e.sweep(v)
	return m
}

// taskReminder stores the first alarm of a to-do. An absolute trigger is the
// time of the reminder, which may well follow the start of the task.
func (e *eventImport) taskReminder(o *mapi.Object, v *calendar.Component, from, due time.Time) {
	var at time.Time
	if alarms := v.Alarms(); len(alarms) > 0 {
		if p := alarms[0].Component.Property("TRIGGER"); p != nil {
			if t, ok := cl.ParseTime(strings.TrimSpace(p.Value()), ""); ok {
				at = t.Wall
			}
		}
		if !at.IsZero() && len(alarms) > 1 {
			e.lose("VALARM", item.LossDropped, CodeAdditionalAlarms, "an item has one reminder")
		}
	}
	if at.IsZero() {
		delta, ok := e.alarm(v, from, due)
		if !ok {
			return
		}
		if !from.IsZero() {
			at = from.Add(-time.Duration(delta) * time.Minute)
		}
	}
	set(o, mapi.Bool(mapi.PidLidReminderSet, true))
	if !at.IsZero() {
		set(o, mapi.Time(mapi.PidLidReminderTime, at), mapi.Time(mapi.PidLidReminderSignalTime, at))
	}
}

// setAuthor names who an item is from and on whose behalf.
func setAuthor(o *mapi.Object, a item.Address) {
	for _, p := range []person{representingIDs, senderIDs} {
		p.set(o, a)
		set(o, mapi.String(p.smtp, a.Addr))
	}
}

// setSentBy makes the SENT-BY of a calendar address the sender, where the
// author is another (RFC 5545 section 3.2.18).
func setSentBy(o *mapi.Object, value string) {
	a := calendarAddress(calendar.Attendee{Address: value})
	if a == "" {
		return
	}
	senderIDs.set(o, item.Address{Addr: a})
	set(o, mapi.String(senderIDs.smtp, a))
}
