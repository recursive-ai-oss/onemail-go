package contentline_test

import (
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/contentline"
)

func ExampleParse() {
	doc, _ := contentline.Parse([]byte("BEGIN:VCALENDAR\r\nX-NOTE:keep  me\r\nEND:VCALENDAR\r\n"))
	cal := doc.Root.Components("VCALENDAR")[0]
	_, _ = cal.Set("VERSION", "2.0")
	// The new line ends as the others do, with CRLF.
	fmt.Print(strings.ReplaceAll(string(doc.Encode()), "\r", ""))
	// Output:
	// BEGIN:VCALENDAR
	// X-NOTE:keep  me
	// VERSION:2.0
	// END:VCALENDAR
}

func ExampleNewReader() {
	r := contentline.NewReader([]byte("g.EMAIL;TYPE=work:a@exam\r\n ple.com\r\n"))
	for line := range r.Lines() {
		fmt.Printf("%s %s %s %v\n", line.Group, line.Name, line.Value, line.Params()[0].Values)
	}
	// Output:
	// g EMAIL a@example.com [work]
}

func ExampleDocument_JSON() {
	doc, _ := contentline.Parse([]byte("BEGIN:VEVENT\r\nDTSTART:20260301T090000Z\r\nEND:VEVENT\r\n"))
	json, losses := doc.JSON()
	fmt.Println(string(json), len(losses))
	// Output:
	// ["vevent",[["dtstart",{},"date-time","2026-03-01T09:00:00Z"]],[]] 0
}

func ExampleDocument_XCard() {
	doc, _ := contentline.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann\r\nEND:VCARD\r\n"))
	xml, _ := doc.XCard()
	fmt.Println(string(xml))
	// Output:
	// <vcards xmlns="urn:ietf:params:xml:ns:vcard-4.0"><vcard><fn><text>Ann</text></fn></vcard></vcards>
}

func ExampleFromJSON() {
	doc, err := contentline.FromJSON([]byte(`["vcard",[["version",{},"text","4.0"],["fn",{},"text","Ann, B"]]]`))
	if err != nil {
		fmt.Println(err)
	}
	fmt.Printf("%q\n", doc.Encode())
	// Output:
	// "BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann\\, B\r\nEND:VCARD\r\n"
}

func ExampleFromXML() {
	doc, _ := contentline.FromXML([]byte(`<icalendar xmlns="urn:ietf:params:xml:ns:icalendar-2.0"><vcalendar><properties><version><text>2.0</text></version></properties></vcalendar></icalendar>`))
	fmt.Printf("%q\n", doc.Encode())
	// Output:
	// "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nEND:VCALENDAR\r\n"
}
