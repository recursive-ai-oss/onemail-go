package display_test

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func expansionLimited(c display.Card) bool {
	return slices.ContainsFunc(c.Defects, func(d item.Defect) bool { return d.Code == display.DefectExpansionLimited })
}

// The cards of one call share a budget, however many calendar parts hold the
// events, and a card that lost occurrences to it says so.
func TestCardsOfManyPartsShareABudget(t *testing.T) {
	var events strings.Builder
	for i := range 8 {
		events.WriteString("BEGIN:VEVENT\r\nUID:u" + string(rune('a'+i)) + "\r\nDTSTART:20260101T090000Z\r\nRRULE:FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30\r\nEND:VEVENT\r\n")
	}
	var m strings.Builder
	m.WriteString("MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n")
	for i := range 3 {
		m.WriteString("--b\r\nContent-Type: text/calendar\r\n\r\nBEGIN:VCALENDAR\r\n" +
			strings.ReplaceAll(events.String(), "UID:u", "UID:p"+string(rune('a'+i))) + "END:VCALENDAR\r\n")
	}
	m.WriteString("--b--\r\n")
	message, err := eml.Parse([]byte(m.String()))
	if err != nil {
		t.Fatal(err)
	}
	cards, err := display.Cards(message)
	if err != nil || len(cards) != 20 {
		t.Fatal(len(cards), err)
	}
	for i, c := range cards {
		if !expansionLimited(c) {
			t.Errorf("card %d: %v", i, c.Defects)
		}
	}
	// Each rule alone ends within its own bound and gives its first time; the
	// shared budget is spent before the last card.
	if first, final := len(cards[0].Next), len(cards[19].Next); first != 1 || final != 0 {
		t.Errorf("occurrences: %d and %d", first, final)
	}
}

// A time in a zone that was not followed is not passed off as certain.
func TestCardSaysWhenItsZoneWasNotFollowed(t *testing.T) {
	c, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VTIMEZONE\r\nTZID:Z\r\nBEGIN:STANDARD\r\nDTSTART:16010101T000000\r\n" +
		"TZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nRRULE:FREQ=MINUTELY;COUNT=2000000000\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\nUID:a\r\nDTSTART;TZID=Z:20260101T090000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	cards := display.CalendarCards(c)
	if len(cards) != 1 || !expansionLimited(cards[0]) {
		t.Fatal(cards)
	}
}
