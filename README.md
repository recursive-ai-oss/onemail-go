# onemail

Under development. Nothing is published yet, and the API can still change.

**A pure-Go email library that reads mail in every common form, from a single
`.eml` file to an Outlook `.pst` store, writes mail, MSG and PST, and speaks
SMTP, IMAP and POP3.** No cgo, no `unsafe`, no external programs.

## Why onemail

- **One library from socket to PST.** MIME, mbox, Maildir, Apple Mail, TNEF,
  MSG/OFT, PST/OST, OLM and Outlook Express all read as
  the same `item.Item` interface, so the code that handles a `.eml` also
  handles a message in a PST. iCalendar, vCard,
  DKIM and SMTP, IMAP and POP3 clients come with it: no stack of separate
  libraries to glue together.
- **Writes Outlook files.** It writes MSG files, builds new PST stores and
  edits existing ones in place.
- **Keeps every byte.** A message, calendar or card you did not change writes
  back exactly as it was read, broken parts included; a change touches only
  what you changed.
- **Recovers damaged PSTs,** deleted items too, and says how far each one can
  be trusted.
- **Shows mail safely.** HTML comes out without scripts and without remote
  loads, so opening a message tells its sender nothing.
- **Built for hostile input.** Damage is reported as data instead of failing
  the read, and resource limits are on by default.
- **Secure by default.** `smtp`, `imap` and `pop3` require encryption unless
  you pass an option that says otherwise.

## Install

Go 1.24 or later.

```console
go get recursiveai.org/go/onemail
```

## Example

Open a store, make each item safe to show, and save it as an Outlook message:

```go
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
```

`display`, `item` and the other packages are part of the same module, imported
as `recursiveai.org/go/onemail/display` and so on.

The [guide](docs/guide.md) goes task by task: reading and writing, stores,
sending and receiving, replies, conversion, safe display, calendars and
contacts, signing and encryption, recovery and the command line.

## Modules

| Module | What it adds |
|---|---|
| `recursiveai.org/go/onemail` | The formats, stores, conversion, display, protocols and DKIM |
| `recursiveai.org/go/onemail/crypto` | S/MIME and OpenPGP |
| `recursiveai.org/go/onemail/render` | Messages to PDF and PNG |
| `recursiveai.org/go/onemail/cmd/onemail` | The `onemail` command: inspect, convert, export, recover |

The renderer and the cryptography stay out of your build unless you ask for
them.

## Documentation

- [Guide](docs/guide.md): how to do each task.
- [Damaged and ambiguous mail](docs/damaged-mail.md): what the library does
  with it, defects and limits.
- [Security](docs/security.md): the defaults, and what they do not cover.
- [Changelog](CHANGELOG.md).

Every package has a reference with examples (`go doc`).

This project is not affiliated with other products named OneMail.

## License

Licensed under either of [Apache License, Version 2.0](LICENSE-APACHE) or
[MIT license](LICENSE-MIT) at your option. Third-party data is listed in
[THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

Copyright (c) Recursive AI, LLC.
