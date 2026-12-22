package olm

// Typed readings of the parts of a record the shared view has no place for.

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// EmailAddressType is the slot a contact's e-mail address is filed in. The
// meaning of the numbers is not documented; these follow the sample archives.
type EmailAddressType string

// The slots.
const (
	EmailWork  EmailAddressType = "work"
	EmailHome  EmailAddressType = "home"
	EmailOther EmailAddressType = "other"
)

// EmailAddress is one of a contact's e-mail addresses.
type EmailAddress struct {
	Address string
	// Type is "" when the record states no slot.
	Type    EmailAddressType
	Default bool
}

// EmailAddresses returns the e-mail addresses of a contact, from its address
// list, or from its default address when it has no list.
func (it *Item) EmailAddresses() []EmailAddress {
	list := it.record.Child("OPFContactCopyEmailAddressList")
	if list == nil {
		list = it.record.Child("OPFContactCopyDefaultEmailAddress")
	}
	var out []EmailAddress
	for _, e := range list.ChildrenNamed("contactEmailAddress") {
		a := EmailAddress{}
		a.Address, _ = e.Attr("OPFContactEmailAddressAddress")
		if a.Address == "" {
			continue
		}
		if s, ok := e.Attr("OPFContactEmailAddressType"); ok {
			if n, ok := number(s); ok {
				switch n {
				case 0:
					a.Type = EmailWork
				case 1:
					a.Type = EmailHome
				default:
					a.Type = EmailOther
				}
			}
		}
		if s, ok := e.Attr("OPFContactEmailAddressIsDefault"); ok {
			n, _ := number(s)
			a.Default = n != 0
		}
		out = append(out, a)
	}
	return out
}

// Recurrence is the recurrence of an appointment or task, as the record states
// it.
type Recurrence struct {
	// Pattern is the kind of pattern without its prefix: "Daily", "Weekly",
	// "AbsoluteMonthly", "RelativeMonthly", "AbsoluteYearly",
	// "RelativeYearly", or whatever else the record says.
	Pattern string
	// Interval is the number of days, weeks, months or years between
	// repeats, 0 when not stated.
	Interval int
	// Days are the chosen days of the week, Monday first.
	Days []time.Weekday
	// DayOfMonth, Month and Week are 0 when not stated; Week 5 means the
	// last one.
	DayOfMonth, Month, Week int
	// Start and End are the dates of the series; either may be absent.
	Start, End *item.Date
	// Count is the number of occurrences, 0 when not stated.
	Count int
	// Numbered says the series ends after Count occurrences, HasEnd that it
	// ends at End, and NoEnd that it does not end.
	Numbered, HasEnd, NoEnd bool
}

var recurrenceElements = map[string]string{
	"appointment": "OPFCalendarEventCopyRecurrence", "task": "OPFTaskCopyRecurrence",
}

var weekOrder = []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday,
	time.Saturday, time.Sunday}

var dayElements = map[string][]time.Weekday{
	"monday": {time.Monday}, "tuesday": {time.Tuesday}, "wednesday": {time.Wednesday},
	"thursday": {time.Thursday}, "friday": {time.Friday}, "saturday": {time.Saturday}, "sunday": {time.Sunday},
	"weekdays": weekOrder[:5], "weekenddays": weekOrder[5:], "allDays": weekOrder,
}

// Recurrence returns the recurrence of an appointment or task. ok is false when
// it has none.
func (it *Item) Recurrence() (r Recurrence, ok bool) {
	rec := it.record.Child(recurrenceElements[it.record.Name])
	pattern := rec.Child("OPFRecurrencePattern")
	if pattern == nil {
		return Recurrence{}, false
	}
	num := func(e *Element, name string) int {
		n, _ := number(e.ChildText(name))
		return n
	}
	date := func(name string) *item.Date {
		if d, ok := parseDate(strings.TrimSpace(rec.ChildText(name))); ok && d.Time.Year() < noDate {
			return &d
		}
		return nil
	}
	r = Recurrence{
		Pattern:    strings.TrimPrefix(pattern.ChildText("OPFRecurrencePatternType"), "OPFRecurrencePattern"),
		Interval:   num(pattern, "OPFRecurrencePatternInterval"),
		DayOfMonth: num(pattern, "OPFRecurrencePatternDayOfMonth"),
		Month:      num(pattern, "OPFRecurrencePatternMonth"),
		Week:       num(pattern, "OPFRecurrencePatternWeek"),
		Start:      date("OPFRecurrenceCopyStartDate"),
		End:        date("OPFRecurrenceCopyEndDate"),
		Count:      num(rec, "OPFRecurrenceGetOccurenceCount"),
		Numbered:   num(rec, "OPFRecurrenceIsNumbered") != 0,
		HasEnd:     num(rec, "OPFRecurrenceHasEndDate") != 0,
		NoEnd:      num(rec, "OPFRecurrenceIsNoEnd") != 0,
	}
	var chosen [7]bool
	if days := pattern.Child("OPFRecurrencePatternDaysOfWeek"); days != nil {
		for _, d := range days.Children {
			if n, _ := number(d.Text); n != 0 {
				for _, w := range dayElements[d.Name] {
					chosen[w] = true
				}
			}
		}
	}
	for _, w := range weekOrder {
		if chosen[w] {
			r.Days = append(r.Days, w)
		}
	}
	return r, true
}

// RRule returns the recurrence as the value of an iCalendar RRULE (RFC 5545
// section 3.3.10). A numbered series gets COUNT, else one with an end date gets
// UNTIL, taken as UTC. ok is false for a pattern with no equivalent.
func (r Recurrence) RRule() (rule string, ok bool) {
	freq, ok := map[string]string{
		"Daily": "DAILY", "Weekly": "WEEKLY", "AbsoluteMonthly": "MONTHLY", "RelativeMonthly": "MONTHLY",
		"AbsoluteYearly": "YEARLY", "RelativeYearly": "YEARLY",
	}[r.Pattern]
	if !ok {
		return "", false
	}
	parts := []string{"FREQ=" + freq}
	add := func(name string, n int) {
		if n != 0 {
			parts = append(parts, name+"="+strconv.Itoa(n))
		}
	}
	if r.Interval > 1 {
		add("INTERVAL", r.Interval)
	}
	switch {
	case r.Numbered && r.Count > 0:
		add("COUNT", r.Count)
	case r.HasEnd && !r.NoEnd && r.End != nil:
		parts = append(parts, "UNTIL="+r.End.Time.UTC().Format("20060102T150405Z"))
	}
	relative := strings.HasPrefix(r.Pattern, "Relative")
	if strings.HasSuffix(r.Pattern, "Yearly") && r.Month >= 1 && r.Month <= 12 {
		add("BYMONTH", r.Month)
	}
	if r.Pattern == "Weekly" || relative {
		var days []string
		for _, d := range r.Days {
			days = append(days, strings.ToUpper(d.String()[:2]))
		}
		if len(days) > 0 {
			parts = append(parts, "BYDAY="+strings.Join(days, ","))
		}
	}
	switch {
	case relative && r.Week >= 1 && r.Week <= 5:
		if r.Week == 5 {
			add("BYSETPOS", -1)
		} else {
			add("BYSETPOS", r.Week)
		}
	case strings.HasPrefix(r.Pattern, "Absolute") && r.DayOfMonth >= 1 && r.DayOfMonth <= 31:
		add("BYMONTHDAY", r.DayOfMonth)
	}
	return strings.Join(parts, ";"), true
}

// read holds the elements of each kind of record that the shared view or the
// accessors of Item have a place for, or that have an iCalendar or vCard form.
var read = map[string][]string{
	"email": words("OPFMessageCopy:Subject FromAddresses ToAddresses CCAddresses BCCAddresses ReplyToAddresses " +
		"SenderAddress SentTime ReceivedTime MessageID InReplyTo References ThreadIndex ThreadTopic Body HTMLBody " +
		"AttachmentList CategoryList Source OPFMessageGet:HasHTML"),
	"appointment": words("OPFCalendarEventCopy:UUID Summary Location DescriptionPlain Description StartTime EndTime " +
		"StartTimeZone EndTimeZone Recurrence ReminderDelta Organizer AttendeeList CategoryList AttachmentList " +
		"OPFCalendarEventGet:StartTimeZoneICSData IsAllDayEvent HasReminder IsPrivate OPFCalendarEvent:IsRecurring"),
	"task": words("OPFTaskCopy:Name Note NotePlain StartDateTime DueDateTime CompletedDateTime ReminderTime " +
		"Recurrence CategoryList"),
	"note": words("OPFNoteCopy:Title CreationDate Text"),
	"contact": words("OPFContactCopy:DisplayName FirstName MiddleName LastName Title SetNameSuffix NickName " +
		"BusinessCompany BusinessDepartment BusinessTitle BusinessPhone BusinessPhone2 HomePhone HomePhone2 " +
		"HomeFax BusinessFax CellPhone Pager OtherPhone AssistantPhone EmailAddressList EmailAddressList1 " +
		"EmailAddressList2 DefaultEmailAddress HomeStreetAddress HomeCity HomeState HomeZip HomeCountry " +
		"BusinessStreetAddress BusinessCity BusinessState BusinessZip BusinessCountry OtherStreetAddress " +
		"OtherCity OtherState OtherZip OtherCountry BusinessHomePage HomeWebPage Birthday Anniversary " +
		"SpousesName Notes NotesPlain CategoryList ModDate"),
	"group": words("OPFGroupCopy:DisplayName MemberList CategoryList ModDate"),
}

// words expands a list in which "prefix:name" sets the prefix of the names that
// follow.
func words(list string) []string {
	var out []string
	prefix := ""
	for _, w := range strings.Fields(list) {
		if p, name, ok := strings.Cut(w, ":"); ok {
			prefix, w = p, name
		}
		out = append(out, prefix+w)
	}
	return out
}

// Unmapped returns the top-level elements of the record that have no place in
// the shared view, in [Item.EmailAddresses] or [Item.Recurrence], or in the
// iCalendar or vCard form of the record.
func (it *Item) Unmapped() []*Element {
	var out []*Element
	for _, c := range it.record.Children {
		if !slices.Contains(read[it.record.Name], c.Name) {
			out = append(out, c)
		}
	}
	return out
}
