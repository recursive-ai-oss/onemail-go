package calendar

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// Expanding each calendar of a file in turn must not search the whole file
// each time.
func TestExpandingEveryCalendarStaysLinear(t *testing.T) {
	const n = 5000
	c, err := Parse([]byte(strings.Repeat("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART:20200101T000000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n", n)))
	if err != nil {
		t.Fatal(err)
	}
	calendars := c.Calendars()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for _, one := range calendars {
		count := 0
		for range one.Expand().All() {
			count++
		}
		if count != 1 {
			t.Fatalf("%d occurrences", count)
		}
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
		t.Errorf("%d bytes allocated for %d calendars", used, n)
	}
}

func TestExpansionSeesNewTimeZone(t *testing.T) {
	c, err := Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART;TZID=Own:20200101T000000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	instant := func() (hour int) {
		for o := range c.Expand().All() {
			if !o.StartUTC.IsZero() {
				return o.StartUTC.Hour()
			}
		}
		return -1
	}
	if got := instant(); got != -1 {
		t.Fatalf("resolved to %d before the zone exists", got)
	}
	zone, err := Parse([]byte("BEGIN:VTIMEZONE\r\nTZID:Own\r\nBEGIN:STANDARD\r\nDTSTART:19700101T000000\r\nTZOFFSETFROM:-0200\r\nTZOFFSETTO:-0200\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	added := zone.Document().Root.Components("VTIMEZONE")[0]
	if err := zone.Document().Root.Remove(0); err != nil {
		t.Fatal(err)
	}
	if err := c.Calendars()[0].Add(added); err != nil {
		t.Fatal(err)
	}
	if got := instant(); got != 2 {
		t.Errorf("hour %d, want 2", got)
	}
}

// Expanding each event in turn must not search the whole calendar each time.
func TestExpandingEveryEventStaysLinear(t *testing.T) {
	const n = 5000
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	for i := range n {
		fmt.Fprintf(&b, "BEGIN:VEVENT\r\nUID:%d\r\nDTSTART:20200101T000000Z\r\nEND:VEVENT\r\n", i)
	}
	b.WriteString("END:VCALENDAR\r\n")
	c, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	events := c.Events()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for _, e := range events {
		count := 0
		for range e.Expand().All() {
			count++
		}
		if count != 1 {
			t.Fatalf("%d occurrences", count)
		}
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
		t.Errorf("%d bytes allocated for %d events", used, n)
	}
}
