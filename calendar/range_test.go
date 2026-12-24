package calendar

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/item"
)

func starts(t *testing.T, event, zones string) (out []Occurrence, defects []item.Code) {
	t.Helper()
	c := parseZones(t, zones, "BEGIN:VEVENT\r\nUID:1\r\n"+event+"END:VEVENT\r\n")
	x := c.Expand(WithoutZoneDatabase())
	for o := range x.All() {
		if out = append(out, o); len(out) == 10 {
			break
		}
	}
	for _, d := range x.Defects() {
		defects = append(defects, d.Code)
	}
	return
}

var frequencies = []string{"SECONDLY", "MINUTELY", "HOURLY", "DAILY", "WEEKLY", "MONTHLY", "YEARLY"}

func TestRulesAtTheEndsOfTime(t *testing.T) {
	for _, f := range frequencies {
		for _, c := range []struct {
			start string
			want  int
		}{{"00010101T000000", 3}, {"99991231T235959", 1}} {
			got, d := starts(t, "DTSTART:"+c.start+"\r\nRRULE:FREQ="+f+";COUNT=3\r\n", "")
			if len(got) != c.want || got[0].Start.String() != c.start || len(d) != 0 {
				t.Errorf("%s from %s: %d occurrences, %v", f, c.start, len(got), d)
			}
		}
		// An interval that leaves the calendar after one step.
		for _, n := range []string{"999999999", "2147483647", "9223372036854775807", "99999999999999999999"} {
			for _, start := range []string{"00010101T000000", "20260101T000000", "99991231T235959"} {
				got, _ := starts(t, "DTSTART:"+start+"\r\nRRULE:FREQ="+f+";INTERVAL="+n+"\r\n", "")
				// 999,999,999 seconds are under 32 years.
				want := 1
				if f == "SECONDLY" && n == "999999999" && start != "99991231T235959" {
					want = 10
				}
				if len(got) == 0 || got[0].Start.String() != start || len(got) < want || f != "SECONDLY" && f != "MINUTELY" && f != "HOURLY" && len(got) != 1 {
					t.Errorf("%s;INTERVAL=%s from %s: %d occurrences", f, n, start, len(got))
				}
				for i := 1; i < len(got); i++ {
					if !got[i].Start.Wall.After(got[i-1].Start.Wall) || got[i].Start.Wall.Year() > 9999 {
						t.Errorf("%s;INTERVAL=%s from %s: %v", f, n, start, got[i].Start)
					}
				}
			}
		}
	}
}

func TestZonesAtTheEndsOfTime(t *testing.T) {
	zone := strings.ReplaceAll(zoneText("Z", "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU"), "16010101", "00010101")
	z := resolveZone(t, parseZones(t, zone).Zones(WithoutZoneDatabase()), "Z")
	for _, year := range []int{1, 2, 1600, 9999} {
		for month, offset := range map[time.Month]time.Duration{time.January: time.Hour, time.July: 2 * time.Hour} {
			if year == 1 && month == time.January {
				continue // before the first change
			}
			if got := z.Offset(time.Date(year, month, 15, 0, 0, 0, 0, time.UTC)); got != offset {
				t.Errorf("%d %v: %v, want %v", year, month, got, offset)
			}
		}
	}
	for _, start := range []string{"00010101T000000", "99991231T233000"} {
		got, d := starts(t, "DTSTART;TZID=Z:"+start+"\r\nDTEND;TZID=Z:"+start+"\r\nRRULE:FREQ=DAILY;COUNT=2\r\n", zone)
		if len(got) == 0 || got[0].Start.Wall.Format("20060102T150405") != start || len(d) != 0 {
			t.Errorf("%s: %d occurrences, %v", start, len(got), d)
		}
	}
}

// A zone that changes twice every two hours answers exactly at any date.
func TestZoneChangingOften(t *testing.T) {
	for _, c := range []struct {
		name, bound string
		exact       bool
	}{{"endless", "", true}, {"until", ";UNTIL=99991231T000000Z", true}, {"counted", ";COUNT=2000000000", false}} {
		text := "BEGIN:VTIMEZONE\r\nTZID:Z\r\n" +
			"BEGIN:STANDARD\r\nDTSTART:16010101T000000\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nRRULE:FREQ=HOURLY;INTERVAL=2" + c.bound + "\r\nEND:STANDARD\r\n" +
			"BEGIN:DAYLIGHT\r\nDTSTART:16010101T023000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nRRULE:FREQ=HOURLY;INTERVAL=2" + c.bound + "\r\nEND:DAYLIGHT\r\nEND:VTIMEZONE\r\n"
		zones := parseZones(t, text).Zones(WithoutZoneDatabase())
		z := resolveZone(t, zones, "Z")
		wrong := 0
		// Out of order, so that no answer rests on the one before.
		for _, year := range []int{9998, 1602, 2026, 4000, 1700, 9000} {
			for _, at := range []struct{ hour, minute, offset int }{{10, 0, 1}, {10, 59, 1}, {11, 29, 1}, {11, 30, 2}, {11, 59, 2}, {12, 0, 1}} {
				if z.Offset(time.Date(year, 7, 1, at.hour, at.minute, 0, 0, time.UTC)) != time.Duration(at.offset)*time.Hour {
					wrong++
				}
			}
		}
		// What cannot be listed or looked up is said, not guessed in silence.
		if wrong > 0 && (c.exact || len(zones.Defects()) == 0) {
			t.Errorf("%s: %d offsets wrong, %v", c.name, wrong, zones.Defects())
		}
	}
}

// A rule that can never match gives the start and says that it was cut short.
func TestRulesThatNeverMatch(t *testing.T) {
	for _, rule := range []string{"FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30", "FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=31", "FREQ=WEEKLY;BYDAY=MO;BYSETPOS=2"} {
		got, _ := starts(t, "DTSTART:20260105T000000\r\nRRULE:"+rule+"\r\n", "")
		if len(got) != 1 {
			t.Errorf("%s: %d occurrences", rule, len(got))
		}
	}
}

// The length of a zone name is paid once, not for every date that names it.
func TestLongZoneNameIsNotPaidPerDate(t *testing.T) {
	const dates, length = 20_000, 100_000
	name := strings.Repeat("n^n", length/3)
	var list []string
	for i := range dates {
		list = append(list, time.Date(2026, 1, 2, 0, i, 0, 0, time.UTC).Format("20060102T150405"))
	}
	for _, property := range []string{"RDATE", "EXDATE"} {
		c := parseZones(t, "BEGIN:VEVENT\r\nUID:1\r\nDTSTART:20260101T000000\r\nRRULE:FREQ=DAILY;COUNT=3\r\n"+
			fmt.Sprintf("%s;TZID=%s:%s\r\n", property, name, strings.Join(list, ","))+"END:VEVENT\r\n")
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		n := 0
		for range c.Expand().All() {
			n++
		}
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 || n == 0 {
			t.Errorf("%s: %d occurrences, %d bytes allocated", property, n, used)
		}
	}
}
