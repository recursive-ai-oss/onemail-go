package convert_test

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"archive/zip"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/olm"
)

func ExampleFromICalendar() {
	cal, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\n" +
		"UID:1\r\nSUMMARY:Review\r\nDTSTART:20240402T080000Z\r\nDURATION:PT1H\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	m, _, err := convert.FromICalendar(cal)
	if err != nil {
		fmt.Println(err)
		return
	}
	subject, _ := m.Subject()
	fmt.Println(m.Class(), subject)
	// Output: IPM.Schedule.Meeting.Request Review
}

func ExampleFromICalendarAll() {
	cal, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nSUMMARY:A\r\nDTSTART:20240402T080000Z\r\n" +
		"END:VEVENT\r\nBEGIN:VTODO\r\nUID:2\r\nSUMMARY:B\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	items, err := convert.FromICalendarAll(cal)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, x := range items {
		fmt.Println(x.Item.Class())
	}
	// Output:
	// IPM.Appointment
	// IPM.Task
}

func ExampleFromVCard() {
	file, err := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann Ames\r\nTEL;TYPE=work:+1 555 0100\r\nEND:VCARD\r\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	m, _, err := convert.FromVCard(file.Cards()[0])
	if err != nil {
		fmt.Println(err)
		return
	}
	c, _ := m.Contact()
	fmt.Println(c.DisplayName, c.Phones[0].Number)
	// Output: Ann Ames +1 555 0100
}

func ExampleToVCard() {
	m := mapi.NewDistributionList("Crew", []mapi.ListMember{{Name: "Ann", AddressType: "SMTP", Address: "ann@example.com"}})
	file, _, err := convert.ToVCard(m, convert.WithVCardVersion(contact.Version40))
	if err != nil {
		fmt.Println(err)
		return
	}
	var out bytes.Buffer
	if _, err := file.WriteTo(&out); err != nil {
		fmt.Println(err)
		return
	}
	_, _ = os.Stdout.WriteString(strings.ReplaceAll(out.String(), "\r", ""))
	// Output:
	// BEGIN:VCARD
	// VERSION:4.0
	// KIND:group
	// FN:Crew
	// MEMBER:mailto:ann@example.com
	// END:VCARD
}

// archiveWith makes an archive of one record.
func archiveWith(path, records string) (*olm.Archive, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create(path)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write([]byte(records)); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return olm.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
}

func ExampleOLMToICalendar() {
	a, err := archiveWith("Local/Tasks/Tasks.xml", "<tasks><task><OPFTaskCopyName>File the report</OPFTaskCopyName></task></tasks>")
	if err != nil {
		fmt.Println(err)
		return
	}
	for it, err := range a.Messages() {
		if err != nil {
			fmt.Println(err)
			return
		}
		cal, _, err := convert.OLMToICalendar(it)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(cal.Todos()[0].Summary())
	}
	// Output: File the report
}

func ExampleOLMToVCard() {
	a, err := archiveWith("Local/Address Book/Contacts.xml",
		"<contacts><contact><OPFContactCopyDisplayName>Ann Ames</OPFContactCopyDisplayName></contact></contacts>")
	if err != nil {
		fmt.Println(err)
		return
	}
	for it, err := range a.Messages() {
		if err != nil {
			fmt.Println(err)
			return
		}
		file, _, err := convert.OLMToVCard(it)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(file.Cards()[0].FormattedName())
	}
	// Output: Ann Ames
}
