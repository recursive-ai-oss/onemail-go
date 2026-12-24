package convert

import (
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// ToICalendar converts an Outlook appointment, meeting message or task to
// iCalendar (MS-OXCICAL): a VCALENDAR holding a VEVENT, with one more for each
// changed instance of a series, or a VTODO, and the VTIMEZONE components their
// times name. Any other item gives a VCALENDAR with no component and a report
// of [CodeMessageClassNotCarried].
//
// Times keep the zone the item states, and are in UTC where it states none.
// DTSTAMP is the time the item was last modified, or else created, or else
// starts.
//
// The options are [WithLimits], [WithProductID] and
// [WithoutMicrosoftExtensions]. An error means the item's recipients,
// attachments or body could not be read.
func ToICalendar(m *mapi.Message, opts ...Option) (*calendar.Calendar, item.LossReport, error) {
	if err := m.Stale(); err != nil {
		return nil, nil, err
	}
	ic := &icalConv{c: newConfig(opts), used: keys()}
	out := calendar.New()
	root := out.Document().Root.Components("VCALENDAR")[0]
	_, _ = root.Set("PRODID", cl.EscapeText(cleanLine(ic.c.productID)))

	var err error
	switch app, ok := m.Appointment(); {
	case ok:
		err = ic.appointment(root, m, app)
	default:
		if task, ok := m.Task(); ok {
			err = ic.task(root, m, task)
		} else {
			ic.r.property(mapi.PidTagMessageClass, "", item.LossDropped, CodeMessageClassNotCarried, "not an appointment, meeting message or task")
		}
	}
	if err != nil {
		return nil, nil, err
	}
	return out, ic.r.Report(), nil
}

type icalConv struct {
	c    *config
	r    reporter
	used keySet // properties of the item that were carried
}

func text1(m *mapi.Message, k mapi.Key) string {
	s, _ := m.String(k)
	return s
}

func flag1(m *mapi.Message, k mapi.Key) bool {
	v, _ := m.Bool(k)
	return v
}

func time1(m *mapi.Message, k mapi.Key) time.Time {
	t, _ := m.Time(k)
	return t
}

// event is what one VEVENT says.
type event struct {
	uid               string
	stamp             time.Time
	recurrenceID      when
	start, end        when
	summary, location string
	description       string
	sensitivity       *int32
	importance        *int32
	busy, intended    *mapi.BusyStatus
	sequence          *int32
	allDay            bool
	created, modified time.Time
	organizer         *item.Address
	// sentBy is who sent for the organizer, or in a reply for the attendee
	// (RFC 5545 section 3.2.18).
	sentBy              string
	repliedBy           bool
	attendees           []mapi.Attendee
	rsvp                bool
	reminder            bool
	reminderMinutes     int32
	categories          []string
	rule                string
	exceptionDates      []when
	microsoftExtensions bool
}

var classes = [...]string{"PUBLIC", "X-PERSONAL", "PRIVATE", "CONFIDENTIAL"}

var busyStatuses = [...]string{"FREE", "TENTATIVE", "BUSY", "OOF", "WORKINGELSEWHERE"}

var partStats = map[mapi.ResponseStatus]string{
	mapi.ResponseTentative: "TENTATIVE",
	mapi.ResponseAccepted:  "ACCEPTED",
	mapi.ResponseDeclined:  "DECLINED",
}

// classPriority writes CLASS and PRIORITY (MS-OXCICAL sections
// 2.1.3.1.1.20.4 and 2.1.3.1.1.20.14).
func classPriority(c *cl.Component, sensitivity, importance *int32) {
	if s := sensitivity; s != nil && *s >= 0 && int(*s) < len(classes) {
		line(c, "CLASS", classes[*s])
	}
	if i := importance; i != nil && *i >= 0 && *i <= 2 {
		line(c, "PRIORITY", [...]string{"9", "5", "1"}[*i])
	}
}

func categoryLine(c *cl.Component, list []string) {
	var out []string
	for _, s := range list {
		if s = cleanText(s); s != "" {
			out = append(out, cl.EscapeText(s))
		}
	}
	if len(out) > 0 {
		line(c, "CATEGORIES", strings.Join(out, ","))
	}
}

func displayAlarm(c *cl.Component, trigger string, params ...string) {
	a := child(c, "VALARM")
	line(a, "TRIGGER", trigger, params...)
	line(a, "ACTION", "DISPLAY")
	line(a, "DESCRIPTION", "Reminder")
}

// defaultReminder in PidLidReminderDelta asks for the default of 15 minutes
// (MS-OXCICAL section 2.1.3.1.1.20.62).
const defaultReminder = 0x5AE980E1

func writeEvent(cal *cl.Component, e *event) {
	v := child(cal, "VEVENT")
	line(v, "UID", cl.EscapeText(e.uid))
	utcLine(v, "DTSTAMP", e.stamp)
	timeLine(v, "RECURRENCE-ID", e.recurrenceID)
	timeLine(v, "DTSTART", e.start)
	timeLine(v, "DTEND", e.end)
	if e.rule != "" {
		line(v, "RRULE", e.rule)
	}
	// Long lists are split so that no line outgrows what readers accept.
	for list := e.exceptionDates; len(list) > 0; {
		n := min(len(list), 500)
		values := make([]string, n)
		var tzid, kind string
		for i, w := range list[:n] {
			values[i], tzid, kind = w.value()
		}
		line(v, "EXDATE", strings.Join(values, ","), "VALUE", kind, "TZID", tzid)
		list = list[n:]
	}
	text(v, "SUMMARY", e.summary)
	text(v, "LOCATION", e.location)
	text(v, "DESCRIPTION", e.description)
	classPriority(v, e.sensitivity, e.importance)
	if e.busy != nil {
		if *e.busy == mapi.BusyFree {
			line(v, "TRANSP", "TRANSPARENT")
		} else {
			line(v, "TRANSP", "OPAQUE")
		}
	}
	if s := e.sequence; s != nil && *s >= 0 {
		line(v, "SEQUENCE", strconv.Itoa(int(*s)))
	}
	utcLine(v, "CREATED", e.created)
	utcLine(v, "LAST-MODIFIED", e.modified)
	if o := e.organizer; o != nil {
		if addr, ok := mailto(*o); ok {
			sentBy := e.sentBy
			if e.repliedBy {
				sentBy = ""
			}
			line(v, "ORGANIZER", addr, "CN", cleanLine(o.Name), "SENT-BY", sentBy)
		}
	}
	for _, a := range e.attendees {
		sentBy := e.sentBy
		if !e.repliedBy {
			sentBy = ""
		}
		writeAttendee(v, a, e.rsvp, sentBy)
	}
	categoryLine(v, e.categories)
	if e.microsoftExtensions {
		status := func(name string, s *mapi.BusyStatus) {
			if s != nil && *s >= 0 && int(*s) < len(busyStatuses) {
				line(v, name, busyStatuses[*s])
			}
		}
		status("X-MICROSOFT-CDO-BUSYSTATUS", e.busy)
		status("X-MICROSOFT-CDO-INTENDEDSTATUS", e.intended)
		if i := e.importance; i != nil && *i >= 0 && *i <= 2 {
			line(v, "X-MICROSOFT-CDO-IMPORTANCE", strconv.Itoa(int(*i)))
		}
		if s := e.sequence; s != nil && *s >= 0 {
			line(v, "X-MICROSOFT-CDO-APPT-SEQUENCE", strconv.Itoa(int(*s)))
		}
		line(v, "X-MICROSOFT-CDO-ALLDAYEVENT", strings.ToUpper(strconv.FormatBool(e.allDay)))
	}
	if e.reminder {
		minutes := int64(e.reminderMinutes)
		if minutes == defaultReminder {
			minutes = 15
		}
		displayAlarm(v, minutesDuration(-minutes), "RELATED", "START")
	}
}

// writeAttendee writes one ATTENDEE (MS-OXCICAL section 2.1.3.1.1.20.2). One
// without an SMTP address cannot be named by a mailto address and is left out.
func writeAttendee(v *cl.Component, a mapi.Attendee, rsvp bool, sentBy string) {
	addr, ok := mailto(a.Address)
	if !ok {
		return
	}
	role, kind := "REQ-PARTICIPANT", ""
	switch a.Role {
	case mapi.AttendeeOptional:
		role = "OPT-PARTICIPANT"
	case mapi.AttendeeResource:
		role, kind = "NON-PARTICIPANT", "RESOURCE"
	}
	status, ok := partStats[a.Response]
	if !ok {
		status = "NEEDS-ACTION"
	}
	answer := ""
	if rsvp {
		answer = "TRUE"
	}
	line(v, "ATTENDEE", addr, "CN", cleanLine(a.Name), "CUTYPE", kind, "ROLE", role, "PARTSTAT", status, "RSVP", answer, "SENT-BY", sentBy)
}

// appointmentDerived are properties that follow from those a VEVENT carries.
var appointmentDerived = keys(
	mapi.PidLidAppointmentDuration, mapi.PidLidCommonStart, mapi.PidLidCommonEnd, mapi.PidLidClipStart, mapi.PidLidClipEnd,
	mapi.PidLidRecurring, mapi.PidLidIsRecurring, mapi.PidLidRecurrenceType, mapi.PidLidRecurrencePattern,
	mapi.PidLidReminderSignalTime, mapi.PidLidReminderTime, mapi.PidLidTimeZoneDescription, mapi.PidLidSideEffects,
	mapi.PidTagConversationTopic, mapi.PidTagNativeBody, mapi.PidTagRtfInSync, mapi.PidTagDisplayTo, mapi.PidTagDisplayCc,
	mapi.PidTagDisplayBcc, mapi.PidTagInternetCodepage, mapi.PidTagStartDate, mapi.PidTagEndDate,
)

var senderKeys = []mapi.Key{
	mapi.PidTagSentRepresentingName, mapi.PidTagSentRepresentingAddressType, mapi.PidTagSentRepresentingEmailAddress,
	mapi.PidTagSentRepresentingSmtpAddress, mapi.PidTagSenderName, mapi.PidTagSenderAddressType,
	mapi.PidTagSenderEmailAddress, mapi.PidTagSenderSmtpAddress,
}

var recipientKeys = []mapi.Key{
	mapi.PidTagRecipientType, mapi.PidTagDisplayName, mapi.PidTagRecipientDisplayName, mapi.PidTagAddressType,
	mapi.PidTagEmailAddress, mapi.PidTagSmtpAddress,
}

// method returns the METHOD of an appointment (MS-OXCICAL section
// 2.1.3.1.1.1), or "" for a forward notification, which has none.
func method(kind mapi.AppointmentKind, counter bool) string {
	switch kind {
	case mapi.MeetingRequest:
		return "REQUEST"
	case mapi.MeetingAccepted, mapi.MeetingTentative, mapi.MeetingDeclined:
		if counter {
			return "COUNTER"
		}
		return "REPLY"
	case mapi.MeetingCancellation:
		return "CANCEL"
	case mapi.MeetingForwardNotification:
		return ""
	}
	return "PUBLISH"
}

// description returns the plain text body and reports the bodies it stands for.
func (ic *icalConv) description(m *mapi.Message, path string, used keySet) (string, error) {
	body, err := m.TextBody()
	if err != nil {
		return "", err
	}
	if body == nil {
		return "", nil
	}
	s, err := body.Text()
	if err != nil {
		return "", err
	}
	if _, ok := m.Props.Get(mapi.PidTagBody); ok {
		used.add(mapi.PidTagBody)
		if _, ok := m.Props.Get(mapi.PidTagRtfCompressed); ok {
			used.add(mapi.PidTagRtfCompressed)
			ic.r.property(mapi.PidTagRtfCompressed, path, item.LossDropped, CodeRTFBodyNotCarried, "the plain text is the DESCRIPTION")
		}
	} else {
		used.add(mapi.PidTagRtfCompressed)
	}
	return s, nil
}

// sentBy is the SENT-BY value for a message sent for author by another, or "".
func sentBy(m *mapi.Message, author item.Address) string {
	if sender, ok := m.Sender(); ok && !strings.EqualFold(sender.Addr, author.Addr) {
		if addr, ok := mailto(sender); ok {
			return addr
		}
	}
	return ""
}

// stamp is the time a component was made, which iCalendar requires and which is
// taken from the item so that conversion is repeatable.
func stamp(m *mapi.Message, fallback time.Time) time.Time {
	for _, k := range []mapi.Key{mapi.PidTagLastModificationTime, mapi.PidLidOwnerCriticalChange, mapi.PidTagCreationTime} {
		if t := time1(m, k); !t.IsZero() {
			return t
		}
	}
	if !fallback.IsZero() {
		return fallback
	}
	return time.Unix(0, 0).UTC()
}

// day returns midnight of the date of a wall clock time.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// daySpan returns the dates of an all-day event: the end is the first day after
// it.
func daySpan(start, end time.Time) (when, when) {
	if start.IsZero() {
		return when{}, when{}
	}
	first, last := day(start), day(end)
	if end.After(last) {
		last = last.AddDate(0, 0, 1)
	}
	if !last.After(first) {
		last = first.AddDate(0, 0, 1)
	}
	return when{t: first, date: true}, when{t: last, date: true}
}

func (ic *icalConv) appointment(cal *cl.Component, m *mapi.Message, app *mapi.Appointment) error {
	used := ic.used
	used.add(mapi.PidTagMessageClass, mapi.PidTagSubject, mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject,
		mapi.PidLidLocation, mapi.PidLidAppointmentStartWhole, mapi.PidLidAppointmentEndWhole, mapi.PidLidAppointmentSubType,
		mapi.PidLidBusyStatus, mapi.PidTagSensitivity, mapi.PidTagImportance, mapi.PidLidAppointmentSequence,
		mapi.PidLidReminderSet, mapi.PidLidReminderDelta, mapi.PidNameKeywords, mapi.PidTagCreationTime,
		mapi.PidTagLastModificationTime, mapi.PidLidOwnerCriticalChange, mapi.PidLidAppointmentStateFlags,
		mapi.PidLidGlobalObjectId, mapi.PidLidCleanGlobalObjectId, mapi.PidLidAppointmentCounterProposal)
	if !ic.c.noExtensions {
		used.add(mapi.PidLidIntendedBusyStatus)
	}

	counter := flag1(m, mapi.PidLidAppointmentCounterProposal)
	meth := method(app.Kind, counter)
	if meth == "" {
		ic.r.property(mapi.PidTagMessageClass, "", item.LossApproximated, CodeForwardNotificationHasNoMethod, "RFC 5546 has no method for it")
	} else {
		line(cal, "METHOD", meth)
	}

	blob, _ := m.Binary(mapi.PidLidAppointmentRecur)
	var series *mapi.AppointmentRecurrence
	if len(blob) > 0 {
		var defects []item.Defect
		series, defects = mapi.ParseAppointmentRecurrence(blob, ic.c.blob(&m.Object)...)
		used.add(mapi.PidLidAppointmentRecur)
		ic.r.blobDefects(mapi.PidLidAppointmentRecur, "", defects)
	}

	var startZone, endZone *zone
	if series != nil {
		startZone = ic.zone(m, "", mapi.PidLidAppointmentTimeZoneDefinitionRecur)
		endZone = startZone
	} else {
		startZone = ic.zone(m, "", mapi.PidLidAppointmentTimeZoneDefinitionStartDisplay, mapi.PidLidAppointmentTimeZoneDefinitionRecur)
		endZone = startZone
		if _, ok := m.Binary(mapi.PidLidAppointmentTimeZoneDefinitionEndDisplay); ok {
			endZone = ic.zone(m, "", mapi.PidLidAppointmentTimeZoneDefinitionEndDisplay)
		}
	}
	if startZone != nil {
		used.add(mapi.PidLidAppointmentTimeZoneDefinitionStartDisplay, mapi.PidLidAppointmentTimeZoneDefinitionEndDisplay,
			mapi.PidLidAppointmentTimeZoneDefinitionRecur, mapi.PidLidTimeZoneStruct)
	}
	// wall states an instant in a zone.
	wall := func(t time.Time, z *zone) when {
		if t.IsZero() {
			return when{}
		}
		return when{t: z.local(t), zone: z}
	}

	e := &event{
		summary:             app.Subject,
		location:            app.Location,
		sensitivity:         app.Sensitivity,
		importance:          app.Importance,
		busy:                app.BusyStatus,
		intended:            app.IntendedBusyStatus,
		sequence:            app.Sequence,
		allDay:              app.AllDay,
		created:             time1(m, mapi.PidTagCreationTime),
		modified:            time1(m, mapi.PidTagLastModificationTime),
		reminder:            app.ReminderSet,
		microsoftExtensions: !ic.c.noExtensions,
	}
	e.stamp = stamp(m, app.Start)
	if app.ReminderSet {
		e.reminderMinutes = defaultReminder
		if app.ReminderMinutes != nil {
			e.reminderMinutes = *app.ReminderMinutes
		}
	}
	e.categories, _ = m.Strings(mapi.PidNameKeywords)

	var ok bool
	if e.uid, ok = globalUID(app.CleanGlobalObjectID); !ok {
		if e.uid, ok = globalUID(app.GlobalObjectID); !ok {
			e.uid = madeUID(app.Subject, app.Start, app.End)
			ic.r.property(mapi.PidLidGlobalObjectId, "", item.LossApproximated, CodeUIDSynthesized, "the UID is made from the subject and times")
		}
	}

	description, err := ic.description(m, "", used)
	if err != nil {
		return err
	}
	e.description = description

	recipients, err := m.RecipientTable()
	if err != nil {
		return err
	}
	ic.r.recipients(m, "recipient")
	attendees := limited(&ic.r, app.Attendees, ic.c.limits.MaxRecipients, "PidTagRecipientType", "recipient")
	recipientUsed := keys(recipientKeys...)
	response := app.Kind == mapi.MeetingAccepted || app.Kind == mapi.MeetingTentative || app.Kind == mapi.MeetingDeclined
	switch {
	case response:
		// The sender of a response is the attendee who answers, and the one
		// it is sent to is the organizer (RFC 5546 section 3.2.3).
		for _, a := range attendees {
			if a.Role == mapi.AttendeeRequired {
				organizer := a.Address
				e.organizer = &organizer
				break
			}
		}
		if from := m.From(); len(from) > 0 {
			answer := mapi.ResponseAccepted
			switch app.Kind {
			case mapi.MeetingTentative:
				answer = mapi.ResponseTentative
			case mapi.MeetingDeclined:
				answer = mapi.ResponseDeclined
			}
			e.attendees = []mapi.Attendee{{Address: from[0], Role: mapi.AttendeeRequired, Response: answer}}
			e.sentBy, e.repliedBy = sentBy(m, from[0]), true
			used.add(senderKeys...)
		}
		if len(attendees) > 1 {
			ic.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagRecipientType", Kind: item.LossDropped, Code: CodeAdditionalRecipientsInReply,
				Reason: "a reply names the organizer and the one who answers", Path: "recipient"})
		}
	case app.Meeting || app.MeetingMessage || len(attendees) > 0:
		e.organizer = app.Organizer
		if e.organizer != nil {
			used.add(senderKeys...)
		}
		for _, a := range attendees {
			if a.Organizer {
				if e.organizer == nil {
					organizer := a.Address
					e.organizer = &organizer
				}
				continue
			}
			e.attendees = append(e.attendees, a)
		}
		e.rsvp = flag1(m, mapi.PidTagResponseRequested)
		used.add(mapi.PidTagResponseRequested)
		recipientUsed.add(mapi.PidTagRecipientTrackStatus, mapi.PidTagRecipientFlags)
		if from := m.From(); len(from) > 0 && e.organizer != nil && strings.EqualFold(from[0].Addr, e.organizer.Addr) {
			e.sentBy = sentBy(m, from[0])
		}
	}
	if e.organizer != nil {
		if _, ok := mailto(*e.organizer); !ok {
			ic.r.property(mapi.PidTagSentRepresentingEmailAddress, "", item.LossDropped, CodeOrganizerWithoutSMTPAddress, "a mailto address needs one")
		}
	}
	for _, a := range e.attendees {
		if _, ok := mailto(a.Address); !ok {
			ic.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagEmailAddress", Kind: item.LossDropped, Code: CodeAttendeeWithoutSMTPAddress,
				Reason: "a mailto address needs one", Path: "recipient"})
		}
	}
	for _, r := range limited(&ic.r, recipients, ic.c.limits.MaxRecipients, "PidTagRecipientType", "recipient") {
		ic.r.sweep(&r.Object, "recipient", recipientUsed, keys(mapi.PidTagRecipientFlags), CodeNoICalMapping)
	}

	exceptionObjects := map[*mapi.Message]bool{}
	if series != nil {
		if err := ic.series(cal, m, app, series, e, startZone, exceptionObjects); err != nil {
			return err
		}
	} else {
		start, end := app.Start, app.End
		if counter {
			// A counter proposal states the time it proposes.
			if t := time1(m, mapi.PidLidAppointmentProposedStartWhole); !t.IsZero() {
				start = t
				used.add(mapi.PidLidAppointmentProposedStartWhole)
			}
			if t := time1(m, mapi.PidLidAppointmentProposedEndWhole); !t.IsZero() {
				end = t
				used.add(mapi.PidLidAppointmentProposedEndWhole)
			}
		}
		if start.IsZero() {
			ic.r.property(mapi.PidLidAppointmentStartWhole, "", item.LossDropped, CodeMissingTime, "the item has no start")
		}
		if app.AllDay {
			if startZone != nil {
				ic.r.property(mapi.PidLidAppointmentStartWhole, "", item.LossApproximated, CodeAllDayZoneNotCarried, "an all-day event holds dates alone")
			}
			e.start, e.end = daySpan(startZone.local(start), endZone.local(end))
		} else {
			e.start, e.end = wall(start, startZone), wall(end, endZone)
		}
		if t := time1(m, mapi.PidLidExceptionReplaceTime); !t.IsZero() {
			e.recurrenceID = wall(t, startZone)
			used.add(mapi.PidLidExceptionReplaceTime)
		}
		if startZone != nil && !app.AllDay {
			writeZone(cal, startZone)
			if endZone != nil && endZone.id != startZone.id {
				writeZone(cal, endZone)
			}
		}
		writeEvent(cal, e)
	}

	if err := ic.attachments(m, exceptionObjects); err != nil {
		return err
	}
	ic.r.sweep(&m.Object, "", used, appointmentDerived, CodeNoICalMapping)
	return nil
}

// attachments reports the attachments other than the objects of changed
// instances, which iCalendar does not carry.
func (ic *icalConv) attachments(m *mapi.Message, exceptionObjects map[*mapi.Message]bool) error {
	list, err := m.AttachmentTable()
	if err != nil {
		return err
	}
	list = limited(&ic.r, list, ic.c.limits.MaxAttachments, "PidTagAttachDataBinary", "")
	for i, a := range list {
		if a.HasMessage() {
			if inner, err := a.Message(); err == nil && exceptionObjects[inner] {
				continue
			}
		}
		ic.r.Add(item.Loss{Family: item.FamilyMAPI, Name: "PidTagAttachDataBinary", Kind: item.LossDropped, Code: CodeAttachmentNotCarried,
			Reason: "attachments are not written to iCalendar", Path: "attachment[" + strconv.Itoa(i) + "]"})
	}
	return nil
}
