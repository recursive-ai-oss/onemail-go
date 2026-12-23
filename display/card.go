package display

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onemail/calendar"
	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of calendar cards.
const Family item.Family = "display"

// The defects of a card.
const (
	DefectZoneUnresolved        item.Code = "unresolved-zone"
	DefectDisplayZoneUnresolved item.Code = "display-zone-unresolved"
	DefectURLRejected           item.Code = "url-rejected"
	DefectFieldTruncated        item.Code = "field-truncated"
	DefectDescriptionTruncated  item.Code = "description-truncated"
	DefectAttendeesTruncated    item.Code = "attendees-truncated"
	DefectAttachmentsTruncated  item.Code = "attachments-truncated"
	DefectEventsTruncated       item.Code = "events-truncated"
	DefectRuleNotDescribed      item.Code = "recurrence-not-described"
	DefectExpansionLimited      item.Code = "expansion-limited"
)

// Card is what a mail reader shows above an invitation. Its text fields come
// from the sender and are not escaped; [Card.HTML] escapes them. Control
// characters, direction overrides and invisible characters are replaced; in
// addresses and links they are percent-encoded.
type Card struct {
	// Method is the iTIP method as written, in upper case, or "".
	Method calendar.Method
	// Action says what the message does, such as "Invitation" or
	// "Ann accepted".
	Action string
	// Status is "Cancelled", "Tentative" or "".
	Status string
	// Summary is the title, "(no title)" when there is none.
	Summary string
	UID     string
	// When is the time in words, "" without a start. With [WithCardTimeZone] it is
	// in that zone, and OriginalTime is the time as the organizer wrote it.
	When, OriginalTime string
	Location           string
	// Organizer is "Name (address)", or whichever of the two there is.
	Organizer   string
	Description string
	// Recurrence is a sentence, "" for a single event. Described reports that
	// it says exactly what the rule does.
	Recurrence string
	Described  bool
	// Occurrences are the next times of a recurring event in words, and Next
	// the same as data.
	Occurrences []string
	Next        []calendar.Occurrence
	Attendees   []CardAttendee
	// AttendeeCount counts all attendees, listed or not.
	AttendeeCount int
	Links         []CardLink
	// Attachments are file names, or the URLs of linked files.
	Attachments []string
	Defects     []item.Defect

	// The names inside Organizer and Action, which the HTML isolates.
	organizerName, organizerAddress, actor string
}

// CardAttendee is one attendee of a card.
type CardAttendee struct {
	// Address is cut as in a header block when it is longer than the field
	// limit: the local part and the domain each in the middle.
	Name, Address string
	// Role is "required", "optional", "chair" or "for information".
	Role string
	// Response is "accepted", "declined", "tentative", "delegated" or
	// "no reply yet".
	Response string
	// Kind is "room", "resource" or "group", and "" for a person.
	Kind string
}

// CardLink is a meeting or event URL: http, https or mailto only.
type CardLink struct {
	Label, URL string
}

type cardOptions struct {
	zone           string
	after          time.Time
	next           int
	maxDescription int
	maxAttendees   int
	maxField       int
	maxCards       int
	calendarOf     func(item.Item) (*calendar.Calendar, error)
	// budget and zones are shared by every card of one call.
	budget *calendar.ExpandBudget
	zones  map[*calendar.Calendar]*calendar.Zones
}

// cardInstances bounds the instances one call looks at for all its cards
// together; each card has its own bound besides.
const cardInstances = 1_000_000

// sharing gives opts one budget and one set of resolved zones for all the cards
// made with them.
func sharing(opts []CardOption) []CardOption {
	b := calendar.NewExpandBudget(cardInstances)
	zones := map[*calendar.Calendar]*calendar.Zones{}
	return append(slices.Clip(opts), func(o *cardOptions) {
		if o.budget == nil {
			o.budget, o.zones = b, zones
		}
	})
}

// CardOption sets how cards are made.
type CardOption func(*cardOptions)

// WithCardTimeZone shows times in the zone of this name: a VTIMEZONE of the
// calendar, a Windows zone name or an IANA name. By default times are shown in
// the event's own zone. Floating times and dates are never converted.
func WithCardTimeZone(name string) CardOption { return func(o *cardOptions) { o.zone = name } }

// WithCardAfter lists the occurrences that start at or after t. The cards never
// read the clock, so a caller who wants upcoming ones passes the time. By
// default the list starts with the series.
func WithCardAfter(t time.Time) CardOption { return func(o *cardOptions) { o.after = t } }

// WithCardOccurrences sets how many occurrences of a recurring event are listed:
// 5 by default, at most 50, none for 0.
func WithCardOccurrences(n int) CardOption {
	return func(o *cardOptions) { o.next = max(0, min(n, 50)) }
}

// WithCardMaxDescription sets the longest description in characters (default
// 1,000, always at most 30 lines).
func WithCardMaxDescription(n int) CardOption { return func(o *cardOptions) { o.maxDescription = n } }

// WithCardMaxAttendees sets how many attendees are listed (default 50).
func WithCardMaxAttendees(n int) CardOption { return func(o *cardOptions) { o.maxAttendees = n } }

// WithCardMaxField sets the longest one-line field in characters (default 200).
func WithCardMaxField(n int) CardOption { return func(o *cardOptions) { o.maxField = n } }

// WithCardCalendar tells [Cards] how to get the calendar of an item that holds
// none itself, such as an Outlook appointment. of returns nil for an item that
// is not a calendar item. convert.CalendarOf is such a function:
//
//	cards, err := display.Cards(appointment, display.WithCardCalendar(convert.CalendarOf))
//
// It is not asked about MIME messages or calendar components.
func WithCardCalendar(of func(item.Item) (*calendar.Calendar, error)) CardOption {
	return func(o *cardOptions) { o.calendarOf = of }
}

// WithCardMaxCards sets how many cards one calendar gives (default 20).
func WithCardMaxCards(n int) CardOption { return func(o *cardOptions) { o.maxCards = n } }

func newCardOptions(opts []CardOption) cardOptions {
	o := cardOptions{next: 5, maxDescription: 1000, maxAttendees: 50, maxField: 200, maxCards: 20}
	for _, f := range opts {
		f(&o)
	}
	// A value of zero or less keeps the default, except for occurrences.
	for _, p := range []struct {
		v   *int
		def int
	}{{&o.maxDescription, 1000}, {&o.maxAttendees, 50}, {&o.maxField, 200}, {&o.maxCards, 20}} {
		if *p.v <= 0 {
			*p.v = p.def
		}
	}
	return o
}

// Cards returns the calendar cards of an item: those of the calendar parts of
// a MIME message, or of a calendar component. Other items, Outlook ones
// included, give none unless [WithCardCalendar] says how to read them. The errors
// are those of reading the item.
//
// All the cards of one call share a bound on the work of finding their next
// times. A card that could not list what it should, or whose time zone could
// not be followed, has [DefectExpansionLimited].
func Cards(it item.Item, opts ...CardOption) ([]Card, error) {
	switch x := it.(type) {
	case *calendar.Component:
		return ComponentCards(x, opts...), nil
	case *eml.Message:
		opts = sharing(opts)
		parts, err := calendar.MessageParts(x)
		if err != nil {
			return nil, err
		}
		o := newCardOptions(opts)
		var cards []Card
		// An alternative and an attachment often hold the same calendar.
		seen := map[string]bool{}
		for _, p := range parts[:min(len(parts), o.maxCards)] {
			if len(cards) == o.maxCards {
				break
			}
			c, err := p.Calendar()
			if err != nil {
				continue // past a limit of the parser: no card
			}
			for _, card := range CalendarCards(c, opts...) {
				key := card.UID + "\x00" + card.When + "\x00" + string(card.Method)
				if (card.UID == "" || !seen[key]) && len(cards) < o.maxCards {
					seen[key] = true
					cards = append(cards, card)
				}
			}
		}
		return cards, nil
	}
	if of := newCardOptions(opts).calendarOf; of != nil {
		c, err := of(it)
		if c == nil || err != nil {
			return nil, err
		}
		return CalendarCards(c, opts...), nil
	}
	return nil, nil
}

// CalendarCards returns one card for each event or to-do series in the
// calendar's VCALENDAR objects: components that share a UID, a series and its
// changed occurrences, give one.
func CalendarCards(c *calendar.Calendar, opts ...CardOption) []Card {
	var members []*calendar.Component
	for _, v := range c.Calendars() {
		members = append(members, v.Children()...)
	}
	return cards(members, newCardOptions(sharing(opts)))
}

// ComponentCards returns the cards of a VCALENDAR, or the card of one event or
// to-do.
func ComponentCards(c *calendar.Component, opts ...CardOption) []Card {
	members := []*calendar.Component{c}
	if c.Is("VCALENDAR") {
		members = c.Children()
	}
	return cards(members, newCardOptions(sharing(opts)))
}

func cards(members []*calendar.Component, o cardOptions) []Card {
	type key struct{ name, uid string }
	type series struct {
		master  *calendar.Component
		changed []*calendar.Component
	}
	var list []*series
	index := map[key]*series{}
	for _, m := range members {
		if !m.Is("VEVENT") && !m.Is("VTODO") {
			continue
		}
		k := key{asciiLower(m.Name()), m.UID()}
		s := index[k]
		if s == nil || k.uid == "" {
			s = &series{}
			index[k] = s
			list = append(list, s)
		}
		switch {
		case m.Property("RECURRENCE-ID") != nil:
			s.changed = append(s.changed, m)
		case s.master == nil:
			s.master = m
		}
	}
	var out []Card
	for _, s := range list {
		if len(out) == o.maxCards {
			out[0].defect(DefectEventsTruncated)
			break
		}
		m, changed := s.master, len(s.changed)
		if m == nil {
			m, changed = s.changed[0], 0
		}
		out = append(out, makeCard(m, changed, &o))
	}
	return out
}

func (c *Card) defect(code item.Code) {
	for _, d := range c.Defects {
		if d.Code == code {
			return
		}
	}
	c.Defects = append(c.Defects, item.Defect{Family: Family, Code: code, Offset: -1})
}

// field makes a one-line value safe and no longer than allowed.
func (c *Card) field(s string, o *cardOptions) string {
	// Only as much as can be kept is looked at.
	if len(s) > o.maxField*4+4 {
		s = s[:o.maxField*4+4]
	}
	s = strings.TrimSpace(visibleLine(s))
	if utf8.RuneCountInString(s) > o.maxField {
		c.defect(DefectFieldTruncated)
		s = clip(s, o.maxField)
	}
	return s
}

// address is field for a mail address, where replacing a character would be
// taken for part of the address, and where a cut leaves the domain to be
// seen.
func (c *Card) address(s string, o *cardOptions) string {
	// Both ends of a huge one are enough, and keep the work small.
	if len(s) > 2*maxAddressEnd {
		s = s[:maxAddressEnd] + s[len(s)-maxAddressEnd:]
	}
	s = shownAddress(s)
	if utf8.RuneCountInString(s) > o.maxField {
		c.defect(DefectFieldTruncated)
		s = clipAddress(s, o.maxField)
	}
	return s
}

// maxAddressEnd is how much of each end of a very long address is read.
const maxAddressEnd = 32 << 10

func (c *Card) description(s string, o *cardOptions) string {
	cut := false
	var out []string
	room := o.maxDescription
	for l := range lines(s) {
		if len(out) == 30 || room <= 0 {
			cut = true
			break
		}
		if len(l) > room*4+4 {
			l, cut = l[:room*4+4], true
		}
		l = strings.TrimRight(visibleLine(l), " ")
		if n := utf8.RuneCountInString(l); n > room {
			l, cut = strings.TrimSuffix(clip(l, room), "…"), true
			room = 0
		} else {
			room -= n + 1
		}
		out = append(out, l)
	}
	text := strings.TrimRight(strings.Join(out, "\n"), "\n ")
	if cut {
		c.defect(DefectDescriptionTruncated)
		text += "…"
	}
	return text
}

func makeCard(m *calendar.Component, changed int, o *cardOptions) Card {
	var c Card
	if v := calendarOf(m); v != nil {
		c.Method = calendar.Method(strings.ToUpper(c.field(v.MethodText(), o)))
	}
	c.UID = c.field(m.UID(), o)
	c.Summary = c.field(m.Summary(), o)
	if c.Summary == "" {
		c.Summary = "(no title)"
	}
	c.Location = c.field(m.Location(), o)
	c.Description = c.description(m.Description(), o)

	cancelled := c.Method == calendar.Cancel
	switch status := asciiLower(m.Status()); {
	case cancelled || status == "cancelled":
		c.Status, cancelled = "Cancelled", true
	case status == "tentative":
		c.Status = "Tentative"
	}

	attendees := m.Attendees()
	c.AttendeeCount = len(attendees)
	for _, a := range attendees {
		if len(c.Attendees) == o.maxAttendees {
			c.defect(DefectAttendeesTruncated)
			break
		}
		c.Attendees = append(c.Attendees, c.attendee(a, o))
	}
	if a, ok := m.Organizer(); ok {
		name, addr := c.field(a.CommonName, o), c.address(a.Email, o)
		c.organizerName, c.organizerAddress = name, addr
		c.Organizer = person(name, addr)
	}
	c.Action = c.action(m, attendees, cancelled, o)
	c.times(m, changed, o)
	c.links(m, o)
	c.attachments(m, o)
	return c
}

// calendarOf returns the VCALENDAR that holds the component, or nil.
func calendarOf(m *calendar.Component) *calendar.Component {
	all := m.Calendar().Calendars()
	if len(all) == 1 {
		return all[0]
	}
	for _, v := range all {
		for _, x := range v.Children() {
			if x.Component == m.Component {
				return v
			}
		}
	}
	return nil
}

func (c *Card) attendee(a calendar.Attendee, o *cardOptions) CardAttendee {
	out := CardAttendee{Name: c.field(a.CommonName, o), Address: c.address(a.Email, o), Role: "required", Response: "no reply yet"}
	switch asciiLower(a.Role) {
	case "opt-participant":
		out.Role = "optional"
	case "chair":
		out.Role = "chair"
	case "non-participant":
		out.Role = "for information"
	}
	switch asciiLower(a.Status) {
	case "accepted", "declined", "tentative", "delegated", "completed":
		out.Response = asciiLower(a.Status)
	case "in-process":
		out.Response = "in progress"
	}
	switch k := asciiLower(a.UserType); k {
	case "room", "resource", "group":
		out.Kind = k
	}
	return out
}

func (c *Card) action(m *calendar.Component, attendees []calendar.Attendee, cancelled bool, o *cardOptions) string {
	switch c.Method {
	case calendar.Request:
		if n, ok := m.Sequence(); ok && n > 0 {
			return "Updated invitation"
		}
		return "Invitation"
	case calendar.Cancel:
		return "Cancelled"
	case calendar.Reply:
		for _, a := range attendees {
			var verb string
			switch asciiLower(a.Status) {
			case "accepted":
				verb = "accepted"
			case "declined":
				verb = "declined"
			case "tentative":
				verb = "tentatively accepted"
			default:
				continue
			}
			who := c.field(a.CommonName, o)
			if who == "" {
				who = c.address(a.Email, o)
			}
			c.actor = who
			return who + " " + verb
		}
		return "Reply"
	case calendar.Counter:
		return "Counter-proposal"
	case calendar.DeclineCounter:
		return "Counter-proposal declined"
	case calendar.Add:
		return "Added to series"
	case calendar.Refresh:
		return "Latest version requested"
	case calendar.Publish, "":
		if cancelled {
			return "Cancelled"
		}
		return "Event"
	}
	return "Calendar item"
}

// zoned is a time of the event, placed in a zone.
type zoned struct {
	wall     time.Time // the wall clock shown
	instant  time.Time // zero for dates, floating times and unknown zones
	label    string    // the zone's name, "" for none
	zoneID   string
	offset   time.Duration
	dateOnly bool
}

func (c *Card) place(t cl.Time, zones *calendar.Zones) zoned {
	z := zoned{wall: t.Wall, dateOnly: t.Kind == cl.TimeDate}
	switch t.Kind {
	case cl.TimeUTC:
		z.instant, z.label, z.zoneID = t.Wall, "UTC", "UTC"
	case cl.TimeZoned:
		z.label = t.TZID
		if len(z.label) > 100 {
			z.label = z.label[:100]
		}
		z.label = strings.ToValidUTF8(visibleLine(z.label), "")
		if zone, ok := zones.Resolve(t.TZID); ok {
			z.instant, _ = zone.UTC(t.Wall)
			z.offset, z.zoneID = zone.Offset(z.instant), zone.ID
		} else {
			c.defect(DefectZoneUnresolved)
		}
	}
	return z
}

// in converts a time to the zone asked for.
func (z zoned) in(zone *calendar.Zone, name string) zoned {
	if zone == nil || z.instant.IsZero() {
		return z
	}
	return zoned{wall: zone.Local(z.instant), instant: z.instant, label: name, zoneID: zone.ID, offset: zone.Offset(z.instant)}
}

const (
	dateForm = "Mon, 2 Jan 2006"
	timeForm = "15:04"
)

func (z zoned) suffix() string {
	switch {
	case z.label == "":
		return ""
	case z.instant.IsZero() || z.label == "UTC":
		return " (" + z.label + ")"
	}
	sign, off := "+", z.offset
	if off < 0 {
		sign, off = "-", -off
	}
	two := func(n int) string { return string([]byte{byte('0' + n/10%10), byte('0' + n%10)}) }
	return " (" + z.label + ", UTC" + sign + two(int(off/time.Hour)) + ":" + two(int(off/time.Minute)%60) + ")"
}

func describeWhen(start, end zoned, hasEnd bool) string {
	if start.dateOnly {
		s := "All day, " + start.wall.Format(dateForm)
		// The end of a date range is exclusive (RFC 5545 section 3.6.1).
		if last := end.wall.AddDate(0, 0, -1); hasEnd && last.After(start.wall) {
			s += " to " + last.Format(dateForm)
		}
		return s
	}
	s := start.wall.Format(dateForm + " " + timeForm)
	if hasEnd && !end.wall.Equal(start.wall) {
		if end.wall.Format(dateForm) == start.wall.Format(dateForm) {
			s += "–" + end.wall.Format(timeForm)
		} else {
			s += " to " + end.wall.Format(dateForm+" "+timeForm)
		}
	}
	return s + start.suffix()
}

// endOf returns DTEND, DUE, or the start moved by DURATION.
func endOf(m *calendar.Component, start cl.Time) cl.Time {
	if t := m.End(); t.Kind != 0 {
		return t
	}
	if t := m.Due(); t.Kind != 0 {
		return t
	}
	if d, ok := m.Duration(); ok && start.Kind != 0 {
		sign := 1
		if d.Negative {
			sign = -1
		}
		start.Wall = start.Wall.AddDate(0, 0, sign*d.Nominal()).Add(d.Exact())
		return start
	}
	return cl.Time{}
}

func (c *Card) times(m *calendar.Component, changed int, o *cardOptions) {
	zones := o.zones[m.Calendar()]
	if zones == nil {
		zones = m.Calendar().Zones(calendar.WithExpandBudget(o.budget))
		o.zones[m.Calendar()] = zones
	}
	// A zone that could not be followed makes a time, and so the card, doubtful.
	defer func() {
		for _, d := range zones.Defects() {
			if d.Code == calendar.DefectIterationLimit {
				c.defect(DefectExpansionLimited)
			}
		}
	}()
	var display *calendar.Zone
	name := c.field(o.zone, o)
	if o.zone != "" {
		var ok bool
		if display, ok = zones.Resolve(o.zone); !ok {
			c.defect(DefectDisplayZoneUnresolved)
		}
	}
	start := m.Start()
	end := endOf(m, start)
	if start.Kind == 0 {
		// A to-do with only a due time.
		start, end = m.Due(), cl.Time{}
	}
	if start.Kind == 0 {
		return
	}
	s := c.place(start, zones)
	var e zoned
	if end.Kind != 0 {
		e = c.place(end, zones)
	}
	shown := s.in(display, name)
	c.When = describeWhen(shown, e.in(display, name), end.Kind != 0)
	if shown.zoneID != s.zoneID {
		c.OriginalTime = describeWhen(s, e, end.Kind != 0)
	}

	sentence, described := describeSeries(m)
	if sentence == "" {
		return
	}
	c.Recurrence, c.Described = sentence, described
	if !described {
		c.defect(DefectRuleNotDescribed)
	}
	var except []string
	for _, t := range m.ExceptionDates() {
		if len(except) == 5 {
			except = append(except, "others")
			break
		}
		except = append(except, t.Wall.Format("2 Jan 2006"))
	}
	if len(except) > 0 {
		c.Recurrence += "; except " + joinWords(except)
	}
	if changed > 0 {
		c.Recurrence += "; " + strconv.Itoa(changed) + " changed"
	}
	if o.next == 0 {
		return
	}
	opts := []calendar.Option{calendar.WithExpandLimits(calendar.ExpandLimits{
		MaxIterationsWithoutHit: 100_000, MaxInstancesScanned: 200_000}),
		calendar.WithExpandBudget(o.budget)}
	if !o.after.IsZero() {
		opts = append(opts, calendar.Between(o.after, time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)), calendar.StartingIn())
	}
	x := m.Expand(opts...)
	for occ := range x.All() {
		c.Next = append(c.Next, occ)
		os := c.place(occ.Start, zones).in(display, name)
		var oe zoned
		if occ.End.Kind != 0 {
			oe = c.place(occ.End, zones).in(display, name)
		}
		c.Occurrences = append(c.Occurrences, describeWhen(os, oe, occ.End.Kind != 0))
		if len(c.Next) == o.next {
			break
		}
	}
	for _, d := range x.Defects() {
		switch d.Code {
		case calendar.DefectScanLimit, calendar.DefectIterationLimit, calendar.DefectOccurrenceLimit:
			c.defect(DefectExpansionLimited)
		}
	}
}

var linkProperties = []struct{ name, label string }{
	{"CONFERENCE", "Join"},
	{"URL", "Link"},
	{"X-MS-OLK-NETSHOWURL", "Join"},
	{"X-MICROSOFT-ONLINEMEETINGCONFLINK", "Join"},
	{"X-MICROSOFT-SKYPETEAMSMEETINGURL", "Join"},
	{"X-GOOGLE-CONFERENCE", "Join"},
}

const maxCardLinks, maxCardAttachments = 5, 10

func (c *Card) links(m *calendar.Component, o *cardOptions) {
	seen := map[string]bool{}
	for _, lp := range linkProperties {
		for _, p := range m.Properties(lp.name) {
			if len(c.Links) == maxCardLinks {
				return
			}
			raw := p.Value()
			u, form := classify(raw)
			if form != urlRemote && !(form == urlMail && schemeOf(u) == "mailto") || utf8.RuneCountInString(u) > o.maxField ||
				schemeOf(strings.TrimSpace(raw)) == "" {
				c.defect(DefectURLRejected)
				continue
			}
			u = showURL(urlEscaper.Replace(u))
			if seen[u] {
				continue
			}
			seen[u] = true
			label := lp.label
			if v, ok := p.Param("LABEL"); ok && lp.name == "CONFERENCE" {
				label = c.field(v, o)
			}
			c.Links = append(c.Links, CardLink{label, u})
		}
	}
}

var urlEscaper = strings.NewReplacer(" ", "%20", `"`, "%22", "<", "%3C", ">", "%3E")

func (c *Card) attachments(m *calendar.Component, o *cardOptions) {
	for _, p := range m.Properties("ATTACH") {
		if len(c.Attachments) == maxCardAttachments {
			c.defect(DefectAttachmentsTruncated)
			return
		}
		kind, _ := p.Param("VALUE")
		name := p.Value()
		if p.Encoding() != "" || asciiLower(kind) == "binary" {
			name = "(unnamed)"
			for _, param := range []string{"FILENAME", "X-FILENAME"} {
				if v, ok := p.Param(param); ok {
					name = v
					break
				}
			}
		}
		c.Attachments = append(c.Attachments, c.field(name, o))
	}
}

// rows returns the card as label and value pairs, in the order shown.
func (c *Card) rows() (rows [][2]string) {
	add := func(label, value string) {
		if value != "" {
			rows = append(rows, [2]string{label, value})
		}
	}
	add("When", c.When)
	add("Organizer's time", c.OriginalTime)
	add("Repeats", c.Recurrence)
	add("Next", strings.Join(c.Occurrences, "; "))
	add("Where", c.Location)
	add("Organizer", c.Organizer)
	return rows
}

// person is a name with its address, or whichever of the two there is.
func person(name, addr string) string {
	switch {
	case name == "":
		return addr
	case addr == "":
		return name
	}
	return name + " (" + addr + ")"
}

// appendBdi writes text of the sender's choosing so that its writing direction
// cannot reorder what stands beside it.
func appendBdi(b []byte, s string) []byte {
	return append(appendText(append(b, "<bdi>"...), s), "</bdi>"...)
}

// appendPerson is person in HTML, the name and the address each isolated.
func appendPerson(b []byte, name, addr string) []byte {
	if name != "" {
		b = appendBdi(b, name)
	}
	switch {
	case addr == "":
		return b
	case name == "":
		return appendBdi(b, addr)
	}
	return append(appendBdi(append(b, " ("...), addr), ')')
}

func (a CardAttendee) describe() string {
	return person(a.Name, a.Address) + a.standing()
}

// standing is what follows an attendee's name.
func (a CardAttendee) standing() string {
	s := ": " + a.Role + ", " + a.Response
	if a.Kind != "" {
		s += ", " + a.Kind
	}
	return s
}

// Text returns the card as plain text, one "Label: value" line for each field,
// with LF line ends.
func (c Card) Text() string {
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\n") }
	line(c.Action)
	if c.Status != "" {
		line("Status: " + c.Status)
	}
	line(c.Summary)
	for _, r := range c.rows() {
		line(r[0] + ": " + r[1])
	}
	if len(c.Attendees) > 0 {
		line("Attendees:")
		for _, a := range c.Attendees {
			line("- " + a.describe())
		}
		if n := c.AttendeeCount - len(c.Attendees); n > 0 {
			line("- and " + strconv.Itoa(n) + " more")
		}
	}
	for _, l := range c.Links {
		line(l.Label + ": " + l.URL)
	}
	for _, a := range c.Attachments {
		line("Attachment: " + a)
	}
	if c.Description != "" {
		line("")
		line(c.Description)
	}
	return b.String()
}

// HTML returns the card as an HTML fragment that holds only escaped text in
// fixed markup, for [WithCard]. The title and each name and address are
// isolated from the text around them (the bdi element). With linkURLs the card's URLs are links;
// otherwise they are shown as text.
func (c Card) HTML(linkURLs bool) string {
	b := []byte(`<div class="omx-card" style="border:1px solid #ccc;border-radius:4px;padding:8px 12px;margin:0 0 12px">`)
	open := func(tag string) { b = append(append(append(b, '<'), tag...), '>') }
	end := func(tag string) { b = append(append(append(b, "</"...), tag...), '>') }
	element := func(tag, text string) {
		open(tag)
		b = appendText(b, text)
		end(tag)
	}
	open("p")
	if rest, ok := strings.CutPrefix(c.Action, c.actor+" "); ok && c.actor != "" {
		open("strong")
		b = appendText(append(appendBdi(b, c.actor), ' '), rest)
		end("strong")
	} else {
		element("strong", c.Action)
	}
	if c.Status != "" {
		b = append(b, ' ')
		element("span", c.Status)
	}
	end("p")
	open("p")
	open("strong")
	b = appendBdi(b, c.Summary)
	end("strong")
	end("p")
	for _, r := range c.rows() {
		open("div")
		element("span", r[0]+":")
		b = append(b, ' ')
		switch {
		case r[0] != "Organizer":
			b = appendText(b, r[1])
		case r[1] == person(c.organizerName, c.organizerAddress):
			b = appendPerson(b, c.organizerName, c.organizerAddress)
		default: // set by the caller
			b = appendBdi(b, r[1])
		}
		end("div")
	}
	list := func(label string, items []string) {
		if len(items) == 0 {
			return
		}
		element("p", label+":")
		open("ul")
		for _, s := range items {
			element("li", s)
		}
		end("ul")
	}
	if len(c.Attendees) > 0 {
		element("p", "Attendees:")
		open("ul")
		for _, a := range c.Attendees {
			open("li")
			b = appendText(appendPerson(b, a.Name, a.Address), a.standing())
			end("li")
		}
		if n := c.AttendeeCount - len(c.Attendees); n > 0 {
			element("li", "and "+strconv.Itoa(n)+" more")
		}
		end("ul")
	}
	for _, l := range c.Links {
		open("div")
		element("span", l.Label+":")
		b = append(b, ' ')
		if linkURLs {
			b = appendAttr(append(b, "<a"...), "href", l.URL)
			b = append(b, ` rel="noopener noreferrer">`...)
			b = appendText(b, l.URL)
			end("a")
		} else {
			b = appendText(b, l.URL)
		}
		end("div")
	}
	list("Attachments", c.Attachments)
	if c.Description != "" {
		b = append(b, `<p style="white-space:pre-wrap">`...)
		b = appendText(b, c.Description)
		end("p")
	}
	end("div")
	return string(b)
}
