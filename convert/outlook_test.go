package convert_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/mapi"
)

// Outlook knows a time zone definition by its Windows key name (MS-OXOCAL
// section 2.2.1.41).
func TestTimeZoneKeyNameIsWindowsName(t *testing.T) {
	for tzid, want := range map[string]string{"America/New_York": "Eastern Standard Time", "Eastern Standard Time": "Eastern Standard Time", "Office": "Office"} {
		src := `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Example//Test//EN
BEGIN:VTIMEZONE
TZID:` + tzid + `
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:-0500
TZOFFSETTO:-0500
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:zone@example.com
DTSTAMP:20260301T000000Z
DTSTART;TZID=` + tzid + `:20260310T140000
DTEND;TZID=` + tzid + `:20260310T150000
END:VEVENT
END:VCALENDAR
`
		cal, err := calendar.Parse([]byte(strings.ReplaceAll(src, "\n", "\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		m, _, err := convert.FromICalendar(cal)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := m.Binary(mapi.PidLidAppointmentTimeZoneDefinitionStartDisplay)
		d, _ := mapi.ParseTimeZoneDefinition(b)
		if d == nil || d.KeyName != want {
			t.Errorf("TZID %q: definition %+v, want key name %q", tzid, d, want)
		}
	}
}
