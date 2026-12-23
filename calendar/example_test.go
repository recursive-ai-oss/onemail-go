package calendar_test

import (
	"fmt"
	"log"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/eml"
)

const weekly = "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:Stand-up\r\n" +
	"DTSTART:20260105T090000Z\r\nDURATION:PT15M\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nEXDATE:20260112T090000Z\r\n" +
	"ATTENDEE;CN=Ann:mailto:ann@example.com\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func ExampleParse() {
	cal, _ := calendar.Parse([]byte(weekly))
	event := cal.Events()[0]
	fmt.Println(cal.Method(), event.Summary(), event.Start().Wall.Format(time.Kitchen), event.Attendees()[0].Email)
	// Output:
	// REQUEST Stand-up 9:00AM ann@example.com
}

func ExampleCalendar_Expand() {
	cal, _ := calendar.Parse([]byte(weekly))
	x := cal.Expand()
	for o := range x.All() {
		fmt.Println(o.Origin, o.StartUTC.Format(time.RFC3339), o.EndUTC.Format(time.RFC3339))
	}
	fmt.Println(len(x.Defects()))
	// Output:
	// start 2026-01-05T09:00:00Z 2026-01-05T09:15:00Z
	// rule 2026-01-19T09:00:00Z 2026-01-19T09:15:00Z
	// 0
}

func ExampleZones_Resolve() {
	// Without the host's database only UTC and the file's zones are known.
	zones := calendar.NewZones(calendar.WithoutZoneDatabase())
	zone, ok := zones.Resolve("Etc/UTC")
	fmt.Println(zone.ID, zone.Source, ok)
	_, ok = zones.Resolve("Europe/Berlin")
	fmt.Println(ok, zones.Defects()[0].Code)
	// Output:
	// UTC utc true
	// false unknown-time-zone
}

func ExampleMessageParts() {
	m, _ := eml.Parse([]byte("Content-Type: text/calendar; method=REPLY\r\n\r\nBEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nEND:VCALENDAR\r\n"))
	parts, _ := calendar.MessageParts(m)
	cal, _ := parts[0].Calendar()
	fmt.Println(parts[0].Method, cal.Method())
	// Output:
	// REPLY REPLY
}

func ExampleNewExpandBudget() {
	data := []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20260105T090000Z\r\n" +
		"RRULE:FREQ=DAILY;COUNT=2\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	cal, err := calendar.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	budget := calendar.NewExpandBudget(0)
	for _, object := range cal.Calendars() {
		x := object.Expand(calendar.WithExpandBudget(budget))
		for o := range x.All() {
			fmt.Println(o.StartUTC.Format(time.DateTime))
		}
	}
	// Output:
	// 2026-01-05 09:00:00
	// 2026-01-06 09:00:00
}
