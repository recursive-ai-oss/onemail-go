package mapi

import (
	"fmt"
	"slices"
	"time"

	"recursiveai.org/go/onemail/item"
)

// AppointmentKind says what an item of the calendar family is (MS-OXOCAL
// sections 2.2.2 to 2.2.10).
type AppointmentKind uint8

// The kinds.
const (
	AppointmentItem AppointmentKind = iota + 1
	MeetingRequest
	MeetingAccepted
	MeetingTentative
	MeetingDeclined
	MeetingCancellation
	MeetingForwardNotification
	// AppointmentException is the message embedded in the attachment that
	// holds a changed instance of a series.
	AppointmentException
)

var appointmentClasses = []struct {
	class string
	kind  AppointmentKind
}{
	{"IPM.Appointment", AppointmentItem},
	{"IPM.Schedule.Meeting.Request", MeetingRequest},
	{"IPM.Schedule.Meeting.Resp.Pos", MeetingAccepted},
	{"IPM.Schedule.Meeting.Resp.Tent", MeetingTentative},
	{"IPM.Schedule.Meeting.Resp.Neg", MeetingDeclined},
	{"IPM.Schedule.Meeting.Canceled", MeetingCancellation},
	{"IPM.Schedule.Meeting.Notification.Forward", MeetingForwardNotification},
	{"IPM.OLE.CLASS.{00061055-0000-0000-C000-000000000046}", AppointmentException},
}

var appointmentNames = [...]string{"unknown", "appointment", "meeting-request", "meeting-response-accepted",
	"meeting-response-tentative", "meeting-response-declined", "meeting-cancellation",
	"meeting-forward-notification", "exception"}

// String returns a lower-case name such as "meeting-request".
func (k AppointmentKind) String() string { return nameOf(appointmentNames[:], int(k)) }

func nameOf(names []string, i int) string {
	if i < 0 || i >= len(names) {
		return names[0]
	}
	return names[i]
}

// BusyStatus is how an appointment shows in free/busy time
// (PidLidBusyStatus).
type BusyStatus int32

// The statuses.
const (
	BusyFree BusyStatus = iota
	BusyTentative
	BusyBusy
	BusyOutOfOffice
	BusyWorkingElsewhere
)

var busyNames = [...]string{"free", "tentative", "busy", "out-of-office", "working-elsewhere"}

// String returns a lower-case name such as "out-of-office".
func (s BusyStatus) String() string {
	if s < 0 || int(s) >= len(busyNames) {
		return ID(s).String()
	}
	return busyNames[s]
}

// ResponseStatus is an answer to a meeting (PidLidResponseStatus).
type ResponseStatus int32

// The answers.
const (
	ResponseNone ResponseStatus = iota
	ResponseOrganized
	ResponseTentative
	ResponseAccepted
	ResponseDeclined
	ResponseNotResponded
)

var responseNames = [...]string{"none", "organized", "tentative", "accepted", "declined", "not-responded"}

// String returns a lower-case name such as "accepted".
func (s ResponseStatus) String() string {
	if s < 0 || int(s) >= len(responseNames) {
		return ID(s).String()
	}
	return responseNames[s]
}

// AttendeeRole is the part an attendee plays.
type AttendeeRole uint8

// The roles, from the recipient type.
const (
	AttendeeRequired AttendeeRole = iota + 1
	AttendeeOptional
	AttendeeResource
)

var roleNames = [...]string{"unknown", "required", "optional", "resource"}

// String returns a lower-case name such as "optional".
func (r AttendeeRole) String() string { return nameOf(roleNames[:], int(r)) }

// Attendee is one invited person or resource.
type Attendee struct {
	item.Address
	Role     AttendeeRole
	Response ResponseStatus
	// ResponseTime is when the answer was given; zero when unknown.
	ResponseTime time.Time
	Organizer    bool
	// Deleted marks an attendee removed from one instance of a series.
	Deleted bool
}

// ModifiedInstance is a changed instance of a series. Times are wall clock
// times of the series' zone.
type ModifiedInstance struct {
	OriginalStart, Start, End time.Time
	// Info is the record of the recurrence structure.
	Info Exception
	// Message is the embedded message that holds the instance, or nil.
	Message *Message
}

// Appointment is what a calendar item or meeting message says (MS-OXOCAL). It
// is read from the properties when [Message.Appointment] is called and does not
// follow later changes. Pointer fields are nil when the property is absent.
type Appointment struct {
	Kind AppointmentKind
	// MeetingMessage marks a request, answer or cancellation; Meeting an
	// appointment that has attendees (the meeting flag of
	// PidLidAppointmentStateFlags).
	MeetingMessage, Meeting bool
	Subject, Location       string
	// Start and End are instants in UTC, zero when absent. StartLocal and
	// EndLocal are the wall clock times in the item's own zone, equal to them
	// when the item states no zone.
	Start, End           time.Time
	StartLocal, EndLocal time.Time
	AllDay               bool
	BusyStatus           *BusyStatus
	IntendedBusyStatus   *BusyStatus
	ResponseStatus       *ResponseStatus
	Sensitivity          *int32
	Importance           *int32
	StateFlags           int32
	Canceled             bool
	Sequence             *int32
	MeetingType          *int32
	// MeetingUpdate marks a request that updates an earlier one.
	MeetingUpdate   bool
	ReminderSet     bool
	ReminderMinutes *int32
	// GlobalObjectID and CleanGlobalObjectID identify the meeting and its
	// series (MS-OXOCAL sections 2.2.1.27 and 2.2.1.28); nil when absent.
	GlobalObjectID, CleanGlobalObjectID []byte
	Recurring                           bool
	Organizer                           *item.Address
	Attendees                           []Attendee
	TimeZone                            *TimeZone
	Recurrence                          *AppointmentRecurrence
	Exceptions                          []ModifiedInstance
	// DeletedInstances are the days of the series that were removed.
	DeletedInstances []time.Time
	Defects          []item.Defect
}

func (o *Object) optional(k Key) *int32 {
	if v, ok := o.Int32(k); ok {
		return &v
	}
	return nil
}

func (o *Object) flag(k Key) bool {
	v, _ := o.Bool(k)
	return v
}

func (o *Object) utc(k Key) time.Time {
	t, _ := o.Time(k)
	return t
}

// classOneOf reports whether the message class is base or a subclass of it.
func (m *Message) classOneOf(base string) bool { return classIs(m.Class(), base) }

// Appointment returns the calendar view of an appointment, meeting message or
// exception, and false for any other item.
func (m *Message) Appointment() (*Appointment, bool) {
	var kind AppointmentKind
	for _, c := range appointmentClasses {
		if m.classOneOf(c.class) {
			kind = c.kind
			break
		}
	}
	if kind == 0 {
		return nil, false
	}
	a := &Appointment{
		Kind:            kind,
		MeetingMessage:  kind >= MeetingRequest && kind <= MeetingForwardNotification,
		Location:        m.text(PidLidLocation),
		Start:           m.utc(PidLidAppointmentStartWhole),
		End:             m.utc(PidLidAppointmentEndWhole),
		AllDay:          m.flag(PidLidAppointmentSubType),
		Sensitivity:     m.optional(PidTagSensitivity),
		Importance:      m.optional(PidTagImportance),
		Sequence:        m.optional(PidLidAppointmentSequence),
		MeetingType:     m.optional(PidLidMeetingType),
		ReminderSet:     m.flag(PidLidReminderSet),
		ReminderMinutes: m.optional(PidLidReminderDelta),
	}
	a.Subject, _ = m.Subject()
	if v := m.optional(PidLidBusyStatus); v != nil {
		a.BusyStatus = (*BusyStatus)(v)
	}
	if v := m.optional(PidLidIntendedBusyStatus); v != nil {
		a.IntendedBusyStatus = (*BusyStatus)(v)
	}
	if v := m.optional(PidLidResponseStatus); v != nil {
		a.ResponseStatus = (*ResponseStatus)(v)
	}
	a.StateFlags, _ = m.Int32(PidLidAppointmentStateFlags)
	a.Meeting = a.StateFlags&1 != 0
	a.Canceled = a.StateFlags&4 != 0
	// mtgFull and mtgInfo of PidLidMeetingType.
	a.MeetingUpdate = a.MeetingType != nil && *a.MeetingType&0x30000 != 0
	a.GlobalObjectID, _ = m.Binary(PidLidGlobalObjectId)
	a.CleanGlobalObjectID, _ = m.Binary(PidLidCleanGlobalObjectId)
	if from := m.From(); len(from) > 0 {
		a.Organizer = &from[0]
	}
	a.Attendees = m.attendees()
	if a.Start.IsZero() || a.End.IsZero() {
		a.report(DefectMissingTime)
	}

	blob, _ := m.Binary(PidLidAppointmentRecur)
	a.Recurring = m.flag(PidLidRecurring) || len(blob) > 0
	if len(blob) > 0 {
		r, defects := ParseAppointmentRecurrence(blob, WithBlobEncoding(m.Encoding()))
		a.Recurrence, a.Defects = r, append(a.Defects, defects...)
	}
	a.TimeZone = m.timeZone(a.Recurrence != nil, &a.Defects)
	a.StartLocal, a.EndLocal = a.Start, a.End
	if z := a.TimeZone; z != nil {
		if !a.Start.IsZero() {
			a.StartLocal = z.Local(a.Start)
		}
		if !a.End.IsZero() {
			end := z
			if d := m.zoneDefinition(PidLidAppointmentTimeZoneDefinitionEndDisplay, new([]item.Defect)); d != nil && !a.Recurring {
				if rule, ok := d.Effective(); ok {
					end = newTimeZone(d.KeyName, d, d.Rules, rule)
				}
			}
			a.EndLocal = end.Local(a.End)
		}
	}
	if a.Recurrence != nil {
		m.instances(a)
	}
	return a, true
}

func (a *Appointment) report(code item.Code) {
	a.Defects = append(a.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
}

func (m *Message) attendees() []Attendee {
	// A table that cannot be read is reported by Defects.
	list, _ := m.RecipientTable()
	r := resolver{m: m}
	var out []Attendee
	for _, x := range list {
		role := AttendeeRole(0)
		switch x.Type() {
		case RecipientTo:
			role = AttendeeRequired
		case RecipientCc:
			role = AttendeeOptional
		case RecipientBcc:
			role = AttendeeResource
		default:
			continue
		}
		response, _ := x.Int32(PidTagRecipientTrackStatus)
		flags, _ := x.Int32(PidTagRecipientFlags)
		out = append(out, Attendee{
			Address:      r.address(x.party(), ""),
			Role:         role,
			Response:     ResponseStatus(response),
			ResponseTime: x.utc(PidTagRecipientTrackStatusTime),
			// recipOrganizer and recipExceptionalDeleted of
			// PidTagRecipientFlags.
			Organizer: flags&0x2 != 0,
			Deleted:   flags&0x20 != 0,
		})
	}
	return out
}

func (m *Message) zoneDefinition(k Key, defects *[]item.Defect) *TimeZoneDefinition {
	b, ok := m.Binary(k)
	if !ok {
		return nil
	}
	d, found := ParseTimeZoneDefinition(b)
	*defects = append(*defects, found...)
	if d == nil || len(d.Rules) == 0 {
		return nil
	}
	return d
}

// timeZone returns the zone of an appointment: for a series the definition of
// its recurrence or else the structure, which is what the pattern's times are
// in, and for a single appointment the definition of its start or else the
// structure.
func (m *Message) timeZone(series bool, defects *[]item.Defect) *TimeZone {
	first, second := Key(PidLidAppointmentTimeZoneDefinitionStartDisplay), Key(PidLidAppointmentTimeZoneDefinitionRecur)
	if series {
		first, second = second, nil
	}
	description := m.text(PidLidTimeZoneDescription)
	for _, k := range []Key{first, second} {
		if k == nil {
			continue
		}
		if d := m.zoneDefinition(k, defects); d != nil {
			rule, _ := d.Effective()
			id := d.KeyName
			if id == "" {
				id = description
			}
			if id == "" {
				id = offsetName(rule)
			}
			return newTimeZone(id, d, d.Rules, rule)
		}
	}
	b, ok := m.Binary(PidLidTimeZoneStruct)
	if !ok {
		return nil
	}
	s, found := ParseTimeZoneStruct(b)
	*defects = append(*defects, found...)
	if s == nil {
		return nil
	}
	if description == "" {
		description = offsetName(s.Rule)
	}
	return newTimeZone(description, nil, []TimeZoneRule{s.Rule}, s.Rule)
}

func offsetName(r TimeZoneRule) string {
	minutes := -int(r.Bias)
	sign := '+'
	if minutes < 0 {
		sign, minutes = '-', -minutes
	}
	return fmt.Sprintf("UTC%c%02d:%02d", sign, minutes/60, minutes%60)
}

// instances fills the changed and removed instances of a series, pairing each
// exception with the attachment that holds its message.
func (m *Message) instances(a *Appointment) {
	rec := a.Recurrence
	type candidate struct {
		message *Message
		used    bool
	}
	// Attachments of exception messages by the local start they give.
	byStart := map[Minutes][]*candidate{}
	var all []*candidate
	attachments, _ := m.AttachmentTable()
	for _, at := range attachments {
		if !at.HasMessage() {
			continue
		}
		inner, err := at.Message()
		if err != nil || inner == nil {
			continue
		}
		start, ok := at.Time(PidTagExceptionStartTime)
		if !ok && !inner.classOneOf(appointmentClasses[len(appointmentClasses)-1].class) {
			continue
		}
		c := &candidate{message: inner}
		all = append(all, c)
		if ok {
			byStart[MinutesOf(start)] = append(byStart[MinutesOf(start)], c)
		}
	}
	originals := map[Minutes]bool{}
	for _, e := range rec.Exceptions {
		instance := ModifiedInstance{OriginalStart: e.OriginalStart.Time(), Start: e.Start.Time(), End: e.End.Time(), Info: e}
		originals[e.OriginalStart/1440] = true
		for list := byStart[e.Start]; len(list) > 0; list = byStart[e.Start] {
			byStart[e.Start] = list[1:]
			if !list[0].used {
				list[0].used, instance.Message = true, list[0].message
				break
			}
		}
		a.Exceptions = append(a.Exceptions, instance)
	}
	// Messages whose attachment gives no usable time are paired by the
	// instant they replace.
	byReplaced := map[Minutes]*candidate{}
	for _, c := range all {
		if t, ok := c.message.Time(PidLidExceptionReplaceTime); ok && !c.used {
			if a.TimeZone != nil {
				t = a.TimeZone.Local(t)
			}
			byReplaced[MinutesOf(t)] = c
		}
	}
	for i := range a.Exceptions {
		e := &a.Exceptions[i]
		if c := byReplaced[e.Info.OriginalStart]; e.Message == nil && c != nil && !c.used {
			c.used, e.Message = true, c.message
		}
		if e.Message == nil {
			a.report(DefectExceptionWithoutAttachment)
		}
	}
	if slices.ContainsFunc(all, func(c *candidate) bool { return !c.used }) {
		a.report(DefectAttachmentWithoutException)
	}
	for _, d := range rec.Pattern.DeletedDates {
		if !originals[d/1440] {
			a.DeletedInstances = append(a.DeletedInstances, d.Time())
		}
	}
}
