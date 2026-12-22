package convert

import (
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// CalendarOf returns the iCalendar form of an Outlook appointment, meeting
// message or task, as [ToICalendar] makes it with default options, and nil for
// any other item. It does not give the loss report: it is for showing an item,
// as display.CardCalendar does, not for converting one.
func CalendarOf(it item.Item) (*calendar.Calendar, error) {
	m, ok := it.(*mapi.Message)
	if !ok {
		return nil, nil
	}
	if _, ok := m.Appointment(); !ok {
		if _, ok := m.Task(); !ok {
			return nil, nil
		}
	}
	c, _, err := ToICalendar(m)
	return c, err
}
