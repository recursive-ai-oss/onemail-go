package convert_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

const meeting = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\n" +
	"SUMMARY:Review\r\nDTSTART:20260105T090000Z\r\nDTEND:20260105T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func appointment(t *testing.T) *mapi.Message {
	cal, err := calendar.Parse([]byte(meeting))
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := convert.FromICalendar(cal)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// An appointment of a store has a calendar form, and so a card, as one of a
// message file does.
func TestStoreItemCalendarAndCheck(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.pst")
	b, err := pst.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	folder, err := b.IPMSubtree().GetOrCreatePath("Calendar", "IPF.Appointment")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := folder.AddMessage(appointment(t)); err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if other, err := pst.Create(name + ".stopped"); err != nil {
		t.Fatal(err)
	} else {
		if _, err := other.CompleteContext(stopped); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		other.Close()
	}
	if _, err := b.Complete(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := pst.OpenContext(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var it item.Item
	for m, err := range s.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		it = m
	}
	if _, ok := mapi.Of(it); !ok {
		t.Fatal("no Outlook message under a store item")
	}
	cards, err := display.Cards(it, display.WithCardCalendar(convert.CalendarOf))
	if err != nil || len(cards) != 1 || cards[0].Summary != "Review" {
		t.Fatalf("cards %+v, %v", cards, err)
	}

	c, err := s.Check(context.Background())
	if err != nil || c.Messages != 1 || c.Folders != len(s.Folders()) || c.Properties == 0 {
		t.Errorf("counts %+v, %v", c, err)
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Check(done); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, err := pst.OpenContext(done, name); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestTNEFParts(t *testing.T) {
	inner := mapi.NewMessage()
	inner.Props.Add(mapi.String(mapi.PidTagSubject, "Inside"))
	var stream bytes.Buffer
	if _, err := tnef.Write(&stream, inner); err != nil {
		t.Fatal(err)
	}
	winmail, err := eml.NewPart("application/ms-tnef", item.Bytes(stream.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	broken, err := eml.NewPart("application/ms-tnef", item.Bytes([]byte("not a stream")))
	if err != nil {
		t.Fatal(err)
	}
	root, err := eml.NewMultipart("mixed", winmail, broken)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := convert.TNEFParts(eml.NewMessage(root))
	if err != nil || len(parts) != 2 || parts[0].Entity != winmail || parts[0].Message == nil || parts[1].Message != nil {
		t.Fatalf("%+v, %v", parts, err)
	}
	if s, _ := parts[0].Message.Subject(); s != "Inside" {
		t.Errorf("subject %q", s)
	}
}

func TestTimeZoneComponent(t *testing.T) {
	z := &mapi.TimeZone{ID: "Fixed", Rule: mapi.TimeZoneRule{Bias: 480}}
	c := convert.TimeZoneComponent(z)
	if c == nil || c.Property("TZID").Value() != "Fixed" {
		t.Fatalf("%+v", c)
	}
	standard := c.Components("STANDARD")
	if len(standard) != 1 || standard[0].Property("TZOFFSETTO").Value() != "-0800" {
		t.Errorf("%+v", standard)
	}
	if convert.TimeZoneComponent(nil) != nil {
		t.Error("a component for no zone")
	}
}

func ExampleTimeZoneComponent() {
	c := convert.TimeZoneComponent(&mapi.TimeZone{ID: "Fixed", Rule: mapi.TimeZoneRule{Bias: -60}})
	fmt.Println(c.Property("TZID").Value(), c.Components("STANDARD")[0].Property("TZOFFSETTO").Value())
	// Output: Fixed +0100
}

func ExampleTNEFParts() {
	m, _ := eml.Parse([]byte("Content-Type: application/ms-tnef\r\n\r\nnot a stream\r\n"))
	parts, err := convert.TNEFParts(m)
	fmt.Println(len(parts), parts[0].Message == nil, err)
	// Output: 1 true <nil>
}
