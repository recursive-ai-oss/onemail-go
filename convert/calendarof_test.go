package convert

import (
	"archive/zip"
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/olm"
)

func TestCalendarOfOutlookForMac(t *testing.T) {
	for record, want := range map[string]bool{
		"<appointments><appointment><OPFCalendarEventCopySummary>Lunch</OPFCalendarEventCopySummary>" +
			"<OPFCalendarEventCopyStartTime>2027-01-02T12:00:00</OPFCalendarEventCopyStartTime></appointment></appointments>": true,
		"<contacts><contact><OPFContactCopyDisplayName>Ann</OPFContactCopyDisplayName></contact></contacts>": false,
	} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("Local/Calendar/Calendar.xml")
		_, _ = w.Write([]byte(record))
		_ = z.Close()
		a, err := olm.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		items := 0
		for it, err := range a.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			items++
			c, err := CalendarOf(it)
			if err != nil || (c != nil) != want {
				t.Errorf("%s: calendar %v, %v", record[:14], c != nil, err)
			}
		}
		if items != 1 {
			t.Errorf("%s: %d items", record[:14], items)
		}
	}
}
