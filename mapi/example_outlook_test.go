package mapi_test

import (
	"fmt"
	"time"

	"recursiveai.org/go/onemail/mapi"
)

func ExampleMessage_Appointment() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"),
		mapi.String(mapi.PidTagSubject, "Review"),
		mapi.Time(mapi.PidLidAppointmentStartWhole, time.Date(2021, 4, 5, 17, 0, 0, 0, time.UTC)),
		mapi.Time(mapi.PidLidAppointmentEndWhole, time.Date(2021, 4, 5, 18, 0, 0, 0, time.UTC)),
		mapi.Int32(mapi.PidLidBusyStatus, int32(mapi.BusyOutOfOffice)))

	if a, ok := m.Appointment(); ok {
		fmt.Println(a.Subject, a.Start.Format(time.Kitchen), a.BusyStatus)
	}
	// Output: Review 5:00PM out-of-office
}

func ExampleRecurrencePattern_RRule() {
	start := time.Date(2021, 3, 2, 0, 0, 0, 0, time.UTC)
	p := mapi.RecurrencePattern{Frequency: mapi.FrequencyWeekly, PatternType: mapi.PatternWeek, Period: 1,
		Weekdays: 1<<time.Tuesday | 1<<time.Thursday, EndType: mapi.EndByCount, OccurrenceCount: 3,
		StartDate: mapi.MinutesOf(start)}
	p.FirstDateTime = p.FirstDateTimeFor(start)

	rule, _, _ := p.RRule(10 * time.Hour)
	fmt.Println(rule)
	for day := range p.Days() {
		fmt.Println(day.Format("Mon 2 Jan"))
	}
	// Output:
	// FREQ=WEEKLY;COUNT=3;BYDAY=TU,TH;WKST=SU
	// Tue 2 Mar
	// Thu 4 Mar
	// Tue 9 Mar
}

func ExampleNewDistributionList() {
	m := mapi.NewDistributionList("Team", []mapi.ListMember{
		{Name: "Ada", AddressType: "SMTP", Address: "ada@example.com"},
	})
	d, _ := m.DistributionList()
	fmt.Println(d.Name, d.Members[0].Kind, d.Members[0].SMTPAddress)
	// Output: Team one-off ada@example.com
}
