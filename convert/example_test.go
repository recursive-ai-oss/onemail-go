package convert_test

import (
	"fmt"
	"time"

	"recursiveai.org/go/onemail/convert"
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
