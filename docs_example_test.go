package onemail_test

// The samples of README.md and docs/. TestDocs checks that each Go block there
// is a run of lines of one of the examples of the repository.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/onemail"
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/dkim"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

// sandbox makes the files the samples name in a new directory, moves there and
// returns what undoes that.
func sandbox() func() {
	check := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	old, err := os.Getwd()
	check(err)
	dir, err := os.MkdirTemp("", "docs")
	check(err)
	check(os.Chdir(dir))
	mail := "From: Ann <ann@example.com>\r\nTo: bob@example.org\r\nSubject: Lunch\r\n" +
		"Date: Mon, 4 Mar 2024 09:00:00 +0100\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\nNoon?\r\n" +
		"--b\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=menu.txt\r\n\r\n" +
		"Soup\r\n--b--\r\n"
	check(os.WriteFile("message.eml", []byte(mail), 0o600))
	check(os.WriteFile("mail.mbox", []byte("From ann@example.com Mon Mar  4 09:00:00 2024\n"+
		"From: ann@example.com\nSubject: Minutes\n\nAttached.\n\n"), 0o600))
	_, err = onemail.ConvertStore(context.Background(), "mail.mbox", "archive.pst", item.FormatPST)
	check(err)
	data, err := os.ReadFile("archive.pst")
	check(err)
	clear(data[:512])
	check(os.WriteFile("damaged.pst", data, 0o600))
	return func() {
		check(os.Chdir(old))
		check(os.RemoveAll(dir))
	}
}

func Example_readme() {
	defer sandbox()()

	// A PST, an OLM archive, an mbox, a Maildir or a single .eml or .msg file.
	source, err := onemail.OpenFile("archive.pst")
	if err != nil {
		log.Fatal(err)
	}
	defer source.Close()
	for m, err := range source.Items() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Println(subject)

		page, err := display.Render(m) // HTML that is safe to show
		if err != nil {
			log.Fatal(err)
		}
		var outlook bytes.Buffer // the same item as an Outlook .msg file
		if _, err := onemail.Convert(&outlook, m, item.FormatMSG); err != nil {
			log.Fatal(err)
		}
		fmt.Println(len(page.HTML) > 0, outlook.Len() > 0)
	}
	// Output:
	// Minutes
	// true true
}

func Example_openAnything() {
	defer sandbox()()

	source, err := onemail.OpenFile("message.eml")
	if err != nil {
		log.Fatal(err) // errors.Is(err, onemail.ErrUnsupportedFormat) for what it cannot read
	}
	defer source.Close()
	fmt.Println(source.Format(), source.IsStore())
	for m, err := range source.Items() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Println(m.Kind(), subject, m.From()[0].Addr)
		for _, d := range m.Defects() {
			fmt.Println("repaired or doubtful:", d)
		}
		// What only one format has is on that format's own type.
		if message, ok := m.(*eml.Message); ok {
			fmt.Println(message.Root.Header.Get("MIME-Version"))
		}
	}
	// Output:
	// eml false
	// message Lunch ann@example.com
	// 1.0
}

func Example_readMessage() {
	defer sandbox()()

	data, err := os.ReadFile("message.eml")
	if err != nil {
		log.Fatal(err)
	}
	m, err := eml.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	body, err := m.TextBody() // nil when there is none; see also HTMLBody
	if err != nil || body == nil {
		log.Fatal("no text body: ", err)
	}
	text, err := body.Text()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(text)

	attachments, err := m.Attachments()
	if err != nil {
		log.Fatal(err)
	}
	for i, a := range attachments {
		// The sender chose a.FileName: never use it as a path.
		name := fmt.Sprintf("attachment-%d", i+1)
		in, err := a.Content.Open()
		if err != nil {
			log.Fatal(err)
		}
		out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		n, err := io.Copy(out, in)
		if err := errors.Join(err, in.Close(), out.Close()); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s was %q, %d bytes\n", name, a.FileName, n)
	}

	// Change one field; every other byte stays as it was.
	if err := m.Root.Header.Set("Subject", "Lunch moved"); err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := m.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
	fmt.Println(out.Len() == len(data)+len(" moved"))
	// Output:
	// Noon?
	// attachment-1 was "menu.txt", 4 bytes
	// true
}

func Example_mailboxes() {
	defer sandbox()()

	in, err := mbox.Open("mail.mbox")
	if err != nil {
		log.Fatal(err)
	}
	defer in.Close()
	if err := os.MkdirAll("Maildir", 0o700); err != nil {
		log.Fatal(err)
	}
	mail, err := maildir.OpenStore("Maildir")
	if err != nil {
		log.Fatal(err)
	}
	inbox, err := mail.CreateFolder("")
	if err != nil {
		log.Fatal(err)
	}
	for m, err := range in.Messages() {
		if err != nil {
			log.Fatal(err)
		}
		raw, err := m.Raw()
		if err != nil {
			log.Fatal(err)
		}
		delivered, err := inbox.Deliver(bytes.NewReader(raw), m.Flags)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.Envelope.Sender, len(raw) > 0, delivered.Path != "")
	}
	// Output: ann@example.com true true
}

func Example_pst() {
	defer sandbox()()

	store, err := pst.Open("archive.pst")
	if err != nil {
		log.Fatal(err)
	}
	for _, folder := range store.Folders() {
		for m, err := range folder.Messages() {
			if err != nil {
				log.Fatal(err)
			}
			subject, _ := m.Subject()
			fmt.Println(folder.Name, "|", subject)
		}
	}
	if err := store.Close(); err != nil {
		log.Fatal(err)
	}

	// Change the file in place. Nothing is its state until Commit, which leaves
	// the old state or the new one if the process or the power fails.
	editor, err := pst.OpenEditor("archive.pst")
	if err != nil {
		log.Fatal(err) // a file that is not safe to edit is refused
	}
	defer editor.Close()
	for _, id := range editor.Folders() {
		folder, err := editor.Folder(id)
		if err != nil {
			log.Fatal(err)
		}
		if folder.Name != "Top of Personal Folders" {
			continue
		}
		notes, err := editor.CreateFolder(id, "Notes", "")
		if err != nil {
			log.Fatal(err)
		}
		note := mapi.NewMessage()
		note.Props.Add(mapi.String(mapi.PidTagSubject, "Added later"))
		if _, err := editor.AddMessage(notes, note); err != nil {
			log.Fatal(err)
		}
	}
	if err := editor.Commit(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("committed")
	// Output:
	// Top of Personal Folders | Minutes
	// committed
}

func Example_write() {
	draft := eml.Draft{
		From:    []eml.Address{{Name: "Ann", Addr: "ann@example.com"}},
		To:      []eml.Address{{Addr: "bob@example.org"}},
		Subject: "Menu",
		Text:    "The menu is attached.",
		HTML:    "<p>The menu is <b>attached</b>.</p>",
		Attachments: []eml.Attachment{
			{FileName: "menu.txt", ContentType: "text/plain", Content: item.Bytes([]byte("Soup\r\n"))},
		},
	}
	msg, err := draft.Message()
	if err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer // or a file, or a connection
	if _, err := msg.WriteTo(&out); err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.Contains(out.String(), "multipart/mixed"))
	// Output: true
}

func Example_send() {
	address, config, stop := smtpServer()
	defer stop()
	password := "secret"
	msg, err := eml.Parse([]byte("From: ann@example.com\r\nTo: bob@example.org\r\nSubject: Lunch\r\n\r\nNoon?\r\n"))
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	// address is "host:port", such as "mail.example.com:587".
	result, err := onemail.Send(ctx, address, msg,
		smtp.WithCredentials(sasl.Credentials{Username: "ann", Password: password}),
		smtp.WithTLSConfig(config)) // only for a private certificate authority
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Delivered(), result.Accepted())
	// Output: true [bob@example.org]
}

func Example_imap() {
	address, config, stop := imapServer()
	defer stop()
	password := "secret"
	ctx := context.Background()

	c, err := imap.Dial(ctx, address, // "mail.example.com" for port 143
		imap.WithCredentials(sasl.Credentials{Username: "ann", Password: password}),
		imap.WithTLSConfig(config)) // only for a private certificate authority
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Select(ctx, "INBOX"); err != nil {
		log.Fatal(err)
	}
	for m, err := range c.Fetch(ctx, imap.SeqAll(), imap.FetchUID(), imap.FetchEnvelope()) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(m.UID, m.Envelope.Subject)
	}
	// Output: 4 Lunch
}

func Example_pop3() {
	address, config, stop := pop3Server()
	defer stop()
	password := "secret"
	ctx := context.Background()

	c, err := pop3.Dial(ctx, address, // "mail.example.com" for port 110
		pop3.WithCredentials(sasl.Credentials{Username: "ann", Password: password}),
		pop3.WithTLSConfig(config)) // only for a private certificate authority
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	entries, err := c.UIDL(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, e := range entries {
		m, err := c.Message(ctx, e.Number)
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Println(e.UID, subject)
	}
	// Output: a1 Lunch
}

func Example_reply() {
	defer sandbox()()

	source, err := onemail.OpenFile("message.eml") // or an item of any store
	if err != nil {
		log.Fatal(err)
	}
	defer source.Close() // the new message reads attachments from the original
	for original, err := range source.Items() {
		if err != nil {
			log.Fatal(err)
		}
		me := item.Address{Addr: "bob@example.org"}
		reply, err := onemail.Reply(original, compose.WithFrom(me), compose.WithText("Yes."))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(reply.Subject, "to", reply.To[0].Addr)

		forward, err := onemail.Forward(original, compose.WithFrom(me), compose.WithText("FYI."))
		if err != nil {
			log.Fatal(err)
		}
		// A forward has no recipients until you add them.
		if err := forward.Message.Root.Header.SetAddresses("To", eml.Address{Addr: "cy@example.net"}); err != nil {
			log.Fatal(err)
		}
		fmt.Println(forward.Subject)
	}
	// Output:
	// Re: Lunch to ann@example.com
	// Fwd: Lunch
}

func Example_convert() {
	defer sandbox()()

	source, err := onemail.OpenFile("message.eml")
	if err != nil {
		log.Fatal(err)
	}
	defer source.Close()
	for m, err := range source.Items() {
		if err != nil {
			log.Fatal(err)
		}
		var file bytes.Buffer
		report, err := onemail.Convert(&file, m, item.FormatMSG)
		if err != nil {
			log.Fatal(err)
		}
		for _, loss := range report {
			if loss.Kind != item.LossInternal { // bookkeeping, not content
				fmt.Println(loss.Name, loss.Kind, loss.Reason)
			}
		}
	}

	// A whole store, folder by folder, into a new one.
	report, err := onemail.ConvertStore(context.Background(), "mail.mbox", "new.pst", item.FormatPST,
		convert.WithProgress(func(r convert.StoreResult) {}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Written, "written,", report.Skipped, "skipped,", report.WithContentLoss, "with losses")
	// Output:
	// Date approximated times are stored in UTC
	// 1 written, 0 skipped, 0 with losses
}

func Example_display() {
	// One body of HTML, from anywhere.
	r := display.Sanitize(`<p onclick="steal()">Hi <img src="https://tracker.example/o.gif"></p><script>x()</script>`)
	fmt.Println(strings.Contains(r.HTML, "steal"), strings.Contains(r.HTML, "script"))
	for _, ref := range r.References {
		fmt.Println(ref.URL, ref.Outcome)
	}

	// A whole message: header block, best body, inline images, attachment list.
	m, err := eml.Parse([]byte("Subject: Lunch\r\nContent-Type: text/html\r\n\r\n<p>Noon?</p>"))
	if err != nil {
		log.Fatal(err)
	}
	view, err := display.Render(m)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.Contains(view.HTML, "Noon?"))
	// Output:
	// false false
	// https://tracker.example/o.gif blocked
	// true
}

func Example_calendarAndContacts() {
	cal, err := calendar.Parse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:1\r\n" +
		"SUMMARY:Stand-up\r\nDTSTART:20260105T090000Z\r\nDURATION:PT15M\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=3\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		log.Fatal(err)
	}
	for o := range cal.Expand().All() {
		fmt.Println(o.StartUTC.Format(time.DateTime))
	}

	cards, err := contact.Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\nFN:Ann Lee\r\n" +
		"EMAIL:ann@example.com\r\nEND:VCARD\r\n"))
	if err != nil {
		log.Fatal(err)
	}
	for _, card := range cards.Cards() {
		fmt.Println(card.FormattedName(), card.Emails()[0].Value)
	}
	// Output:
	// 2026-01-05 09:00:00
	// 2026-01-12 09:00:00
	// 2026-01-19 09:00:00
	// Ann Lee ann@example.com
}

func Example_dkim() {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	record, err := dkim.NewKeyRecord(key.Public())
	if err != nil {
		log.Fatal(err)
	}
	records := dkim.NewTable() // stands in for DNS
	records.Add("sel._domainkey.example.com", record.String())
	message := []byte("From: ann@example.com\r\nSubject: Lunch\r\n\r\nNoon?\r\n")

	signer, err := dkim.NewSigner("example.com", "sel", key)
	if err != nil {
		log.Fatal(err)
	}
	signed, err := signer.Sign(message)
	if err != nil {
		log.Fatal(err)
	}
	// Leave WithResolver out to ask the system's name servers.
	results, err := dkim.Verify(context.Background(), signed, dkim.WithResolver(records))
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Println(r.Status, r.Domain, r.Alignment("ann@example.com"))
	}
	// Output: pass example.com exact
}

func Example_recover() {
	defer sandbox()()

	r, err := pst.OpenRecovery("damaged.pst", pst.WithForensic())
	if err != nil {
		log.Fatal(err)
	}
	defer r.Close() // the file is never written to
	for it, err := range r.Items() {
		if err != nil {
			log.Fatal(err)
		}
		subject, _ := it.Message.Subject()
		fmt.Println(it.Status, subject)
	}
	report, err := r.RepairTo("repaired.pst")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Written, "written,", report.Failed, "failed")
	// Output:
	// orphaned Minutes
	// 1 written, 0 failed
}

func Example_damaged() {
	for _, raw := range []string{
		// The closing boundary never comes.
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\nhello\r\n",
		// A multipart without a boundary stays one part.
		"Content-Type: multipart/mixed\r\n\r\nhello\r\n",
		// Raw 8-bit bytes in a header: UTF-8 if valid, else Windows-1252.
		"Subject: caf\xe9\r\n\r\n",
		// The header block ends at the first line that is not a field.
		"Subject : x\r\nno colon here\r\n",
	} {
		m, err := eml.Parse([]byte(raw))
		if err != nil {
			log.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := m.WriteTo(&out); err != nil {
			log.Fatal(err)
		}
		subject, _ := m.Subject()
		fmt.Printf("%q unchanged=%v\n", subject, out.String() == raw)
		seen := map[item.Code]bool{}
		for _, d := range m.Defects() {
			if !seen[d.Code] {
				fmt.Println(" ", d.Code)
				seen[d.Code] = true
			}
		}
	}
	// Output:
	// "" unchanged=true
	//   missing-final-boundary
	// "" unchanged=true
	//   multipart-without-boundary
	// "café" unchanged=true
	//   ambiguous-eight-bit-header
	// "x" unchanged=true
	//   whitespace-before-header-colon
	//   missing-header-body-separator
}

func Example_decodeDefects() {
	m, err := eml.Parse([]byte("Content-Transfer-Encoding: base64\r\n\r\nSG*k="))
	if err != nil {
		log.Fatal(err)
	}
	var content bytes.Buffer
	defects, err := m.Root.Decode(&content)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%q\n", content.String())
	for _, d := range defects {
		fmt.Println(d.Code)
	}
	// Output:
	// "Hi"
	// invalid-base64-character
}

func Example_limits() {
	data := []byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\n\r\none\r\n--b\r\n\r\ntwo\r\n--b--\r\n")
	// A zero field keeps the default; a negative one removes the limit.
	m, err := eml.Parse(data, eml.WithLimits(eml.Limits{MaxEntities: 2, MaxDepth: 8}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(m.Root.Parts()), m.Defects()[0].Code)
	// Output: 1 entity-limit-exceeded
}

func Example_injection() {
	var h eml.Header
	err := h.Set("Subject", "Hello\r\nBcc: eve@example.net")
	fmt.Println(err)
	// Output: eml: invalid header field
}
