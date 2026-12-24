package calendar_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/calendar"
)

// Every rule of an event is walked for every instance, so only so many are
// read.
func TestRulesOfOneEvent(t *testing.T) {
	rules := ""
	for i := range 40 {
		rules += fmt.Sprintf("RRULE:FREQ=DAILY;COUNT=%d\r\n", i+2)
	}
	c, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20260101T000000Z\r\n" + rules + "END:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	x := c.Expand()
	n := 0
	for range x.All() {
		n++
	}
	// The sixteenth rule has the highest count that is read.
	if n != 17 {
		t.Errorf("%d occurrences, want 17", n)
	}
	found := ""
	for _, d := range x.Defects() {
		found += string(d.Code) + " "
	}
	if !strings.Contains(found, string(calendar.DefectInvalidRule)) {
		t.Errorf("defects: %q", found)
	}
}
