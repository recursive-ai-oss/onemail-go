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
- Messages built to repeat or contain themselves cost time, memory and output
  in proportion to what was put in them.
- Safe display HTML and calendar cards.
- SMTP, IMAP and POP3 clients, SASL with a Kerberos client, DKIM and ARC.
- S/MIME and OpenPGP in the `crypto` module, PDF and PNG output in the
  `render` module, and the `onemail` command.
