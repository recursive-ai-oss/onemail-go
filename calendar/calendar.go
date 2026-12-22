package calendar

import (
	"io"
	"slices"

	cl "recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/internal/ascii"
	"recursiveai.org/go/onemail/internal/memo"
	"recursiveai.org/go/onemail/item"
)

// ProductID is the PRODID of calendars made by [New].
const ProductID = "-//Recursive AI//OneMail//EN"

// Calendar is one iCalendar stream: usually one VCALENDAR object, possibly
// several, and whatever else the input holds. It is not safe for concurrent
// use while it is being changed.
type Calendar struct {
	doc   *cl.Document
	zones *Zones
}

// Parse reads iCalendar data. It retains data, which must not be modified
// while the calendar is in use. Malformed content is not an error.
func Parse(data []byte, opts ...cl.Option) (*Calendar, error) {
	d, err := cl.Parse(data, opts...)
	if err != nil {
		return nil, err
	}
	return &Calendar{doc: d}, nil
}

// FromDocument views a document as a calendar.
func FromDocument(d *cl.Document) *Calendar { return &Calendar{doc: d} }

// New returns a calendar holding one empty VCALENDAR with VERSION 2.0 and
// [ProductID].
func New() *Calendar {
	d := cl.New()
	root, _ := cl.NewComponent("VCALENDAR")
	_, _ = root.Set("VERSION", "2.0")
	_, _ = root.Set("PRODID", ProductID)
	_ = d.Root.Add(root)
	return &Calendar{doc: d}
}

// Document returns the underlying content lines.
func (c *Calendar) Document() *cl.Document { return c.doc }

// WriteTo writes the calendar. An unchanged one is written byte for byte as
// read.
func (c *Calendar) WriteTo(w io.Writer) (int64, error) { return c.doc.WriteTo(w) }

// Defects returns what was repaired, guessed or refused while reading.
func (c *Calendar) Defects() []item.Defect { return c.doc.Defects() }

func (c *Calendar) wrap(x *cl.Component) *Component { return &Component{Component: x, cal: c} }

func (c *Calendar) wrapAll(list []*cl.Component) []*Component {
	var out []*Component
	for _, x := range list {
		out = append(out, c.wrap(x))
	}
	return out
}

// Component returns the typed view of a component of the calendar's
// document.
func (c *Calendar) Component(x *cl.Component) *Component { return c.wrap(x) }

// Calendars returns the VCALENDAR objects in order.
func (c *Calendar) Calendars() []*Component {
	return c.wrapAll(c.doc.Root.Components("VCALENDAR"))
}

// index is what the whole calendar is searched for again and again. It is kept
// on the root component, which forgets it when anything below changes.
type index struct {
	// zones holds the first VTIMEZONE of each TZID, and order their TZIDs.
	zones map[string]*cl.Component
	order []string
	// parent is the VCALENDAR, or the root, that holds each component.
	parent map[*cl.Component]*cl.Component
	// series holds the events, to-dos and journals of one name and UID, and
	// listed every one of them.
	series map[[2]string][]*cl.Component
	listed map[*cl.Component]bool
}

func (c *Calendar) index() *index {
	slot := memo.Of(c.doc.Root)
	if kept := slot.Load(); kept != nil {
		if x, ok := (*kept).(*index); ok {
			return x
		}
	}
	x := &index{zones: map[string]*cl.Component{}, parent: map[*cl.Component]*cl.Component{},
		series: map[[2]string][]*cl.Component{}, listed: map[*cl.Component]bool{}}
	for _, v := range c.all("VTIMEZONE") {
		id := v.TimeZoneID()
		if _, ok := x.zones[id]; !ok && id != "" {
			x.zones[id] = v.Component
			x.order = append(x.order, id)
		}
	}
	for _, m := range c.Items() {
		x.listed[m.Component] = true
		if uid := m.UID(); uid != "" {
			k := [2]string{ascii.UpperASCII(m.Name()), uid}
			x.series[k] = append(x.series[k], m.Component)
		}
	}
	for _, top := range c.doc.Root.Components("") {
		if !top.Is("VCALENDAR") {
			x.parent[top] = c.doc.Root
			continue
		}
		for _, m := range top.Components("") {
			x.parent[m] = top
		}
	}
	v := any(x)
	slot.Store(&v)
	return x
}

// all returns the components of the given names, in the top level and inside
// VCALENDAR objects, in order.
func (c *Calendar) all(names ...string) []*Component {
	var out []*Component
	add := func(x *cl.Component) {
		if slices.ContainsFunc(names, x.Is) {
			out = append(out, c.wrap(x))
		}
	}
	for _, x := range c.doc.Root.Components("") {
		if !x.Is("VCALENDAR") {
			add(x)
			continue
		}
		for _, y := range x.Components("") {
			add(y)
		}
	}
	return out
}

// Events returns the VEVENT components.
func (c *Calendar) Events() []*Component { return c.all("VEVENT") }

// Todos returns the VTODO components.
func (c *Calendar) Todos() []*Component { return c.all("VTODO") }

// Journals returns the VJOURNAL components.
func (c *Calendar) Journals() []*Component { return c.all("VJOURNAL") }

// FreeBusy returns the VFREEBUSY components.
func (c *Calendar) FreeBusy() []*Component { return c.all("VFREEBUSY") }

// Items returns the events, to-dos and journals in order, as items.
func (c *Calendar) Items() []*Component { return c.all("VEVENT", "VTODO", "VJOURNAL") }

// Method returns the iTIP method of the first VCALENDAR that states one of
// RFC 5546's, or "".
func (c *Calendar) Method() Method {
	for _, x := range c.Calendars() {
		if m := x.Method(); m != "" {
			return m
		}
	}
	return ""
}
