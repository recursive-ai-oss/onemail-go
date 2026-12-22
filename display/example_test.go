package display_test

import (
	"fmt"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
)

func ExampleSanitize() {
	r := display.Sanitize(`<p onclick="steal()">Hi <img src="https://tracker.example/o.gif" width="1"></p><script>x()</script>`)
	fmt.Println(r.HTML[len(r.HTML)-len(`<div class="omx"><p>Hi <img width="1" referrerpolicy="no-referrer"></p></div></div>`):])
	fmt.Println(r.References[0].URL, r.References[0].Outcome)
	fmt.Println(r.Tracking[0].Reasons)
	// Output:
	// <div class="omx"><p>Hi <img width="1" referrerpolicy="no-referrer"></p></div></div>
	// https://tracker.example/o.gif blocked
	// [tiny-size known-pattern]
}

func ExampleRender() {
	m, err := eml.Parse([]byte("Subject: Lunch\r\nFrom: ann@example.com\r\n\r\nSee http://example.com/menu.\r\n"))
	if err != nil {
		panic(err)
	}
	v, err := display.Render(m, display.WithoutHeader())
	if err != nil {
		panic(err)
	}
	fmt.Println(v.UsedTextBody, v.References[0].Kind, v.References[0].URL)
	// Output: true link http://example.com/menu
}

func ExampleBestBody() {
	m, _ := eml.Parse([]byte("Content-Type: text/html\r\n\r\n<p>Hello</p>"))
	body, err := display.BestBody(m)
	fmt.Println(body.Kind == display.HTMLBody, body.Text, err)
	// Output: true <p>Hello</p> <nil>
}

func ExampleCards() {
	m, _ := eml.Parse([]byte("Content-Type: text/calendar; method=REQUEST\r\n\r\n" +
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\n" +
		"DTSTART:20261130T140000Z\r\nDTEND:20261130T150000Z\r\nSUMMARY:Planning\r\nRRULE:FREQ=WEEKLY;COUNT=2\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"))
	cards, err := display.Cards(m)
	if err != nil {
		panic(err)
	}
	fmt.Print(cards[0].Text())
	// Output:
	// Invitation
	// Planning
	// When: Mon, 30 Nov 2026 14:00–15:00 (UTC)
	// Repeats: Weekly on Monday, 2 times
	// Next: Mon, 30 Nov 2026 14:00–15:00 (UTC); Mon, 7 Dec 2026 14:00–15:00 (UTC)
}

func ExampleCalendarCards() {
	c, _ := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nSUMMARY:Offsite\r\n" +
		"DTSTART;VALUE=DATE:20261214\r\nDTEND;VALUE=DATE:20261217\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	for _, card := range display.CalendarCards(c) {
		fmt.Println(card.Action, "|", card.Summary, "|", card.When)
	}
	// Output: Event | Offsite | All day, Mon, 14 Dec 2026 to Wed, 16 Dec 2026
}

func ExampleText() {
	fmt.Println(display.Text(`<h1>News</h1><ul><li>One<li>Two <a href="https://example.com/2">here</a></ul>` +
		`<blockquote><p>Earlier</p></blockquote>`).Text)
	// Output:
	// News
	//
	// * One
	// * Two here <https://example.com/2>
	//
	// > Earlier
}

func ExampleFromText() {
	fmt.Println(display.FromText("> Lunch?\nYes, see www.example.com.", display.Fragment()).HTML)
	// Output: <blockquote type="cite"><p>Lunch?</p></blockquote><p>Yes, see <a href="http://www.example.com">www.example.com</a>.</p>
}

func ExampleEncodeFlowed() {
	wire := display.EncodeFlowed([]display.Paragraph{{QuoteDepth: 1, Text: "a paragraph long enough to wrap"}}, 20, false)
	fmt.Printf("%q\n", wire)
	fmt.Print(display.DecodeFlowed(wire, false))
	// Output:
	// "> a paragraph long \r\n> enough to wrap\r\n"
	// > a paragraph long enough to wrap
}
