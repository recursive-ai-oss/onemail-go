package mapi_test

import (
	"fmt"

	"recursiveai.org/go/onemail/mapi"
)

func ExampleMessage() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Appointment"),
		mapi.String(mapi.PidTagSubject, "Review"),
		mapi.String(mapi.PidLidLocation, "Room 4"))

	subject, _ := m.Subject()
	location, _ := m.String(mapi.PidLidLocation)
	fmt.Println(m.Kind(), subject, location)
	// Output: appointment Review Room 4
}

func ExampleBag_All() {
	m := mapi.NewMessage()
	m.Props.Add(mapi.Int32(mapi.PidTagImportance, 2))
	for p := range m.Props.All() {
		info, _ := mapi.LookupKey(p.Key())
		v, _ := p.Int32()
		fmt.Println(info.Name, p.Type(), v)
	}
	// Output: PidTagImportance int32 2
}
