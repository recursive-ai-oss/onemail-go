# Changelog

## Unreleased (1.0.0)

First release.

- Read MIME, mbox, Maildir, EMLX, TNEF, MSG/OFT, PST and OST, OLM, DBX,
  iCalendar and vCard through one item model.
- Write MIME, mbox, Maildir, EMLX, TNEF, MSG, new and edited Unicode PSTs,
  iCalendar and vCard.
- Recover damaged and deleted PST content.
- Convert between formats with loss reports; reply and forward.
- An attachment that is missing or cut short is never forwarded as if it were
  whole; a conversion carries what is there and says so.
- A message read short of a limit says so itself, so that converting,
  forwarding or replacing it reports the loss. A conversion of one PST message
  also reports content that fails its checksum.
- A reply to all or a forward says when not every recipient of the original
  could be read, and a conversion reports them as a loss.
- Messages built to repeat or contain themselves cost time, memory and output
  in proportion to what was put in them.
- A small file cannot add limited steps into an unlimited sum: archive entries
  that expand far, one text or name used from many places, entries given
  twice, many recurrence rules, search results and style rules are all held to
  a bound, and what is left out is reported. `olm`, `dbx` and `render` have
  new limits for this, and the defaults of `olm`, `rtf`, `msg` writing and
  `render` are lower.
- Safe display HTML and calendar cards.
- SMTP, IMAP and POP3 clients, SASL with a Kerberos client, DKIM and ARC.
- What a limit stops in S/MIME and OpenPGP is reported as a limit, never as a
  wrong signature or a missing key. A key that cannot be judged is not replaced
  by an older one, and compressed content is bounded in proportion to the
  message. A certificate with more than 32 bound subkeys newer than the one
  that would be used is refused in this way. A key file that cannot be read is
  reported. An Autocrypt or Autocrypt-Gossip header over 10 KiB is invalid and
  its key is not parsed.
  `eml.Header.DeleteFunc` removes many fields in one pass.
- S/MIME and OpenPGP in the `crypto` module, PDF and PNG output in the
  `render` module, and the `onemail` command.
- Text from a sender in the header block and attachment list cannot reorder,
  hide or pile up over what stands around it, and `display.View` says which part
  of the HTML is the message body.
- In PDF and PNG output a body cannot paint over the header block or the
  attachment list, also where it runs over several pages.
- Fonts that a message declares are removed, and what they would load is
  reported.
- Time zones defined in a file are followed to any year, however many changes
  their rules make, and what cannot be followed is reported.
- `calendar.ExpandBudget` bounds several expansions together; calendar cards
  share one for each call.
- Damaged and hostile PST and OST files: what reading, converting and
  repairing them costs stays in proportion to the file, a message cut by a
  limit is still listed, content that was lost is reported as missing or
  incomplete, and an edit never frees what something else still names.
