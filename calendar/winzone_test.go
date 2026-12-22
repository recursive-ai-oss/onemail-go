package calendar_test

import (
	"testing"

	"recursiveai.org/go/onemail/calendar"
)

func TestWindowsZone(t *testing.T) {
	for iana, want := range map[string]string{
		"America/New_York": "Eastern Standard Time",
		"america/toronto":  "Eastern Standard Time", // not the default territory
		"Asia/Kolkata":     "India Standard Time",   // CLDR lists Asia/Calcutta
		"US/Pacific":       "Pacific Standard Time",
		"Europe/Kyiv":      "FLE Standard Time",
		"Etc/UTC":          "UTC",
		"Nowhere/At_All":   "",
		"":                 "",
	} {
		if got, ok := calendar.WindowsZone(iana); got != want || ok != (want != "") {
			t.Errorf("WindowsZone(%q) = %q, %v, want %q", iana, got, ok, want)
		}
	}
}

// Every zone IANAZone gives has a Windows name again.
func TestWindowsZoneCoversIANAZone(t *testing.T) {
	for _, windows := range []string{"Eastern Standard Time", "India Standard Time", "Dateline Standard Time", "UTC-11", "W. Europe Standard Time"} {
		iana, ok := calendar.IANAZone(windows)
		if !ok {
			t.Fatal(windows)
		}
		if got, _ := calendar.WindowsZone(iana); got != windows {
			t.Errorf("WindowsZone(%q) = %q, want %q", iana, got, windows)
		}
	}
}
