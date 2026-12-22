package compose_test

import (
	"fmt"
	"log"
	"time"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

func original() item.Item {
	m, err := eml.Parse([]byte("From: Ann <ann@x.example>\r\nTo: me@y.example\r\nSubject: Lunch\r\n" +
		"Date: Mon, 4 Mar 2024 09:00:00 +0100\r\nMessage-ID: <p@x.example>\r\n\r\nNoon?\r\n"))
	if err != nil {
		log.Fatal(err)
	}
	return m
}

func ExampleReply() {
	res, err := compose.Reply(original(), compose.WithFrom(item.Address{Addr: "me@y.example"}),
		compose.WithText("Yes."))
	if err != nil {
		log.Fatal(err)
	}
	body, err := res.Message.TextBody()
	if err != nil {
		log.Fatal(err)
	}
	text, err := body.Text()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Subject, res.To[0].Addr, res.Message.InReplyTo())
	fmt.Printf("%q\n", text)
	// Output:
	// Re: Lunch ann@x.example [p@x.example]
	// "Yes.\r\n\r\nOn Mon, 4 Mar 2024 09:00:00 +0100, Ann <ann@x.example> wrote:\r\n> Noon?\r\n"
}

func ExampleForward() {
	res, err := compose.Forward(original(), compose.AsAttachment())
	if err != nil {
		log.Fatal(err)
	}
	// A forward has no recipients of its own.
	if err := res.Message.Root.Header.SetAddresses("To", eml.Address{Addr: "bob@y.example"}); err != nil {
		log.Fatal(err)
	}
	attached, err := res.Message.Attachments()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Subject, attached[0].FileName, attached[0].ContentType)
	// Output: Fwd: Lunch Lunch.eml message/rfc822
}

func ExampleNew() {
	m, err := compose.New(eml.Draft{
		From:    []eml.Address{{Addr: "me@y.example"}},
		To:      []eml.Address{{Name: "Ann", Addr: "ann@x.example"}},
		Subject: "Lunch",
		Text:    "Noon?",
		Date:    time.Date(2024, 3, 4, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(m.Root.Header.Get("To"))
	// Output: Ann <ann@x.example>
}

func ExampleStripPrefixes() {
	fmt.Println(compose.StripPrefixes("AW: Re[2]: Fwd: minutes"))
	// Output: minutes
}
