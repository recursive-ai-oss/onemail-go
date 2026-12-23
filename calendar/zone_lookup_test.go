package calendar

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cl "recursiveai.org/go/onemail/contentline"
)

func zoneText(id string, rules ...string) string {
	var b strings.Builder
	b.WriteString("BEGIN:VTIMEZONE\r\nTZID:" + id + "\r\n")
	for i, r := range rules {
		from, to, at := "+0100", "+0200", "020000"
		if i%2 == 1 {
			from, to, at = "+0200", "+0100", "140000"
		}
		fmt.Fprintf(&b, "BEGIN:STANDARD\r\nDTSTART:16010101T%s\r\nTZOFFSETFROM:%s\r\nTZOFFSETTO:%s\r\nRRULE:%s\r\nEND:STANDARD\r\n", at, from, to, r)
	}
	b.WriteString("END:VTIMEZONE\r\n")
	return b.String()
}

func parseZones(t *testing.T, zones ...string) *Calendar {
	t.Helper()
	c, err := Parse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + strings.Join(zones, "") + "END:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func resolveZone(t *testing.T, z *Zones, id string) *Zone {
	t.Helper()
	zone, ok := z.Resolve(id)
	if !ok || zone.Source != ZoneVTimeZone {
		t.Fatalf("%s: %v", id, zone)
	}
	return zone
}

// The direct lookup must find the onset that walking the rule from its start
// finds.
func TestOnsetLookupAgreesWithWalking(t *testing.T) {
	for _, rule := range []string{
		"FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU",
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29",
		"FREQ=YEARLY;BYMONTH=10;BYDAY=1SU;UNTIL=17000101T000000Z",
		"FREQ=YEARLY;BYWEEKNO=20;BYDAY=MO",
		"FREQ=YEARLY;BYYEARDAY=1,-1",
		"FREQ=MONTHLY;INTERVAL=5;BYDAY=MO,TU;BYSETPOS=-1",
		"FREQ=WEEKLY;INTERVAL=3;BYDAY=WE,SA;WKST=SU",
		"FREQ=DAILY;BYMONTH=6",
		"FREQ=DAILY;INTERVAL=11;BYHOUR=1,13",
		"FREQ=HOURLY;INTERVAL=7;BYMONTHDAY=1",
	} {
		c := parseZones(t, zoneText("Z", rule))
		r, ok := cl.ParseRule(rule, "")
		if !ok {
			t.Fatal(rule)
		}
		first := time.Date(1601, 1, 1, 2, 0, 0, 0, time.UTC).Unix()
		end := time.Date(1760, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		gen := newRuleGen(r, first, false, 1_000_000)
		var onsets []int64
		for w, ok := gen.next(); ok && w < end; w, ok = gen.next() {
			if r.Until.IsZero() || w-3600 <= r.Until.Wall.Unix() {
				onsets = append(onsets, w-3600)
			}
		}
		zones := c.Zones(WithoutZoneDatabase())
		f := resolveZone(t, zones, "Z").file
		or := f.observances[0].rules[0]
		or.full = true // never list
		f.sought = 1 << 30
		var asked []int64
		for i := range int64(400) {
			asked = append(asked, first-10+i*(end-first-10*day)/400)
		}
		for _, at := range onsets[:min(len(onsets), 200)] {
			asked = append(asked, at-1, at, at+1)
		}
		for _, at := range asked {
			if at >= end-10*day {
				continue
			}
			want, wantOK := last(onsets, at)
			got, ok := or.onsetAt(f, at)
			if ok != wantOK || ok && got != want {
				t.Fatalf("%s at %v: got %v %v, want %v %v", rule, time.Unix(at, 0).UTC(), time.Unix(got, 0).UTC(), ok, time.Unix(want, 0).UTC(), wantOK)
			}
		}
		if d := zones.Defects(); len(d) != 0 {
			t.Fatal(rule, d)
		}
	}
}

// Two changes a day since 1601 are more onsets than can be listed; the time
// must still be right (RFC 5545 section 3.6.5).
func TestZoneFarBeyondItsList(t *testing.T) {
	c := parseZones(t, zoneText("Z", "FREQ=DAILY", "FREQ=DAILY"))
	zones := c.Zones(WithoutZoneDatabase())
	z := resolveZone(t, zones, "Z")
	for _, year := range []int{2026, 9999} {
		got, _ := z.UTC(time.Date(year, 1, 15, 9, 0, 0, 0, time.UTC))
		if want := time.Date(year, 1, 15, 7, 0, 0, 0, time.UTC); !got.Equal(want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	if d := zones.Defects(); len(d) != 0 {
		t.Error(d)
	}
}

// europe is a zone as mail programs write it: yearly since 1601, without end.
func europe(id string) string {
	return zoneText(id, "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU")
}

func checkEurope(t *testing.T, z *Zone, years ...int) {
	t.Helper()
	for _, year := range years {
		for month, offset := range map[time.Month]time.Duration{time.January: time.Hour, time.July: 2 * time.Hour} {
			if got := z.Offset(time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)); got != offset {
				t.Errorf("%s %d %v: offset %v, want %v", z.ID, year, month, got, offset)
			}
		}
	}
}

// A file of many costly zones must neither cost much nor cut an honest zone
// beside them.
func TestCostlyZonesLeaveHonestOnes(t *testing.T) {
	minutely := []string{"FREQ=MINUTELY", "FREQ=MINUTELY", "FREQ=MINUTELY"}
	yearly := slices.Repeat([]string{"FREQ=YEARLY"}, maxZoneRules)
	var text []string
	for i := range 500 {
		text = append(text, zoneText(fmt.Sprint("M", i), minutely...))
	}
	for i := range 50 {
		text = append(text, zoneText(fmt.Sprint("Y", i), yearly...))
	}
	c := parseZones(t, append(text, europe("Europe"))...)
	zones := c.Zones(WithoutZoneDatabase())
	far := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 500 {
		resolveZone(t, zones, fmt.Sprint("M", i)).Offset(far)
	}
	// Minutely rules are looked up, not walked.
	if d := zones.Defects(); len(d) != 0 {
		t.Fatal(d)
	}
	// Fifty times a hundred rules of 8,000 years each is more than may be
	// listed: the rest is looked up, and the answers stay exact.
	for i := range 50 {
		resolveZone(t, zones, fmt.Sprint("Y", i)).Offset(far)
	}
	if d := zones.Defects(); len(d) != 0 {
		t.Fatal(d)
	}
	if zones.pool.listed.Load() > 0 {
		t.Fatal("listing not bounded")
	}
	// Lookups are bounded too.
	z := resolveZone(t, zones, "Y0")
	for year := 9000; year > 1700 && len(zones.Defects()) == 0; year-- {
		for i := range 50 {
			resolveZone(t, zones, fmt.Sprint("Y", i)).Offset(time.Date(year, 6, 1, 0, 0, 0, 0, time.UTC))
		}
		z.Offset(far)
	}
	if d := zones.Defects(); len(d) == 0 || d[0].Code != DefectIterationLimit {
		t.Fatal(d)
	}
	// The honest zone lists 600 years within its reserve and looks up beyond.
	honest := parseZones(t, europe("Europe")).Zones(WithoutZoneDatabase())
	honest.pool.listed.Store(0)
	honest.pool.sought.Store(0)
	z = resolveZone(t, honest, "Europe")
	checkEurope(t, z, 1700, 2026, 2150, 9999)
	if d := honest.Defects(); len(d) != 0 {
		t.Error(d)
	}
}

// Two one-way changes in one year (America/Indiana/Winamac in 2007).
func TestZoneOneWayChanges(t *testing.T) {
	c := parseZones(t, "BEGIN:VTIMEZONE\r\nTZID:W\r\n"+
		"BEGIN:DAYLIGHT\r\nDTSTART:20070311T020000\r\nTZOFFSETFROM:-0600\r\nTZOFFSETTO:-0400\r\nEND:DAYLIGHT\r\n"+
		"BEGIN:STANDARD\r\nDTSTART:20071104T020000\r\nTZOFFSETFROM:-0400\r\nTZOFFSETTO:-0500\r\nEND:STANDARD\r\n"+
		"END:VTIMEZONE\r\n")
	zones := c.Zones()
	z := resolveZone(t, zones, "W")
	for at, want := range map[string]time.Duration{"2007-01-01": -6 * time.Hour, "2007-06-01": -4 * time.Hour, "2007-12-01": -5 * time.Hour} {
		day, _ := time.Parse(time.DateOnly, at)
		if got := z.Offset(day); got != want {
			t.Errorf("%s: %v, want %v", at, got, want)
		}
	}
}

// What is not followed is reported, not passed over.
func TestZonePartsBeyondBoundsAreReported(t *testing.T) {
	too := slices.Repeat([]string{"FREQ=YEARLY"}, maxZoneRules+1)
	for name, c := range map[string]struct {
		zone string
		code string
	}{
		"rules":       {zoneText("Z", too...), "iteration-limit"},
		"observances": {"BEGIN:VTIMEZONE\r\nTZID:Z\r\n" + strings.Repeat("BEGIN:STANDARD\r\nDTSTART:19700101T000000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0100\r\nEND:STANDARD\r\n", maxObservances+1) + "END:VTIMEZONE\r\n", "iteration-limit"},
		"counted":     {zoneText("Z", "FREQ=MINUTELY;COUNT=2000000000"), "iteration-limit"},
		"never":       {zoneText("Z", "FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30"), "iteration-limit"},
		"february":    {zoneText("Z", "FREQ=SECONDLY;BYMONTH=2"), "iteration-limit"}, // a month of seconds behind January
		"unreadable":  {zoneText("Z", "FREQ=SOMETIMES"), "invalid-time-zone"},
	} {
		zones := parseZones(t, c.zone).Zones()
		resolveZone(t, zones, "Z").Offset(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		if d := zones.Defects(); len(d) != 1 || string(d[0].Code) != c.code {
			t.Errorf("%s: %v", name, d)
		}
	}
}

// A VTIMEZONE is untrusted input: no rule may panic or hang its lookup.
func FuzzZoneRule(f *testing.F) {
	for _, rule := range []string{
		"FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30", "FREQ=MINUTELY;BYSETPOS=2",
		"FREQ=YEARLY;INTERVAL=2147483647", "FREQ=DAILY;COUNT=2147483647;BYHOUR=1", "FREQ=WEEKLY;UNTIL=99991231T235959Z",
	} {
		f.Add(rule, int64(1_767_225_600))
	}
	f.Fuzz(func(t *testing.T, rule string, at int64) {
		if strings.ContainsAny(rule, "\r\n") {
			return
		}
		c, err := Parse([]byte("BEGIN:VCALENDAR\r\n" + zoneText("Z", rule, rule) + "END:VCALENDAR\r\n"))
		if err != nil {
			return
		}
		z, ok := c.Zones(WithoutZoneDatabase()).Resolve("Z")
		if !ok {
			return
		}
		at %= maxSecond
		for _, t := range []int64{at, at + day, at - 400*day, maxSecond, at} {
			z.offsetAt(t)
		}
	})
}
