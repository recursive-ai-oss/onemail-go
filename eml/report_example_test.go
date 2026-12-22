package eml_test

import (
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onemail/eml"
)

var bounce = []byte(strings.Join([]string{
	"Content-Type: multipart/report; report-type=delivery-status; boundary=b",
	"",
	"--b",
	"Content-Type: text/plain",
	"",
	"Your message could not be delivered.",
	"--b",
	"Content-Type: message/delivery-status",
	"",
	"Reporting-MTA: dns; mx.example.org",
	"",
	"Final-Recipient: rfc822; nobody@example.net",
	"Action: failed",
	"Status: 5.1.1",
	"--b--",
	"",
}, "\r\n"))

func ExampleFindReport() {
	m, err := eml.Parse(bounce)
	if err != nil {
		log.Fatal(err)
	}
	report, ok := eml.FindReport(m.Root)
	if !ok {
		return
	}
	status, err := report.DeliveryStatus()
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range status.Recipients {
		to, _ := r.FinalRecipient()
		code, _ := r.Status()
		fmt.Println(to.Address(), r.Action(), code)
	}
	// Output: nobody@example.net failed 5.1.1
}

func ExampleReportDraft() {
	receipt, err := eml.NotificationDraft{
		FinalRecipient:    "reader@example.com",
		OriginalMessageID: "lunch@example.net",
		Disposition: eml.Disposition{ActionMode: "manual-action", SendingMode: "mdn-sent-manually",
			Type: "displayed"},
	}.Notification()
	if err != nil {
		log.Fatal(err)
	}
	draft := eml.ReportDraft{Text: "Your message was displayed.", Content: receipt}
	entity, err := draft.Entity()
	if err != nil {
		log.Fatal(err)
	}
	m := eml.NewMessage(entity)
	if err := m.Root.Header.Set("Subject", "Read: Lunch"); err != nil {
		log.Fatal(err)
	}
	report, _ := eml.ReportOf(m.Root)
	fmt.Println(report.Kind)
	fmt.Print(strings.ReplaceAll(string(receipt.Body()), "\r\n", "\n"))
	// Output:
	// disposition-notification
	// Final-Recipient: rfc822; reader@example.com
	// Original-Message-ID: <lunch@example.net>
	// Disposition: manual-action/mdn-sent-manually; displayed
}

func ExampleMHTML_Resolve() {
	page := eml.MHTMLDraft{
		HTML:     `<img src="logo.png">`,
		Location: "http://example.com/a/page.html",
		Resources: []eml.MHTMLResource{{ContentType: "image/png",
			Location: "http://example.com/a/logo.png"}},
	}
	m, err := page.Message()
	if err != nil {
		log.Fatal(err)
	}
	view, ok := eml.FindMHTML(m.Root)
	if !ok {
		return
	}
	if r, ok := view.Resolve("logo.png", ""); ok {
		fmt.Println(r.MediaType, r.AbsoluteLocation)
	}
	// Output: image/png http://example.com/a/logo.png
}
