package convert

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// uidDomain ends the UIDs this package makes.
const uidDomain = "@onemail"

// madeUID makes a UID from what identifies an item that states none.
func madeUID(subject string, start, end time.Time) string {
	h := sha256.Sum256(fmt.Appendf(nil, "%q %d %d", subject, start.Unix(), end.Unix()))
	return fmt.Sprintf("%x", h[:16]) + uidDomain
}

// series writes a recurring appointment: the series, then each changed instance.
func (ic *icalConv) series(cal *cl.Component, m *mapi.Message, app *mapi.Appointment, series *mapi.AppointmentRecurrence, e *event, z *zone, objects map[*mapi.Message]bool) error {
	pattern := &series.Pattern
	startOffset := time.Duration(series.StartTimeOffset) * time.Minute
	length := time.Duration(int64(series.EndTimeOffset)-int64(series.StartTimeOffset)) * time.Minute

	rule, defects, ok := pattern.RRule(startOffset)
	for _, d := range defects {
		switch d.Code {
		case mapi.DefectAmbiguousShortMonth:
			ic.r.property(mapi.PidLidAppointmentRecur, "", item.LossApproximated, CodeAmbiguousShortMonth, "RFC 5545 skips a month too short for the day")
		case mapi.DefectAmbiguousFirstInstance:
			ic.r.property(mapi.PidLidAppointmentRecur, "", item.LossApproximated, CodeAmbiguousFirstInstance, "the series starts on the first day of its pattern")
		}
	}
	first, found := time.Time{}, false
	if ok {
		first, found = pattern.FirstDay()
	}
	if !ok || !found {
		ic.r.property(mapi.PidLidAppointmentRecur, "", item.LossDropped, CodeUnsupportedCalendar, "the pattern has no iCalendar rule; one event is written")
		e.start, e.end = when{t: z.local(app.Start), zone: z}, when{t: z.local(app.End), zone: z}
		if app.Start.IsZero() {
			e.start = when{}
		}
		if app.End.IsZero() {
			e.end = when{}
		}
		if z != nil {
			writeZone(cal, z)
		}
		writeEvent(cal, e)
		return nil
	}

	// at states a wall clock time of the series.
	at := func(t time.Time) when { return when{t: t, zone: z, date: app.AllDay} }
	if z == nil && !app.AllDay {
		// With no zone the pattern's times are UTC.
		at = func(t time.Time) when { return when{t: t} }
	}
	span := func(start, end time.Time) (when, when) {
		if app.AllDay {
			return daySpan(start, end)
		}
		return at(start), at(end)
	}

	// UNTIL has the form of DTSTART, and is in UTC when that names a zone
	// (RFC 5545 section 3.3.10).
	parts := strings.Split(rule, ";")
	for i, p := range parts {
		value, is := strings.CutPrefix(p, "UNTIL=")
		if !is {
			continue
		}
		until, err := time.Parse(icalLocal, value)
		switch {
		case err != nil:
		case app.AllDay:
			parts[i] = "UNTIL=" + until.Format(icalDate)
		default:
			parts[i] = "UNTIL=" + z.utc(until).Format(icalUTC)
		}
	}

	master := *e
	master.rule = strings.Join(parts, ";")
	master.start, master.end = span(first.Add(startOffset), first.Add(startOffset+length))

	changed := map[mapi.Minutes]bool{}
	for _, x := range series.Exceptions {
		changed[x.OriginalStart/1440] = true
	}
	for _, d := range pattern.DeletedDates {
		if !changed[d/1440] {
			master.exceptionDates = append(master.exceptionDates, at(d.Time().Add(startOffset)))
		}
	}
	if z != nil && !app.AllDay {
		writeZone(cal, z)
	}
	writeEvent(cal, &master)

	messages := map[time.Time]*mapi.Message{}
	for _, x := range app.Exceptions {
		if x.Message != nil {
			messages[x.OriginalStart] = x.Message
		}
	}
	// Each changed instance states again what it takes from the series, so
	// that a small item cannot make an enormous calendar.
	repeated := len(e.summary) + len(e.location) + len(e.description) + 1
	for _, s := range e.categories {
		repeated += len(s)
	}
	for _, a := range e.attendees {
		repeated += len(a.Name) + len(a.Addr) + 100
	}
	budget := ic.c.limits.MaxRepeatedBytes
	indexes := exceptionIndexes(m)
	for i := range series.Exceptions {
		x := &series.Exceptions[i]
		o := *e
		if repeated <= budget {
			budget -= repeated
		} else {
			o.summary, o.location, o.description, o.categories, o.attendees = "", "", "", nil, nil
			ic.r.property(mapi.PidLidAppointmentRecur, "", item.LossApproximated, CodeLimitExceeded, "later changed instances do not repeat the series")
		}
		o.recurrenceID = at(x.OriginalStart.Time())
		o.start, o.end = span(x.Start.Time(), x.End.Time())
		if x.Overrides&mapi.OverrideSubject != 0 {
			o.summary = x.Subject
		}
		if x.Overrides&mapi.OverrideLocation != 0 {
			o.location = x.Location
		}
		if x.Overrides&mapi.OverrideBusyStatus != 0 {
			busy := mapi.BusyStatus(int32(x.BusyStatus))
			o.busy = &busy
		}
		if x.Overrides&mapi.OverrideReminderSet != 0 {
			o.reminder = x.ReminderSet
			if o.reminderMinutes == 0 {
				o.reminderMinutes = defaultReminder
			}
		}
		if x.Overrides&mapi.OverrideReminderDelta != 0 {
			o.reminderMinutes = int32(x.ReminderDelta)
		}
		if x.Overrides&mapi.OverrideSubType != 0 {
			o.allDay = x.SubType != 0
		}
		if inner := messages[x.OriginalStart.Time()]; inner != nil {
			objects[inner] = true
			if err := ic.exception(inner, x, &o, indexes[inner]); err != nil {
				return err
			}
		}
		writeEvent(cal, &o)
	}
	return nil
}

// exceptionIndexes returns where each embedded message of m is attached.
func exceptionIndexes(m *mapi.Message) map[*mapi.Message]int {
	list, _ := m.AttachmentTable()
	out := make(map[*mapi.Message]int)
	for i, a := range list {
		if a.HasMessage() {
			if inner, err := a.Message(); err == nil && inner != nil {
				out[inner] = i
			}
		}
	}
	return out
}

// exception takes the body of a changed instance from its object and reports
// what else the object holds.
func (ic *icalConv) exception(inner *mapi.Message, x *mapi.Exception, o *event, index int) error {
	path := "attachment[" + strconv.Itoa(index) + "]/message"
	used := keys(mapi.PidTagMessageClass, mapi.PidTagSubject, mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject,
		mapi.PidLidAppointmentStartWhole, mapi.PidLidAppointmentEndWhole, mapi.PidLidExceptionReplaceTime)
	if x.Overrides&mapi.OverrideLocation != 0 {
		used.add(mapi.PidLidLocation)
	}
	if x.Overrides&mapi.OverrideBusyStatus != 0 {
		used.add(mapi.PidLidBusyStatus)
	}
	description, err := ic.description(inner, path, used)
	if err != nil {
		return err
	}
	if description != "" {
		o.description = description
	}
	ic.r.sweep(&inner.Object, path, used, appointmentDerived, CodeNoICalMapping)
	return nil
}

// taskDerived are properties that follow from those a VTODO carries.
var taskDerived = keys(
	mapi.PidLidCommonStart, mapi.PidLidCommonEnd, mapi.PidLidTaskFRecurring, mapi.PidLidReminderSignalTime,
	mapi.PidLidSideEffects, mapi.PidTagConversationTopic, mapi.PidTagNativeBody, mapi.PidTagRtfInSync,
	mapi.PidTagInternetCodepage,
)

// task writes a VTODO (MS-OXCICAL section 2.1.3.1.1 and MS-OXOTASK).
func (ic *icalConv) task(cal *cl.Component, m *mapi.Message, task *mapi.Task) error {
	used := ic.used
	used.add(mapi.PidTagMessageClass, mapi.PidTagSubject, mapi.PidTagSubjectPrefix, mapi.PidTagNormalizedSubject,
		mapi.PidLidTaskStatus, mapi.PidLidPercentComplete, mapi.PidLidTaskComplete, mapi.PidLidTaskStartDate,
		mapi.PidLidTaskDueDate, mapi.PidLidTaskDateCompleted, mapi.PidTagSensitivity, mapi.PidTagImportance,
		mapi.PidNameKeywords, mapi.PidTagCreationTime, mapi.PidTagLastModificationTime, mapi.PidLidReminderSet,
		mapi.PidLidTaskGlobalId)
	description, err := ic.description(m, "", used)
	if err != nil {
		return err
	}

	var uid string
	if id, ok := m.Binary(mapi.PidLidTaskGlobalId); ok && len(id) == 16 {
		uid = fmt.Sprintf("%x", id) + uidDomain
	} else {
		uid = madeUID(task.Subject, task.StartDate, task.DueDate)
		ic.r.property(mapi.PidLidTaskGlobalId, "", item.LossApproximated, CodeUIDSynthesized, "the UID is made from the subject and dates")
	}

	v := child(cal, "VTODO")
	line(v, "UID", uid)
	utcLine(v, "DTSTAMP", stamp(m, task.StartDate))
	timeLine(v, "DTSTART", when{t: task.StartDate, date: true})
	timeLine(v, "DUE", when{t: task.DueDate, date: true})

	if task.Recurrence != nil {
		blob, _ := m.Binary(mapi.PidLidTaskRecurrence)
		pattern, defects := mapi.ParseRecurrencePattern(blob, ic.c.blob(&m.Object)...)
		ic.r.blobDefects(mapi.PidLidTaskRecurrence, "", defects)
		used.add(mapi.PidLidTaskRecurrence)
		rule, ok := "", false
		if pattern != nil && !task.StartDate.IsZero() {
			rule, _, ok = pattern.RRule(0)
		}
		if ok {
			// DTSTART is a date, and so is UNTIL.
			if i := strings.Index(rule, "UNTIL="); i >= 0 {
				end := i + len("UNTIL=") + len(icalDate)
				rule = rule[:end] + strings.TrimPrefix(rule[end:], "T000000")
			}
			line(v, "RRULE", rule)
		} else {
			ic.r.property(mapi.PidLidTaskRecurrence, "", item.LossDropped, CodeRecurrenceNotCarried, "the recurrence has no iCalendar form")
		}
	}

	text(v, "SUMMARY", task.Subject)
	text(v, "DESCRIPTION", description)
	classPriority(v, task.Sensitivity, task.Importance)

	status := mapi.TaskNotStarted
	if task.Status != nil {
		status = *task.Status
	}
	if task.Complete {
		status = mapi.TaskComplete
	}
	switch status {
	case mapi.TaskNotStarted:
		line(v, "STATUS", "NEEDS-ACTION")
	case mapi.TaskComplete:
		line(v, "STATUS", "COMPLETED")
	default:
		line(v, "STATUS", "IN-PROCESS")
		if status != mapi.TaskInProgress {
			ic.r.property(mapi.PidLidTaskStatus, "", item.LossApproximated, CodeTaskStatusWeakened, "iCalendar has no such status")
		}
	}
	if p := task.PercentComplete; p != nil && *p >= 0 && *p <= 1 {
		line(v, "PERCENT-COMPLETE", strconv.Itoa(int(math.Round(*p*100))))
	}
	// COMPLETED is a date and time in UTC (RFC 5545 section 3.8.2.1).
	utcLine(v, "COMPLETED", task.DateCompleted)
	utcLine(v, "CREATED", time1(m, mapi.PidTagCreationTime))
	utcLine(v, "LAST-MODIFIED", time1(m, mapi.PidTagLastModificationTime))
	categories, _ := m.Strings(mapi.PidNameKeywords)
	categoryLine(v, categories)
	if task.ReminderSet && !task.ReminderTime.IsZero() && task.ReminderTime.Year() <= 9999 {
		displayAlarm(v, task.ReminderTime.UTC().Format(icalUTC), "VALUE", "DATE-TIME")
		used.add(mapi.PidLidReminderTime)
	}

	recipients, err := m.RecipientTable()
	if err != nil {
		return err
	}
	ic.r.recipients(m, "recipient")
	for _, r := range limited(&ic.r, recipients, ic.c.limits.MaxRecipients, "PidTagRecipientType", "recipient") {
		ic.r.sweep(&r.Object, "recipient", keys(), keys(), CodeNoICalMapping)
	}
	if err := ic.attachments(m, map[*mapi.Message]bool{}); err != nil {
		return err
	}
	ic.r.sweep(&m.Object, "", used, taskDerived, CodeNoICalMapping)
	return nil
}
