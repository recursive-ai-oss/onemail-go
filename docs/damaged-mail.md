# Damaged and ambiguous mail

Much real mail breaks the standards or can be read two ways. onemail gives one
answer for each case, says what it did, and keeps the original bytes.

## The rules

- **Reading does not fail on damage.** What was repaired, guessed or left out is
  a defect. Errors are for failed input and output, for bytes that are not the
  format asked for, and for content that would expand without bound.
- **Nothing is rewritten.** An unchanged message writes back byte for byte.
- **The first of duplicated things wins** for single values such as `Subject`,
  `Content-Type` or a parameter. Every field stays in the header.

## Defects

A defect has a family (the layer that found it), a code that keeps its meaning
across releases, and the byte offset when there is one. Codes beginning with
`ambiguous` mark a choice between readings.

```go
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
```

Read them from `Defects()` on any item, and on a store for the store's own
damage. Problems found only while decoding content are returned by the call
that decodes:

```go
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
```

## What a MIME message is taken to mean

| Case | What onemail does |
|---|---|
| Closing boundary missing | The last part runs to the end of the input |
| `multipart` without a `boundary` | Stays one part; no parts are guessed |
| Text after the closing boundary | Is the epilogue, even if it looks like a delimiter |
| A header line without a colon | Ends the header block; it starts the body |
| Space before a header's colon | The field is accepted |
| Line endings | LF and CRLF, mixed freely; a lone CR is data |
| Raw 8-bit bytes in a header | UTF-8 if valid, otherwise Windows-1252 |
| Missing or unknown body charset | UTF-8 if valid, otherwise Windows-1252 |
| Invalid characters or missing padding in base64 | Skipped, and the rest decoded |
| `filename` and `filename*` together | `filename*` wins |
| A transfer encoding declared on a `multipart` | Ignored; the parts are read |
| A `winmail.dat` part, read through the root package | Shown as the files it holds |

The last row changes only the view: the message keeps the TNEF part, and
`eml.WithUnpacker(nil)`, passed through `onemail.WithMIMEOptions`, shows it as
the file it is (with `Open` or `OpenFile`).

## Damaged stores

An mbox, Maildir, PST, OLM or DBX with damage lists what can still be read and
records the rest in its defects. For lost or deleted content see
[Recover a PST](guide.md#recover-a-pst).

A PST or OST can also name the same data any number of times: blocks shared by
many messages, a message or folder listed twice, a table shared by many
folders. What is read, listed and copied stays in proportion to the file:

- a message or folder listed twice comes once, with a `duplicate-listing`
  defect;
- a message that no longer fits a limit is listed with the subject, sender and
  dates of its table row, and a `limit-reached` defect. Any message a limit
  left something out of says `limit-reached` in its own defects once that part
  has been read, and converting or forwarding it reports the loss;
- an attachment whose content was left out is `Missing`, and one that lost a
  part is incomplete (`item.Incomplete`): neither passes for the whole file;
- recovery lists the places of the blocks of items up to one for each 16 bytes
  of the file and 65,536 more, then 16 for each item;
- a repair copies at most 16 times the file and at least 64 MiB of values
  (`pst.WithMaxRepairBytes`), after which each item keeps 64 KiB, and the
  report names what was left out.

## Attachments that are not all there

Damage and partial downloads leave attachments that are missing or cut short: a
TNEF stream that ends inside the data, an archive entry that is gone or cannot
be read, a store with lost blocks, an MSG stream whose sector chain ends early,
a part whose content Apple Mail keeps in a separate file
(`X-Apple-Content-Length` with an empty body).

- A **reply or forward** leaves such an attachment out and reports
  `attachment-skipped`. It never sends an empty or short file in its place.
- A **conversion** carries what is there and reports `attachment-incomplete`,
  so that nothing salvaged is thrown away. `convert.WithoutIncompleteAttachments`
  leaves it out instead. One with nothing to carry is reported
  `attachment-without-data`. The MSG and TNEF writers report
  `attachment-incomplete` too, and for an attachment marked `Missing`. The PST
  writer reports it as a defect, and refuses to replace a stored message with
  one that has such an attachment.
- `item.Incomplete` answers for one attachment's content.

Bytes that are all there but fail their checksum are not missing: they are
carried, and the file or store they came from reports the defect. `convert.To`
on a PST message also says `checksum-mismatch` in its loss report. An archive
entry that fails its checksum can be read only with `olm.WithRecovery`; without
it the entry counts as unreadable.

## Messages that repeat or contain themselves

A message built in memory can be attached to itself, or one message object
attached many times over at several depths. Every writer stops at a message
that contains itself and reports it. A message object attached again is
written again only up to `MaxRepeatedBytes` (`convert`, `tnef`; 16 MiB), and
the number of messages is limited (`MaxMessages`, 10,000, in both; the MSG
writer refuses a message past its limits). The PST builder and attachments of
bytes write what was added as often as it was added, so their output grows with
what the caller attached.

A MIME entity cannot be put inside itself. One entity may be added in many
places; a tree that stands for more than 10,000 entities and more than 16
times the places something was added, as "two of the level below" does level
after level, is refused with an error matching `item.ErrLimit` when it is
written or its bodies and attachments are listed.

## Limits

Readers bound what hostile input can cost. The format packages have a `Limits`
type passed with `WithLimits`, whose fields document their defaults. A zero
field keeps the default and a negative one removes the limit. Reaching a limit
is usually not an error: what is over it is kept unparsed or left out, and a
defect says so.

```go
data := []byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
    "--b\r\n\r\none\r\n--b\r\n\r\ntwo\r\n--b--\r\n")
// A zero field keeps the default; a negative one removes the limit.
m, err := eml.Parse(data, eml.WithLimits(eml.Limits{MaxEntities: 2, MaxDepth: 8}))
if err != nil {
    log.Fatal(err)
}
fmt.Println(len(m.Root.Parts()), m.Defects()[0].Code)
```

| Package | Main defaults |
|---|---|
| `eml` | nesting 64, 10,000 entities, header block 1 MiB, field 256 KiB, input 2 GiB |
| `msg` | embedded depth 32, one value 1 GiB; writing, 16,384 values of one property |
| `pst` | folder depth 256, embedded depth 32, 256 MiB of properties for a message |
| `tnef` | embedded depth 16, 10,000 messages written, attribute 1 GiB |
| `olm` | XML depth 64, record 64 MiB, expansion ratio 1000, 128 MiB or 64 times the file of entries together, 16 MiB for a decompressor |
| `dbx` | 1 MiB or 4 times the file of text for the messages of a file together |
| `render` | 50,000 elements and lines of a document, style selectors times elements 5,000,000, 2,000 pages of a PDF, 2 minutes |
| `rtf` | 256 MiB decompressed, expansion ratio 20, group depth 1000, 250,000 nodes of a document |
| `display` | input 8,000,000 bytes, element depth 256, output 64 MiB |
| `calendar` | 100,000 occurrences; 5,000,000 instances examined for one expansion; 16 `RRULE`s and 16 `EXRULE`s of one component, the rest reported as `invalid-rule` |
| `contentline` | component depth 32, line 16 MiB, input 512 MiB |

Lower them for input from strangers on a shared server. Where a limit is
reached and nothing sensible can be handed back, the error matches
`item.ErrLimit`.

### Calendars

A recurrence that never matches, or a file of thousands of them, ends at the
limits of the expansion with `scan-limit` or `iteration-limit`. Those limits
are for one call. A caller that expands a file event by event, or object by
object, gives the calls one budget:

```go
data := []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20260105T090000Z\r\n" +
    "RRULE:FREQ=DAILY;COUNT=2\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
cal, err := calendar.Parse(data)
if err != nil {
    log.Fatal(err)
}
budget := calendar.NewExpandBudget(0)
for _, object := range cal.Calendars() {
    x := object.Expand(calendar.WithExpandBudget(budget))
    for o := range x.All() {
        fmt.Println(o.StartUTC.Format(time.DateTime))
    }
}
```

The calendar cards of one call share a budget by themselves, and a card that
cannot list all it should carries `expansion-limited`, as does a card whose
time zone could not be followed.
