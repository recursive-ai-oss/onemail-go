package convert

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/olm"
)

// OLMToICalendar converts an appointment, task or note of an Outlook for Mac
// archive to iCalendar: a VEVENT, VTODO or VJOURNAL. A record of another kind
// gives an empty calendar, and the report says so. The report names the
// elements of the record by their XML names; every element stays readable
// through the record itself.
//
// The options are [WithProductID] and [WithLimits].
func OLMToICalendar(it *olm.Item, opts ...Option) (*calendar.Calendar, item.LossReport, error) {
	o := newOLMConv(it, opts)
	out := calendar.New()
	root := out.Document().Root.Components("VCALENDAR")[0]
	_, _ = root.Set("PRODID", cl.EscapeText(cleanLine(o.c.productID)))
	switch it.Kind() {
	case item.KindAppointment:
		o.appointment(root)
	case item.KindTask:
		o.task(root)
	case item.KindJournal, item.KindNote:
		o.note(root)
	default:
		o.lose(it.Element().Name, item.LossDropped, CodeMessageClassNotCarried, "not an appointment, task or note")
		return out, o.r.Report(), nil
	}
	o.unmapped()
	return out, o.r.Report(), nil
}

// OLMToVCard converts a contact of an Outlook for Mac archive to a vCard 3.0,
// or a contact group to a vCard 4.0 with KIND:group. A record of another kind
// gives a file with no card, and the report says so.
//
// The option is [WithLimits].
func OLMToVCard(it *olm.Item, opts ...Option) (*contact.File, item.LossReport, error) {
	o := newOLMConv(it, opts)
	out := contact.New()
	var err error
	switch it.Kind() {
	case item.KindContact:
		err = o.contact(out)
	case item.KindDistributionList:
		err = o.group(out)
	default:
		o.lose(it.Element().Name, item.LossDropped, CodeMessageClassNotCarried, "not a contact or group")
		return out, o.r.Report(), nil
	}
	if err != nil {
		return nil, nil, err
	}
	o.unmapped()
	return out, o.r.Report(), nil
}

type olmConv struct {
	c  *config
	r  reporter
	it *olm.Item
	e  *olm.Element
}

func newOLMConv(it *olm.Item, opts []Option) *olmConv {
	return &olmConv{c: newConfig(opts), it: it, e: it.Element()}
}

func (o *olmConv) lose(name string, kind item.LossKind, code item.Code, reason string) {
	o.r.Add(item.Loss{Family: item.Family(olm.Family), Name: name, Kind: kind, Code: code, Reason: reason})
}

func (o *olmConv) unmapped() {
	for _, e := range o.it.Unmapped() {
		o.lose(e.Name, item.LossDropped, CodeUnmapped, "has no iCalendar or vCard form")
	}
}

func (o *olmConv) text(name string) string { return strings.TrimSpace(o.e.ChildText(name)) }

// wall reads a date of a record, which states no zone.
func (o *olmConv) wall(name string) time.Time {
	s := o.text(name)
	if len(s) > 19 {
		s = s[:19]
	}
	t, err := time.Parse("2006-01-02T15:04:05", s)
	if err != nil {
		if s != "" {
			o.lose(name, item.LossDropped, CodeValueOutOfRange, "not a date and time")
		}
		return time.Time{}
	}
	return t
}

func htmlLine(c *cl.Component, html string) {
	if html = cleanText(html); html != "" {
		line(c, "X-ALT-DESC", cl.EscapeText(html), "FMTTYPE", "text/html")
	}
}

// zone copies the time zones of the record's iCalendar data into the calendar,
// and returns the name of the first.
func (o *olmConv) zone(root *cl.Component) string {
	data := o.e.ChildText("OPFCalendarEventGetStartTimeZoneICSData")
	if strings.TrimSpace(data) == "" {
		return ""
	}
	parsed, err := calendar.Parse([]byte(data))
	if err != nil {
		o.lose("OPFCalendarEventGetStartTimeZoneICSData", item.LossDropped, CodeDamagedStructure, "not iCalendar data")
		return ""
	}
	for _, cal := range parsed.Document().Root.Components("VCALENDAR") {
		for _, z := range cal.Components("VTIMEZONE") {
			id := z.Property("TZID")
			if id == nil {
				continue
			}
			copyComponent(root, z, 0)
			return id.Value()
		}
	}
	o.lose("OPFCalendarEventGetStartTimeZoneICSData", item.LossDropped, CodeDamagedStructure, "the data defines no zone")
	return ""
}

// copyComponent appends a copy of from, with its observances.
func copyComponent(to, from *cl.Component, depth int) {
	c := child(to, from.Name())
	for _, it := range from.Nodes() {
		switch x := it.(type) {
		case *cl.Property:
			if x.Kind() != cl.LineProperty {
				continue
			}
			p, err := cl.NewProperty(x.Name(), x.Value())
			if err != nil {
				continue
			}
			for _, q := range x.Params() {
				_ = p.AddParam(q)
			}
			_ = c.AddProperty(p)
		case *cl.Component:
			if depth < 2 {
				copyComponent(c, x, depth+1)
			}
		}
	}
}

// rule returns the RRULE of a record, its UNTIL in the form DTSTART has.
func (o *olmConv) rule(element string, date bool, zoned bool) string {
	r, ok := o.it.Recurrence()
	if !ok {
		return ""
	}
	rule, ok := r.RRule()
	if !ok {
		o.lose(element, item.LossDropped, CodeRecurrenceKind, "the pattern has no iCalendar rule")
		return ""
	}
	if strings.HasPrefix(r.Pattern, "Relative") {
		o.lose(element, item.LossApproximated, CodeRelativeRecurrence, "the position of the day is read from its name")
	}
	if i := strings.Index(rule, "UNTIL="); i >= 0 {
		start := i + len("UNTIL=")
		end := start + len(icalUTC)
		if end <= len(rule) {
			switch {
			case date:
				rule = rule[:start+len(icalDate)] + rule[end:]
			case !zoned:
				rule = rule[:end-1] + rule[end:]
			}
		}
	}
	return rule
}

func (o *olmConv) categories(c *cl.Component) { categoryLine(c, o.it.Categories()) }

func (o *olmConv) appointment(root *cl.Component) {
	allDay := o.number("OPFCalendarEventGetIsAllDayEvent") != 0
	start, end := o.wall("OPFCalendarEventCopyStartTime"), o.wall("OPFCalendarEventCopyEndTime")
	tzid := ""
	if !allDay {
		tzid = o.zone(root)
		if tzid == "" && !start.IsZero() {
			o.lose("OPFCalendarEventCopyStartTime", item.LossApproximated, CodeFloatingTime, "the record has no zone")
		}
		if a, b := o.text("OPFCalendarEventCopyStartTimeZone"), o.text("OPFCalendarEventCopyEndTimeZone"); b != "" && a != b {
			o.lose("OPFCalendarEventCopyEndTimeZone", item.LossDropped, CodeEndZoneIgnored, "the end is read in the zone of the start")
		}
	}

	v := child(root, "VEVENT")
	uid := cleanLine(o.text("OPFCalendarEventCopyUUID"))
	summary := o.e.ChildText("OPFCalendarEventCopySummary")
	if uid == "" {
		uid = madeUID(summary, start, end)
		o.lose("OPFCalendarEventCopyUUID", item.LossApproximated, CodeUIDSynthesized, "the UID is made from the subject and times")
	}
	line(v, "UID", cl.EscapeText(uid))
	stamp := start
	if stamp.IsZero() {
		stamp = time.Unix(0, 0).UTC()
	}
	utcLine(v, "DTSTAMP", stamp)
	write := func(name string, t time.Time) {
		if t.IsZero() {
			return
		}
		if tzid != "" {
			line(v, name, t.Format(icalLocal), "TZID", tzid)
		} else {
			line(v, name, t.Format(icalLocal))
		}
	}
	switch {
	case start.IsZero():
		o.lose("OPFCalendarEventCopyStartTime", item.LossDropped, CodeMissingTime, "the record has no start")
	case allDay:
		if end.IsZero() {
			end = start
		}
		first, last := daySpan(start, end)
		timeLine(v, "DTSTART", first)
		timeLine(v, "DTEND", last)
		if !end.Equal(last.t) {
			o.lose("OPFCalendarEventCopyEndTime", item.LossApproximated, CodeAllDayEnd, "the end is the day after the last")
		}
	default:
		write("DTSTART", start)
		write("DTEND", end)
	}
	if rule := o.rule("OPFCalendarEventCopyRecurrence", allDay, tzid != ""); rule != "" {
		line(v, "RRULE", rule)
	}
	text(v, "SUMMARY", summary)
	text(v, "LOCATION", o.e.ChildText("OPFCalendarEventCopyLocation"))
	text(v, "DESCRIPTION", o.e.ChildText("OPFCalendarEventCopyDescriptionPlain"))
	htmlLine(v, o.e.ChildText("OPFCalendarEventCopyDescription"))
	if o.number("OPFCalendarEventGetIsPrivate") != 0 {
		line(v, "CLASS", "PRIVATE")
	}
	if organizer := o.text("OPFCalendarEventCopyOrganizer"); organizer != "" {
		if addr, ok := mailto(item.Address{Addr: organizer}); ok {
			line(v, "ORGANIZER", addr)
		} else {
			o.lose("OPFCalendarEventCopyOrganizer", item.LossDropped, CodeOrganizerWithoutSMTPAddress, "a mailto address needs one")
		}
	}
	attendees := limited(&o.r, o.it.To(), o.c.limits.MaxRecipients, "OPFCalendarEventCopyAttendeeList", "")
	for _, a := range attendees {
		addr, ok := mailto(a)
		if !ok {
			o.lose("OPFCalendarEventCopyAttendeeList", item.LossDropped, CodeAttendeeWithoutSMTPAddress, "a mailto address needs one")
			continue
		}
		line(v, "ATTENDEE", addr, "CN", cleanLine(a.Name))
	}
	if len(attendees) > 0 {
		o.lose("OPFCalendarEventCopyAttendeeList", item.LossApproximated, CodeAttendeeStatus, "status, type and response of attendees are not mapped")
	}
	o.categories(v)
	if o.number("OPFCalendarEventGetHasReminder") != 0 {
		seconds := o.number("OPFCalendarEventCopyReminderDelta")
		displayAlarm(v, minutesDuration(-int64(seconds/60)), "RELATED", "START")
	}
}

// number reads an element that holds a number, as archives write them: "900"
// or "9E2".
func (o *olmConv) number(name string) int {
	f, err := strconv.ParseFloat(o.text(name), 64)
	if err != nil || !(f > -1e12 && f < 1e12) {
		return 0
	}
	return int(f)
}

func (o *olmConv) task(root *cl.Component) {
	start, due := o.wall("OPFTaskCopyStartDateTime"), o.wall("OPFTaskCopyDueDateTime")
	done := o.wall("OPFTaskCopyCompletedDateTime")
	name := o.e.ChildText("OPFTaskCopyName")
	v := child(root, "VTODO")
	line(v, "UID", madeUID(name, start, due))
	stamp := time.Unix(0, 0).UTC()
	for _, t := range []time.Time{done, due, start} {
		if !t.IsZero() {
			stamp = t
		}
	}
	utcLine(v, "DTSTAMP", stamp)
	utcLine(v, "DTSTART", start)
	utcLine(v, "DUE", due)
	if rule := o.rule("OPFTaskCopyRecurrence", false, true); rule != "" {
		line(v, "RRULE", rule)
	}
	text(v, "SUMMARY", name)
	text(v, "DESCRIPTION", o.e.ChildText("OPFTaskCopyNotePlain"))
	htmlLine(v, o.e.ChildText("OPFTaskCopyNote"))
	o.categories(v)
	if !done.IsZero() {
		utcLine(v, "COMPLETED", done)
		line(v, "STATUS", "COMPLETED")
	}
	if at := o.wall("OPFTaskCopyReminderTime"); !at.IsZero() {
		displayAlarm(v, at.Format(icalUTC), "VALUE", "DATE-TIME")
	}
}

func (o *olmConv) note(root *cl.Component) {
	created := o.wall("OPFNoteCopyCreationDate")
	title := o.e.ChildText("OPFNoteCopyTitle")
	v := child(root, "VJOURNAL")
	line(v, "UID", madeUID(title, created, created))
	stamp := created
	if stamp.IsZero() {
		stamp = time.Unix(0, 0).UTC()
	}
	utcLine(v, "DTSTAMP", stamp)
	utcLine(v, "DTSTART", created)
	text(v, "SUMMARY", title)
	htmlLine(v, o.e.ChildText("OPFNoteCopyText"))
}

func (o *olmConv) contact(f *contact.File) error {
	card, err := f.Add(contact.Version30)
	if err != nil {
		return err
	}
	c := card.Component
	get := func(name string) string { return o.e.ChildText("OPFContactCopy" + name) }
	name, _ := o.it.Subject()
	line(c, "FN", cl.EscapeText(cleanLine(name)))
	line(c, "N", structured(get("LastName"), get("FirstName"), get("MiddleName"), get("Title"), get("SetNameSuffix")))
	text(c, "NICKNAME", get("NickName"))
	if company, department := get("BusinessCompany"), get("BusinessDepartment"); department != "" {
		line(c, "ORG", structured(company, department))
	} else if company != "" {
		line(c, "ORG", structured(company))
	}
	text(c, "TITLE", get("BusinessTitle"))
	for _, p := range []struct{ element, types string }{
		{"BusinessPhone", "work"}, {"BusinessPhone2", "work"}, {"HomePhone", "home"}, {"HomePhone2", "home"},
		{"HomeFax", "fax,home"}, {"BusinessFax", "fax,work"}, {"CellPhone", "cell"}, {"Pager", "pager"},
		{"OtherPhone", "voice"}, {"AssistantPhone", "assistant"},
	} {
		if number := cleanLine(get(p.element)); number != "" {
			typedLine(c, "TEL", cl.EscapeText(number), strings.Split(p.types, ",")...)
		}
	}
	for _, a := range limited(&o.r, o.it.EmailAddresses(), o.c.limits.MaxRecipients, "OPFContactCopyEmailAddressList", "") {
		var kinds []string
		if a.Type != "" {
			kinds = append(kinds, string(a.Type))
		}
		if a.Default {
			kinds = append(kinds, "pref")
		}
		typedLine(c, "EMAIL", cl.EscapeText(cleanLine(a.Address)), kinds...)
	}
	for _, a := range []struct{ prefix, street, kind string }{
		{"Home", "HomeStreetAddress", "home"}, {"Business", "BusinessStreetAddress", "work"}, {"Other", "OtherStreetAddress", "postal"},
	} {
		parts := []string{"", "", get(a.street), get(a.prefix + "City"), get(a.prefix + "State"), get(a.prefix + "Zip"), get(a.prefix + "Country")}
		if strings.Join(parts, "") != "" {
			typedLine(c, "ADR", structured(parts...), a.kind)
		}
	}
	if page := cleanLine(get("BusinessHomePage")); page != "" {
		typedLine(c, "URL", page, "work")
	}
	if page := cleanLine(get("HomeWebPage")); page != "" {
		typedLine(c, "URL", page, "home")
	}
	for _, d := range []struct{ element, name string }{{"Birthday", "BDAY"}, {"Anniversary", "X-ANNIVERSARY"}} {
		if t := o.wall("OPFContactCopy" + d.element); !t.IsZero() {
			line(c, d.name, t.Format("2006-01-02"))
			o.lose("OPFContactCopy"+d.element, item.LossApproximated, CodeDateOnlyZone, "the day is read in UTC")
		}
	}
	text(c, "X-SPOUSE", get("SpousesName"))
	note := get("NotesPlain")
	if note == "" {
		note = get("Notes")
	} else if get("Notes") != "" {
		o.lose("OPFContactCopyNotes", item.LossDropped, CodeUnmapped, "the plain text is the NOTE")
	}
	text(c, "NOTE", note)
	o.categories(c)
	if t := o.wall("OPFContactCopyModDate"); !t.IsZero() {
		line(c, "REV", t.Format("2006-01-02T15:04:05Z"))
	}
	return nil
}

// typedLine writes a line with TYPE values.
func typedLine(c *cl.Component, name, value string, types ...string) {
	p, err := cl.NewProperty(name, value)
	if err != nil {
		return
	}
	if types = slices.DeleteFunc(types, empty); len(types) > 0 {
		_ = p.AddParam(cl.Param{Name: "TYPE", Values: types})
	}
	_ = c.AddProperty(p)
}

func (o *olmConv) group(f *contact.File) error {
	card, err := f.Add(contact.Version40)
	if err != nil {
		return err
	}
	c := card.Component
	line(c, "KIND", "group")
	name, _ := o.it.Subject()
	line(c, "FN", cl.EscapeText(cleanLine(name)))
	members := o.e.Child("OPFGroupCopyMemberList").ChildrenNamed("emailAddress")
	for _, e := range limited(&o.r, members, o.c.limits.MaxRecipients, "OPFGroupCopyMemberList", "") {
		address, _ := e.Attr("OPFContactEmailAddressAddress")
		addr, ok := mailto(item.Address{Addr: address})
		if !ok {
			o.lose("OPFGroupCopyMemberList", item.LossDropped, CodeMemberNotCarried, "a member without a mail address")
			continue
		}
		if n, _ := e.Attr("OPFContactEmailAddressName"); n != "" && n != address {
			o.lose("OPFGroupCopyMemberList", item.LossApproximated, CodeMemberName, "a member is its address alone")
		}
		line(c, "MEMBER", addr)
	}
	o.categories(c)
	if t := o.wall("OPFGroupCopyModDate"); !t.IsZero() {
		line(c, "REV", t.Format("2006-01-02T15:04:05Z"))
	}
	return nil
}
