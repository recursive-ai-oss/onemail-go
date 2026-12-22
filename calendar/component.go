package calendar

import (
	"strconv"
	"strings"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
)

// Component is the typed view of one component: a VCALENDAR, VEVENT, VTODO,
// VJOURNAL, VFREEBUSY, VALARM, VTIMEZONE or any other. The embedded
// contentline.Component gives its lines.
//
// Text accessors return the unescaped text of the first property of the name,
// or ""; [Component.TextOf] also says whether there is one.
type Component struct {
	*cl.Component
	cal *Calendar
}

// Calendar returns the calendar the component was read from, whose VTIMEZONEs
// its times refer to.
func (c *Component) Calendar() *Calendar {
	if c.cal == nil {
		// A Component made by hand has no file zones.
		c.cal = &Calendar{doc: cl.New()}
	}
	return c.cal
}

// Children returns the direct child components.
func (c *Component) Children() []*Component { return c.Calendar().wrapAll(c.Components("")) }

// Alarms returns the VALARM components.
func (c *Component) Alarms() []*Component { return c.Calendar().wrapAll(c.Components("VALARM")) }

// TextOf returns the unescaped text of the first property of this name.
func (c *Component) TextOf(name string) (string, bool) {
	p := c.Property(name)
	if p == nil {
		return "", false
	}
	return p.Text(), true
}

func (c *Component) text(name string) string {
	s, _ := c.TextOf(name)
	return s
}

// UID returns the identifier shared by a component and its overrides.
func (c *Component) UID() string { return c.text("UID") }

// Summary returns the SUMMARY text.
func (c *Component) Summary() string { return c.text("SUMMARY") }

// Description returns the DESCRIPTION text.
func (c *Component) Description() string { return c.text("DESCRIPTION") }

// Location returns the LOCATION text.
func (c *Component) Location() string { return c.text("LOCATION") }

// Status returns the STATUS, such as "CONFIRMED", as written.
func (c *Component) Status() string { return c.text("STATUS") }

// Class returns the CLASS as written.
func (c *Component) Class() string { return c.text("CLASS") }

// Transparency returns TRANSP as written.
func (c *Component) Transparency() string { return c.text("TRANSP") }

// URL returns the URL property.
func (c *Component) URL() string { return c.text("URL") }

// ProductID returns PRODID.
func (c *Component) ProductID() string { return c.text("PRODID") }

// Version returns VERSION.
func (c *Component) Version() string { return c.text("VERSION") }

// Scale returns CALSCALE.
func (c *Component) Scale() string { return c.text("CALSCALE") }

// CalendarName returns NAME (RFC 7986), or else X-WR-CALNAME.
func (c *Component) CalendarName() string {
	if s, ok := c.TextOf("NAME"); ok {
		return s
	}
	return c.text("X-WR-CALNAME")
}

// Color returns COLOR (RFC 7986).
func (c *Component) Color() string { return c.text("COLOR") }

// TimeZoneID returns the TZID property of a VTIMEZONE.
func (c *Component) TimeZoneID() string { return c.text("TZID") }

// Action returns a VALARM's ACTION as written.
func (c *Component) Action() string { return c.text("ACTION") }

// MethodText returns METHOD as written.
func (c *Component) MethodText() string { return c.text("METHOD") }

// Method returns METHOD when it is one of RFC 5546's, or "".
func (c *Component) Method() Method { return ParseMethod(c.MethodText()) }

// Categories returns the values of every CATEGORIES property.
func (c *Component) Categories() []string {
	var out []string
	for _, p := range c.Properties("CATEGORIES") {
		for _, v := range cl.SplitEscaped(p.Decoded(), ',') {
			if v != "" {
				out = append(out, cl.UnescapeText(v))
			}
		}
	}
	return out
}

func (c *Component) number(name string) (int, bool) {
	p := c.Property(name)
	if p == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(p.Value()), 10, 32)
	return int(n), err == nil
}

// Priority returns PRIORITY.
func (c *Component) Priority() (int, bool) { return c.number("PRIORITY") }

// Sequence returns the revision number, SEQUENCE.
func (c *Component) Sequence() (int, bool) { return c.number("SEQUENCE") }

// PercentComplete returns PERCENT-COMPLETE.
func (c *Component) PercentComplete() (int, bool) { return c.number("PERCENT-COMPLETE") }

// Repeat returns a VALARM's REPEAT.
func (c *Component) Repeat() (int, bool) { return c.number("REPEAT") }

// Geo returns GEO as latitude and longitude.
func (c *Component) Geo() (lat, lon float64, ok bool) {
	p := c.Property("GEO")
	if p == nil {
		return 0, 0, false
	}
	a, b, ok := strings.Cut(p.Value(), ";")
	if !ok {
		return 0, 0, false
	}
	lat, ok1 := coordinate(a, 90)
	lon, ok2 := coordinate(b, 180)
	return lat, lon, ok1 && ok2
}

func coordinate(s string, limit float64) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil && v >= -limit && v <= limit
}

// TimeOf reads the first property of this name as a date or date-time, with
// its TZID. It returns the zero Time when there is none or it is unreadable.
func (c *Component) TimeOf(name string) cl.Time {
	p := c.Property(name)
	if p == nil {
		return cl.Time{}
	}
	tzid, _ := p.Param("TZID")
	t, _ := cl.ParseTime(p.Value(), tzid)
	return t
}

// Start returns DTSTART.
func (c *Component) Start() cl.Time { return c.TimeOf("DTSTART") }

// End returns DTEND.
func (c *Component) End() cl.Time { return c.TimeOf("DTEND") }

// Due returns a VTODO's DUE.
func (c *Component) Due() cl.Time { return c.TimeOf("DUE") }

// Completed returns COMPLETED.
func (c *Component) Completed() cl.Time { return c.TimeOf("COMPLETED") }

// Created returns CREATED.
func (c *Component) Created() cl.Time { return c.TimeOf("CREATED") }

// LastModified returns LAST-MODIFIED.
func (c *Component) LastModified() cl.Time { return c.TimeOf("LAST-MODIFIED") }

// Stamp returns DTSTAMP.
func (c *Component) Stamp() cl.Time { return c.TimeOf("DTSTAMP") }

// RecurrenceID returns the instance an override replaces.
func (c *Component) RecurrenceID() cl.Time { return c.TimeOf("RECURRENCE-ID") }

// Duration returns DURATION.
func (c *Component) Duration() (cl.Duration, bool) {
	p := c.Property("DURATION")
	if p == nil {
		return cl.Duration{}, false
	}
	return cl.ParseDuration(p.Value())
}

func (c *Component) offset(name string) (cl.UTCOffset, bool) {
	p := c.Property(name)
	if p == nil {
		return cl.UTCOffset{}, false
	}
	return cl.ParseUTCOffset(p.Value())
}

// OffsetFrom returns TZOFFSETFROM.
func (c *Component) OffsetFrom() (cl.UTCOffset, bool) { return c.offset("TZOFFSETFROM") }

// OffsetTo returns TZOFFSETTO.
func (c *Component) OffsetTo() (cl.UTCOffset, bool) { return c.offset("TZOFFSETTO") }

func (c *Component) rules(name string) []cl.Rule {
	var out []cl.Rule
	tzid := c.Start().TZID
	for _, p := range c.Properties(name) {
		if r, ok := cl.ParseRule(p.Value(), tzid); ok {
			out = append(out, r)
		}
	}
	return out
}

// Rules returns the readable RRULEs. A local UNTIL takes the zone of DTSTART.
func (c *Component) Rules() []cl.Rule { return c.rules("RRULE") }

// ExceptionRules returns the readable EXRULEs (RFC 2445).
func (c *Component) ExceptionRules() []cl.Rule { return c.rules("EXRULE") }

func (c *Component) timeList(name string) (times []cl.Time, periods []cl.Period) {
	for _, p := range c.Properties(name) {
		tzid, _ := p.Param("TZID")
		kind, _ := p.Param("VALUE")
		for _, v := range strings.Split(p.Value(), ",") {
			if strings.EqualFold(kind, "PERIOD") || strings.Contains(v, "/") {
				if x, ok := cl.ParsePeriod(v, tzid); ok {
					periods = append(periods, x)
				}
			} else if t, ok := cl.ParseTime(v, tzid); ok {
				times = append(times, t)
			}
		}
	}
	return times, periods
}

// ExceptionDates returns the EXDATE values.
func (c *Component) ExceptionDates() []cl.Time {
	t, _ := c.timeList("EXDATE")
	return t
}

// Dates returns the RDATE values that are dates or date-times.
func (c *Component) Dates() []cl.Time {
	t, _ := c.timeList("RDATE")
	return t
}

// Periods returns the RDATE values that are periods.
func (c *Component) Periods() []cl.Period {
	_, p := c.timeList("RDATE")
	return p
}

// Trigger is when an alarm goes off.
type Trigger struct {
	// Offset counts from the start, or the end when RelatedToEnd is set. It
	// is used when Absolute is zero.
	Offset       cl.Duration
	Absolute     cl.Time
	RelatedToEnd bool
}

// Trigger returns a VALARM's TRIGGER.
func (c *Component) Trigger() (Trigger, bool) {
	p := c.Property("TRIGGER")
	if p == nil {
		return Trigger{}, false
	}
	related, _ := p.Param("RELATED")
	t := Trigger{RelatedToEnd: strings.EqualFold(related, "END")}
	if d, ok := cl.ParseDuration(p.Value()); ok {
		t.Offset = d
		return t, true
	}
	var ok bool
	t.Absolute, ok = cl.ParseTime(p.Value(), "")
	return t, ok && t.Absolute.Kind != cl.TimeDate
}

// Attendee is a calendar user: an ORGANIZER or ATTENDEE.
type Attendee struct {
	// Address is the calendar address as written, usually a mailto URI.
	Address string
	// Email is Address without a leading "mailto:".
	Email string
	// CommonName is the CN parameter.
	CommonName string
	// Role, Status and UserType are ROLE, PARTSTAT and CUTYPE as written.
	Role, Status, UserType string
	// SentBy is the SENT-BY address, as written.
	SentBy string
	// RSVP counts only when HasRSVP is set.
	RSVP, HasRSVP bool
	// Property is the line, for other parameters.
	Property *cl.Property
}

func email(address string) string {
	if len(address) >= 7 && strings.EqualFold(address[:7], "mailto:") {
		return address[7:]
	}
	return address
}

func attendee(p *cl.Property) Attendee {
	param := func(n string) string {
		s, _ := p.Param(n)
		return s
	}
	a := Attendee{
		Address: p.Value(), Email: email(p.Value()), CommonName: param("CN"), Role: param("ROLE"),
		Status: param("PARTSTAT"), UserType: param("CUTYPE"), SentBy: param("SENT-BY"), Property: p,
	}
	if v := param("RSVP"); strings.EqualFold(v, "TRUE") || strings.EqualFold(v, "FALSE") {
		a.RSVP, a.HasRSVP = strings.EqualFold(v, "TRUE"), true
	}
	return a
}

// Organizer returns the ORGANIZER.
func (c *Component) Organizer() (Attendee, bool) {
	p := c.Property("ORGANIZER")
	if p == nil {
		return Attendee{}, false
	}
	return attendee(p), true
}

// Attendees returns the ATTENDEEs in order.
func (c *Component) Attendees() []Attendee {
	var out []Attendee
	for _, p := range c.Properties("ATTENDEE") {
		out = append(out, attendee(p))
	}
	return out
}

// Busy is the periods of one FREEBUSY property.
type Busy struct {
	// Type is FBTYPE, "BUSY" when not stated.
	Type    string
	Periods []cl.Period
}

// Busy returns a VFREEBUSY's FREEBUSY periods.
func (c *Component) Busy() []Busy {
	var out []Busy
	for _, p := range c.Properties("FREEBUSY") {
		b := Busy{Type: "BUSY"}
		if v, ok := p.Param("FBTYPE"); ok {
			b.Type = ascii.UpperASCII(v)
		}
		for _, v := range strings.Split(p.Value(), ",") {
			if x, ok := cl.ParsePeriod(v, ""); ok {
				b.Periods = append(b.Periods, x)
			}
		}
		out = append(out, b)
	}
	return out
}

// SetText sets a text property, escaping the value. An existing property keeps
// its parameters, except that a charset or transfer encoding is removed.
func (c *Component) SetText(name, value string) error {
	p, err := c.Set(name, cl.EscapeText(value))
	if err != nil {
		return err
	}
	p.RemoveParam("CHARSET")
	p.RemoveParam("ENCODING")
	return nil
}

// SetTime sets a date or date-time property with the VALUE and TZID
// parameters its form needs. Setting DTEND removes DURATION.
func (c *Component) SetTime(name string, t cl.Time) error {
	if t.IsZero() {
		return cl.ErrInvalid
	}
	p, err := c.Set(name, t.String())
	if err != nil {
		return err
	}
	p.RemoveParam("VALUE")
	p.RemoveParam("TZID")
	if t.Kind == cl.TimeDate {
		err = p.SetParam("VALUE", "DATE")
	} else if t.Kind == cl.TimeZoned {
		err = p.SetParam("TZID", t.TZID)
	}
	if strings.EqualFold(name, "DTEND") {
		c.RemoveProperties("DURATION")
	}
	return err
}

// SetDuration sets DURATION, removing DTEND and DUE, which exclude it.
func (c *Component) SetDuration(d cl.Duration) error {
	if _, err := c.Set("DURATION", d.String()); err != nil {
		return err
	}
	for _, n := range []string{"DTEND", "DUE"} {
		c.RemoveProperties(n)
	}
	return nil
}
