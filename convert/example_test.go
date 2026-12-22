package convert_test

import (
	"fmt"
	"strings"
	"time"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/mapi"
)

func ExampleToICalendar() {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"))
	m.Props.Set(mapi.String(mapi.PidTagSubject, "Review"))
	m.Props.Set(mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2024, 4, 2, 8, 0, 0, 0, time.UTC)))
	m.Props.Set(mapi.Time(mapi.PidLidAppointmentEndWhole, time.Date(2024, 4, 2, 9, 0, 0, 0, time.UTC)))

	cal, report, err := convert.ToICalendar(m)
	if err != nil {
		fmt.Println(err)
		return
	}
	event := cal.Calendars()[0].Children()[0]
	fmt.Println(event.Summary(), event.Start())
	for _, l := range report {
		fmt.Println(l.Name, l.Code)
	}
	// Output:
	// Review 20240402T080000Z
	// PidLidGlobalObjectId uid-synthesized
}

func ExampleFromMIME() {
	mail, err := eml.Parse([]byte("From: Alice <alice@example.com>\r\nSubject: RE: Figures\r\n\r\nAttached.\r\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	m, _, err := convert.FromMIME(mail)
	if err != nil {
		fmt.Println(err)
		return
	}
	prefix, _ := m.String(mapi.PidTagSubjectPrefix)
	fmt.Printf("%s %q %s\n", m.Class(), prefix, m.From()[0].Addr)
	// Output: IPM.Note "RE: " alice@example.com
}

func ExampleToMIME() {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagSubject, "Figures"))
	m.Props.Set(mapi.String(mapi.PidTagBody, "Attached."))

	mail, report, err := convert.ToMIME(m)
	if err != nil {
		fmt.Println(err)
		return
	}
	var out strings.Builder
	if _, err := mail.WriteTo(&out); err != nil {
		fmt.Println(err)
	}
	fmt.Println(strings.ReplaceAll(out.String(), "\r\n", "\n"))
	fmt.Println("content lost:", report.ContentLoss())
	// Output:
	// Subject: Figures
	// MIME-Version: 1.0
	// Content-Type: text/plain; charset=utf-8
	//
	// Attached.
	// content lost: false
}

func ExampleCalendarOf() {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"))
	m.Props.Set(mapi.String(mapi.PidTagSubject, "Review"))
	m.Props.Set(mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2024, 4, 2, 8, 0, 0, 0, time.UTC)))

	cards, err := display.Cards(m, display.WithCardCalendar(convert.CalendarOf))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(cards), cards[0].Summary)
	// Output: 1 Review
}
