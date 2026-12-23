package calendar_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/calendar"
)

// Objects expanded one by one with one budget stop costing once it is spent,
// and a plain series among them still comes out.
func TestExpandBudget(t *testing.T) {
	object := func(uid, rule string) string {
		return "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTART:20260101T090000Z\r\nRRULE:" + rule + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	// The rule passes over more than a thousand days to reach a leap year.
	c, err := calendar.Parse([]byte(strings.Repeat(object("march", "FREQ=DAILY;BYYEARDAY=366;COUNT=2"), 20) + object("daily", "FREQ=DAILY;COUNT=3")))
	if err != nil {
		t.Fatal(err)
	}
	run := func(b *calendar.ExpandBudget) (occurrences int, limited []string) {
		for _, o := range c.Calendars() {
			x := o.Expand(calendar.WithExpandBudget(b), calendar.WithExpandLimits(calendar.ExpandLimits{MaxInstancesScanned: 20_000}))
			for range x.All() {
				occurrences++
			}
			code := ""
			for _, d := range x.Defects() {
				if d.Code == calendar.DefectScanLimit || d.Code == calendar.DefectIterationLimit {
					code = string(d.Code)
				}
			}
			limited = append(limited, code)
		}
		return
	}
	if n, _ := run(nil); n != 43 {
		t.Errorf("alone: %d occurrences", n)
	}
	n, limited := run(calendar.NewExpandBudget(500))
	if n >= 43 || limited[0] != "" || limited[19] != "scan-limit" || limited[20] != "" {
		t.Errorf("shared: %d occurrences, %q", n, limited)
	}
	if n, limited = run(&calendar.ExpandBudget{}); n != 3 || limited[0] != "scan-limit" || limited[20] != "" {
		t.Errorf("spent: %d occurrences, %q", n, limited)
	}
	// A negative number removes the limit.
	if n, _ = run(calendar.NewExpandBudget(-1)); n != 43 {
		t.Errorf("no limit: %d occurrences", n)
	}
}
