package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/contact"
	"recursiveai.org/go/onemail/contentline"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/tnef"
)

// cannotHold says why a target format cannot take an item: a contact as
// iCalendar, a message as a card, or a conversion this build does not have.
type cannotHold string

func (e cannotHold) Error() string { return string(e) }

// mimeOf gives the item as a MIME message: the stored bytes where the source
// has them, else a message made from the item.
func mimeOf(e *entry) (func(io.Writer) error, error) {
	if e.raw != nil {
		return func(w io.Writer) error {
			r, err := e.raw()
			if err != nil {
				return err
			}
			defer r.Close()
			_, err = io.Copy(w, r)
			return err
		}, nil
	}
	var m *eml.Message
	var err error
	switch it := e.item.(type) {
	case *eml.Message:
		m = it
	case *mapi.Message:
		m, _, err = convert.ToMIME(it)
	case *olm.Item:
		if source, ok := it.MIMESource(); ok {
			return func(w io.Writer) error { _, err := io.WriteString(w, source); return err }, nil
		}
		m, err = draftOf(it)
	default:
		return nil, cannotHold("not a message")
	}
	if err != nil {
		return nil, err
	}
	return func(w io.Writer) error { _, err := m.WriteTo(w); return err }, nil
}

// draftOf makes a message from what every item can tell.
func draftOf(it item.Item) (*eml.Message, error) {
	list := func(a []item.Address) []eml.Address {
		var out []eml.Address
		for _, x := range a {
			out = append(out, eml.Address{Name: x.Name, Addr: x.Addr})
		}
		return out
	}
	n := 0
	d := eml.Draft{Boundary: func() string { n++; return fmt.Sprintf("onemail-%d", n) }, From: list(it.From()), To: list(it.To()), Cc: list(it.Cc()), Bcc: list(it.Bcc()),
		ReplyTo: list(it.ReplyTo()), MessageID: it.MessageID(), InReplyTo: it.InReplyTo(), References: it.References()}
	d.Subject, _ = it.Subject()
	if date, ok := it.Sent(); ok {
		d.Date = date.Time
	}
	for _, b := range []struct {
		read func() (*item.Body, error)
		to   *string
	}{{it.TextBody, &d.Text}, {it.HTMLBody, &d.HTML}} {
		body, err := b.read()
		if err != nil {
			return nil, err
		}
		if body != nil {
			if *b.to, err = body.Text(); err != nil {
				return nil, err
			}
		}
	}
	attachments, err := it.Attachments()
	if err != nil {
		return nil, err
	}
	for _, a := range attachments {
		if a.Content == nil {
			continue
		}
		d.Attachments = append(d.Attachments, eml.Attachment{FileName: a.FileName, ContentType: a.ContentType,
			ContentID: a.ContentID, Inline: a.Inline, Content: a.Content})
	}
	// A new message needs a sender, a recipient, a date and an identifier. A
	// stored item may have none of them, and then none is made up.
	var absent []string
	if len(d.From) == 0 {
		d.From, absent = []eml.Address{{Addr: "unknown@invalid"}}, append(absent, "From")
	}
	if len(d.To)+len(d.Cc)+len(d.Bcc) == 0 {
		d.To, absent = []eml.Address{{Addr: "unknown@invalid"}}, append(absent, "To")
	}
	if d.Date.IsZero() {
		d.Date, absent = time.Unix(0, 0).UTC(), append(absent, "Date")
	}
	if d.MessageID == "" {
		d.MessageID, absent = "none@invalid", append(absent, "Message-ID")
	}
	m, err := d.Message()
	if err != nil {
		return nil, err
	}
	for _, name := range absent {
		m.Root.Header.Del(name)
	}
	return m, nil
}

// mapiOf gives the item as an Outlook message.
func mapiOf(e *entry) (*mapi.Message, error) {
	var out *mapi.Message
	var err error
	switch it := e.item.(type) {
	case *mapi.Message:
		return it, nil
	case *eml.Message:
		out, _, err = convert.FromMIME(it)
	case *calendar.Component:
		out, _, err = convert.FromICalendar(calendar.FromDocument(e.document))
	case *contact.Card:
		out, _, err = convert.FromVCard(it)
	case *olm.Item:
		// A record goes through its own exchange form: a message as MIME,
		// the other kinds as iCalendar or vCard.
		switch it.Kind() {
		case item.KindMessage:
			write, err := mimeOf(e)
			if err != nil {
				return nil, err
			}
			var b bytes.Buffer
			if err := write(&b); err != nil {
				return nil, err
			}
			m, err := eml.Parse(b.Bytes())
			if err != nil {
				return nil, err
			}
			out, _, err = convert.FromMIME(m)
			return out, err
		case item.KindContact, item.KindDistributionList:
			file, _, err := convert.OLMToVCard(it)
			if err != nil {
				return nil, err
			}
			if cards := file.Cards(); len(cards) > 0 {
				out, _, err = convert.FromVCard(cards[0])
				return out, err
			}
		default:
			cal, _, err := convert.OLMToICalendar(it)
			if err != nil {
				return nil, err
			}
			if len(cal.Items()) > 0 {
				out, _, err = convert.FromICalendar(cal)
				return out, err
			}
		}
	}
	if out == nil && err == nil {
		err = cannotHold("this item has no Outlook form")
	}
	return out, err
}

// itemDocument gives an item as an iCalendar or vCard document: card selects
// which.
func itemDocument(it item.Item, card bool) (*contentline.Document, error) {
	if card {
		var file *contact.File
		var err error
		switch x := it.(type) {
		case *mapi.Message:
			file, _, err = convert.ToVCard(x)
		case *olm.Item:
			file, _, err = convert.OLMToVCard(x)
		}
		if err != nil {
			return nil, err
		}
		if file != nil && len(file.Cards()) > 0 {
			return file.Document(), nil
		}
		return nil, cannotHold("no vCard form of this item")
	}
	var cal *calendar.Calendar
	var err error
	switch x := it.(type) {
	case *mapi.Message:
		cal, err = convert.CalendarOf(x)
	case *olm.Item:
		cal, _, err = convert.OLMToICalendar(x)
	}
	if err != nil {
		return nil, err
	}
	if cal != nil && len(cal.Items()) > 0 {
		return cal.Document(), nil
	}
	return nil, cannotHold("no iCalendar form of this item")
}

// The conversions of single items. Each target names how it is made.
var targets = map[string]bool{
	"eml": true, "mbox": true, "maildir": true, "emlx": true, "msg": true, "pst": true, "tnef": true,
	"ics": true, "jcal": true, "xcal": true, "vcf": true, "jcard": true, "xcard": true,
}

// writeContent writes a whole calendar or card file in a target form.
func writeContent(path, to string, doc *contentline.Document) error {
	var data []byte
	switch to {
	case "ics", "vcf":
		data = doc.Encode()
	case "jcal", "jcard":
		data, _ = doc.JSON()
	case "xcal":
		data, _ = doc.XCal()
	case "xcard":
		data, _ = doc.XCard()
	}
	return createFile(path, func(w io.Writer) error { _, err := w.Write(data); return err })
}

// writeItem writes one item to a new file or, for maildir, a new mailbox.
func writeItem(e *entry, path, to string) error {
	switch to {
	case "eml", "mbox", "maildir", "emlx":
		write, err := mimeOf(e)
		if err != nil {
			return err
		}
		switch to {
		case "eml":
			return createFile(path, write)
		case "mbox":
			return createFile(path, func(w io.Writer) error {
				var b bytes.Buffer
				if err := write(&b); err != nil {
					return err
				}
				m := mbox.NewWriter(w)
				return errors.Join(m.WriteMessage(&b, "", e.received), m.Close())
			})
		case "emlx":
			return createFile(path, func(w io.Writer) error {
				var b bytes.Buffer
				if err := write(&b); err != nil {
					return err
				}
				return emlx.Write(w, b.Bytes(), emlx.Info{Flags: e.flags, DateReceived: e.received})
			})
		default:
			if err := outputDirectory("", path); err != nil {
				return err
			}
			s, err := maildir.NewStore(maildir.Dir(path))
			if err != nil {
				return err
			}
			return deliver(s, "", e, write)
		}
	case "msg", "tnef":
		m, err := mapiOf(e)
		if err != nil {
			return err
		}
		return createFile(path, func(w io.Writer) error {
			if to == "msg" {
				_, err := msg.Write(w, m)
				return err
			}
			_, err := tnef.Write(w, m)
			return err
		})
	case "pst":
		m, err := mapiOf(e)
		if err != nil {
			return err
		}
		return writePST(path, m)
	}
	doc, err := itemDocument(e.item, to == "vcf" || to == "jcard" || to == "xcard")
	if err != nil {
		return err
	}
	return writeContent(path, to, doc)
}

func writePST(path string, m *mapi.Message) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	// Create refuses a file that exists.
	b, err := pst.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, b.Close())
		if err != nil {
			os.Remove(path)
		}
	}()
	inbox, err := b.IPMSubtree().GetOrCreateFolder("Inbox", "IPF.Note")
	if err != nil {
		return err
	}
	if _, err := inbox.AddMessage(m); err != nil {
		return err
	}
	_, err = b.Complete()
	return err
}

// deliver adds a message to a folder of a Maildir, "" being the inbox.
func deliver(s *maildir.Store, folder string, e *entry, write func(io.Writer) error) error {
	f, ok := s.Folder(folder)
	if !ok {
		var err error
		if f, err = s.CreateFolder(folder); err != nil {
			return err
		}
	}
	var b bytes.Buffer
	if err := write(&b); err != nil {
		return err
	}
	_, err := f.Deliver(&b, e.flags)
	return err
}

func convertCommand(args []string, w, stderr io.Writer) error {
	var to string
	var o storeOptions
	var asJSON bool
	rest, err := flags{"--to": &to, "--format": &to, "--folder": &o.folder, "--no-other-items": &o.noOther, "--json": &asJSON,
		"--since": &o.since, "--before": &o.before, "--add-to-existing": &o.add, "--mbox-variant": &o.variant,
		"--progress": &o.progress}.parse(args)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		return usagef("convert needs an input and an output")
	}
	input, output := rest[0], rest[1]
	if to == "" {
		to = strings.ToLower(strings.TrimPrefix(filepath.Ext(output), "."))
		if !targets[to] || to == "maildir" || to == "emlx" {
			return usagef("name the format of %q with --to", output)
		}
	}
	if to == "vcard" {
		to = "vcf"
	}
	if !targets[to] {
		return usagef("unknown format %q", to)
	}
	opts, err := o.options(to)
	if err != nil {
		return err
	}
	report := newReport(w, asJSON)
	s, err := openTree(input)
	if errors.Is(err, errUnknown) {
		report.skip("unreadable", "")
		return errors.Join(report.finish(), fmt.Errorf("%s: %w", input, err))
	}
	if err != nil {
		return err
	}
	defer s.shut()

	// Adding to a store, and the variants of mbox, are the store conversion's
	// work whatever the input holds.
	asStore := o.add || o.variant != ""
	if !s.store && !asStore && (o.folder != "" || o.since != "" || o.before != "") {
		return usagef("--folder, --since and --before choose from a store, and %q is one item", input)
	}

	// A calendar or a card file is one document, however many items it holds.
	if doc := s.document; doc != nil && !asStore && o.folder == "" && o.since == "" && o.before == "" {
		isCard := s.format == string(item.FormatVCard) || s.format == string(item.FormatJCard) || s.format == string(item.FormatXCard)
		wantCard := to == "vcf" || to == "jcard" || to == "xcard"
		wantCalendar := to == "ics" || to == "jcal" || to == "xcal"
		if (wantCard && isCard) || (wantCalendar && !isCard) {
			if err := writeContent(output, to, doc); err != nil {
				return err
			}
			if err := s.walk(func(e *entry) error { return report.written(e) }); err != nil {
				return err
			}
			return report.finish()
		}
	}
	if s.store || asStore {
		var progress io.Writer
		if o.progress {
			progress = stderr
		}
		return convertStore(input, output, to, opts, progress, report)
	}
	err = s.walk(func(e *entry) error {
		if e.err != nil {
			return e.err
		}
		if err := writeItem(e, output, to); err != nil {
			return fmt.Errorf("%s as %s: %w", input, to, err)
		}
		return report.written(e)
	})
	if err != nil {
		return err
	}
	return report.finish()
}
