package convert

import (
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/olm"
)

// CalendarOf returns the iCalendar form of an Outlook appointment, meeting
// message or task, from whatever file it was read (see [mapi.Of]), as [ToICalendar] makes it with default options, or of an
// Outlook for Mac appointment or task, as [OLMToICalendar] does, and nil for
// any other item. It does not give the loss report: it is for showing an item,
// as display.WithCardCalendar does, not for converting one.
func CalendarOf(it item.Item) (*calendar.Calendar, error) {
	if o, ok := it.(*olm.Item); ok {
		if k := o.Kind(); k != item.KindAppointment && k != item.KindTask {
			return nil, nil
		}
		c, _, err := OLMToICalendar(o)
		return c, err
	}
	m, ok := mapi.Of(it)
	if !ok {
		return nil, nil
	}
	if err := m.Stale(); err != nil {
		return nil, err
	}
	if _, ok := m.Appointment(); !ok {
		if _, ok := m.Task(); !ok {
			return nil, nil
		}
	}
	c, _, err := ToICalendar(m)
	return c, err
}
