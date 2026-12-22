package onemail_test

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"recursiveai.org/go/onemail"
	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

const message = "From: Ann <ann@x.example>\r\nTo: me@y.example\r\nSubject: Lunch\r\n" +
	"Date: Mon, 4 Mar 2024 09:00:00 +0100\r\nMessage-ID: <p@x.example>\r\n\r\nNoon?\r\n"

func ExampleParse() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	subject, _ := m.Subject()
	fmt.Println(m.From()[0].Addr, subject)
	// Output: ann@x.example Lunch
}

func ExampleOpen() {
	mbox := "From ann@x.example Mon Mar  4 09:00:00 2024\nSubject: one\n\n1\n\n" +
		"From ann@x.example Mon Mar  4 10:00:00 2024\nSubject: two\n\n2\n"
	// The same call reads a PST, an OLM archive or a single message; OpenFile
	// also reads Maildir directories.
	source, err := onemail.Open(strings.NewReader(mbox), int64(len(mbox)))
	if err != nil {
		log.Fatal(err)
	}
	defer source.Close()
	for m, err := range source.Items() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Println(source.Format(), subject)
	}
	// Output:
	// mbox one
	// mbox two
}

func ExampleConvert() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	// An Outlook message file, and what it holds in another form.
	var file bytes.Buffer
	report, err := onemail.Convert(&file, m, item.FormatMSG)
	if err != nil {
		log.Fatal(err)
	}
	for _, l := range report {
		if l.Kind != item.LossInternal {
			fmt.Println(l.Name, l.Kind, l.Reason)
		}
	}
	back, err := onemail.Parse(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	subject, _ := back.Subject()
	fmt.Println(subject)
	// Output:
	// Date approximated times are stored in UTC
	// Lunch
}

func ExampleReply() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	res, err := onemail.Reply(m, compose.WithFrom(item.Address{Addr: "me@y.example"}), compose.WithText("Yes."))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Subject, "to", res.To[0].Addr)
	// Output: Re: Lunch to ann@x.example
}

func ExampleForward() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	res, err := onemail.Forward(m, compose.AsAttachment())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Subject)
	// Output: Fwd: Lunch
}

// Sending needs a server, so this example is compiled and not run.
func ExampleSend() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	res, err := onemail.Reply(m, compose.WithFrom(item.Address{Addr: "me@y.example"}), compose.WithText("Yes."))
	if err != nil {
		log.Fatal(err)
	}
	_, err = onemail.Send(context.Background(), "smtp.y.example:587", res.Message,
		smtp.WithCredentials(credentials))
	if err != nil {
		log.Fatal(err)
	}
}

// credentials is what the server asks for; see the sasl package.
var credentials sasl.Credentials

func ExampleConvertStore() {
	dir, err := os.MkdirTemp("", "example")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, "message.eml")
	if err := os.WriteFile(source, []byte("Subject: Hello\r\n\r\nHi.\r\n"), 0o600); err != nil {
		panic(err)
	}
	report, err := onemail.ConvertStore(context.Background(), source, filepath.Join(dir, "out.pst"), item.FormatPST)
	if err != nil {
		panic(err)
	}
	fmt.Println(report.Written, "written")
	// Output: 1 written
}

func ExampleReplyAll() {
	m, err := onemail.Parse([]byte(message))
	if err != nil {
		log.Fatal(err)
	}
	res, err := onemail.ReplyAll(m, compose.WithText("Yes."))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Subject, "to", len(res.To))
	// Output: Re: Lunch to 2
}

func ExampleCards() {
	invitation := "From: ann@x.example\r\nContent-Type: text/calendar; method=REQUEST\r\n\r\n" +
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1\r\n" +
		"DTSTART:20240304T090000Z\r\nSUMMARY:Lunch\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	m, err := onemail.Parse([]byte(invitation))
	if err != nil {
		log.Fatal(err)
	}
	cards, err := onemail.Cards(m)
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range cards {
		fmt.Println(c.Action, c.Summary)
	}
	// Output: Invitation Lunch
}
