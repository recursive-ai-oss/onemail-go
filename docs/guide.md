# Guide

Task by task. Each package's reference (`go doc recursiveai.org/go/onemail/...`)
has the full options and more examples.

Every package builds for `GOOS=js GOARCH=wasm`, and the format packages are
tested there with Node.js. A browser has no files or sockets, so there give them
bytes or an `io.ReaderAt` rather than a path.

- [Open anything](#open-anything)
- [Read a message](#read-a-message)
- [Mailboxes and PST stores](#mailboxes-and-pst-stores)
- [Write and send](#write-and-send)
- [Receive](#receive)
- [Reply and forward](#reply-and-forward)
- [Convert, and know what was lost](#convert-and-know-what-was-lost)
- [Display HTML safely](#display-html-safely)
- [Calendar and contacts](#calendar-and-contacts)
- [Sign, encrypt and verify](#sign-encrypt-and-verify)
- [Recover a PST](#recover-a-pst)
- [Command line](#command-line)

## Open anything

`onemail.OpenFile` takes a file or a directory and tells the format by its
content. `onemail.Open` does the same over an `io.ReaderAt`, and
`onemail.Parse` reads one message from bytes. Everything comes back as an
`item.Item`: subject, addresses, dates, bodies, attachments and defects.

```go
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
```

Items read from a store on demand, so use them, or copy what you need, before
closing the source. To tune one format, use its package, which has the options
the root package leaves at their defaults.

## Read a message

`eml.Parse` reads bytes and `eml.ParseReaderAt` reads a large file without
loading it. `TextBody` and `HTMLBody` give the bodies; `Root` is the MIME tree.

```go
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
```

Attachment names are chosen by the sender and may hold path separators,
control characters or reserved device names. Do not use them as paths.

To process a message as it arrives, without holding it, use `eml.Reader` and
`eml.Writer`.

## Mailboxes and PST stores

`mbox`, `maildir` and `emlx` read and write mail program stores. Listing does
not read message text, so large mailboxes cost little memory. To copy an mbox
into a Maildir:

```go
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
```

`pst` reads PST and OST files, ANSI and Unicode, and edits Unicode PSTs in
place. ANSI files, OST files and damaged files are not edited. Keep a copy of a
file you cannot replace.

```go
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
```

`pst.Create` builds a new store, one message at a time. `msg` reads and writes
Outlook message files, `tnef` reads and writes `winmail.dat`, and `olm` and
`dbx` read Outlook for Mac archives and Outlook Express stores. All hand out
the same items.

## Write and send

Fill in an `eml.Draft`. A date, a Message-ID and MIME boundaries are made for
you.

```go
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
```

`onemail.Send` submits a message. It requires STARTTLS, verifies the server's
certificate, takes the envelope from the message's fields and removes `Bcc`
before sending.

```go
ctx := context.Background()
// address is "host:port", such as "mail.example.com:587".
result, err := onemail.Send(ctx, address, msg,
    smtp.WithCredentials(sasl.Credentials{Username: "ann", Password: password}),
    smtp.WithTLSConfig(config)) // only for a private certificate authority
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Delivered(), result.Accepted())
```

Use `smtp.Dial` and `Client.Send` to send several messages over one session,
`smtp.WithSecurity(smtp.TLS)` for port 465, and `smtp.Conn` for the protocol
itself.

## Receive

`imap` streams: messages arrive one at a time and large content is not held in
memory.

```go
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
```

`pop3` works the same way:

```go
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
```

Both require STARTTLS (`STLS` for POP3) unless you choose another mode. For
sign-in with a token, Kerberos and the other mechanisms see packages `sasl` and
`sasl/krb5`.

## Reply and forward

`onemail.Reply`, `ReplyAll` and `Forward` make a new message from any item, an
Outlook one too: subject prefix, threading fields, recipients and quoted text.
Nothing is sent.

```go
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
```

Options in `compose` change the quoting and can attach the original instead.

## Convert, and know what was lost

`onemail.Convert` writes an item in another format and returns a report naming
everything that was dropped, approximated or overridden. `ConvertStore`
converts a whole store into a new one and never overwrites anything.

```go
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
```

Package `convert` has the typed conversions between Outlook items, mail,
iCalendar and vCard.

## Display HTML safely

`display.Sanitize` rewrites one HTML body; `display.Render` makes a whole view
of a message. Scripts, event handlers, forms and frames are removed, and remote
images are blocked unless you allow them.

```go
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
```

Show the result in a sandboxed iframe or a view with scripting off. See
[Security](security.md#showing-mail) for what the sanitiser does and does not
promise. `display.Cards` makes a card for an invitation, and `display.Text`
turns HTML into plain text. Package `render`, its own module, turns a message
into PDF or PNG.

## Calendar and contacts

`calendar` reads, edits and writes iCalendar, expands recurrences and resolves
time zones. `contact` does vCard 2.1, 3.0 and 4.0. Unchanged files write back
byte for byte.

```go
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
```

`contentline` converts both to and from their JSON and XML forms.

## Sign, encrypt and verify

### DKIM and ARC

`dkim` is in the main module. It works on the message bytes as sent, so sign
what you will actually send: run `smtp.Normalize` first.

```go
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
```

A pass says that the domain in `r.Domain` signed the message, not that the
`From` address is genuine. `Alignment` compares the two.

### S/MIME

Keys and certificates for S/MIME and OpenPGP come from the packages of
`recursiveai.org/go/onecrypto`: `cms`, and `openpgp`, imported as `pgp` below.

`crypto/smime` is in the `crypto` module. Give it the certificate authorities
you trust with `WithRoots`; the operating system's store is never used. Nothing
is fetched for revocation: see [security](security.md).

```go
signed, err := smime.Sign(m, []cms.Signer{{Certificate: alice.cert, Key: alice.key}})
if err != nil {
    fmt.Println(err)
    return
}
```

`smime.Encrypt` encrypts to the recipients' certificates:

```go
sealed, err := smime.Encrypt(signed, []*x509.Certificate{bob.cert, alice.cert})
if err != nil {
    fmt.Println(err)
    return
}
```

Open what you received (here the message signed, then encrypted), and ask
`Verify` before you present it as coming from somebody:

```go
r, err := smime.Open(sealed,
    smime.WithRoots(root),
    smime.WithDecryptionKeys(cms.RecipientKey{Certificate: bob.cert, Key: bob.key}))
if err != nil {
    fmt.Println(err)
    return
}
```

```go
if err := r.Verify(); err != nil {
    fmt.Println(err)
    return
}
body, _ := r.Content.TextBody()
text, _ := body.Text()
fmt.Printf("%q from %v\n", text, r.Signers[0].Addresses)
```

### OpenPGP

`crypto/openpgp` works the same way with OpenPGP keys and certificates.
Encrypt and sign:

```go
sealed, err := openpgp.Encrypt(draft, pgp.Keyring{bob, alice},
    openpgp.WithSigners(pgp.Signer{Certificate: alice}))
if err != nil {
    log.Fatal(err)
}
```

Open and verify:

```go
r, err := openpgp.Open(sealed, openpgp.WithSecretKeys(pgp.Keyring{bob}, nil), openpgp.WithCertificates(alice))
if err != nil {
    log.Fatal(err)
}
// Message is what to show; it is never nil for an OpenPGP message.
subject, _ := r.Message().Subject()
fmt.Println(subject, r.Encrypted(), r.Verify())
```

## Recover a PST

`pst.OpenRecovery` reads a damaged store, and with `WithForensic` also looks
for deleted items. Each item has a status saying how it was found. `RepairTo`
writes what it found into a new file.

```go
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
```

Deleted data that has been overwritten is gone, and recovery does not invent
it. `msg` and `olm` have a `WithRecovery` option, and `dbx` files a `Recover`
method.

## Command line

```console
go install recursiveai.org/go/onemail/cmd/onemail@latest
```

Look into a file or a store:

```sh
onemail inspect archive.pst
onemail inspect --json --defects message.eml
```

Convert, choosing the format by the output name or with `--to`:

```sh
onemail convert message.eml message.msg
onemail convert archive.pst archive.mbox
onemail convert --to maildir archive.pst Maildir
onemail convert --since 2024-01-01 archive.pst since-2024.pst
```

Write a file for every item, or recover what a damaged store still holds:

```sh
onemail export --format eml archive.pst exported
onemail recover damaged.pst rescued
```

No command replaces or removes a file that was there before it ran: an output
file must not exist, and an output directory must be absent or empty. The one
exception is `convert --add-to-existing`, which adds to a PST and leaves it as
it was if it fails.
