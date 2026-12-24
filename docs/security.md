# Security

The defaults, what they protect and where they stop. Anything looser has to be
asked for by name.

## Connections

`smtp`, `imap` and `pop3` require encryption:

| Mode | Meaning | SMTP, IMAP, POP3 ports |
|---|---|---|
| `StartTLS` (default) | Upgrade, or fail | 587, 143, 110 |
| `TLS` | Encrypted from the first byte | 465, 993, 995 |
| `StartTLSIfOffered` | Upgrade if announced, else go on in the clear | 587, 143, 110 |
| `NoTLS` | Never encrypt | 25, 143, 110 |

Choose with `WithSecurity`. Certificates are verified against the system's
roots, TLS 1.2 or later; `WithTLSConfig` changes that. Whoever controls the
network can strip the announcement `StartTLSIfOffered` relies on, so use it
only on a network you trust. Data a server sends ahead of the TLS handshake
ends the connection.

`DialConn` and `NewConn` give the raw protocol: they do not send `STARTTLS`
(`STLS`) on their own.

## Credentials

- No password, token or digest is sent over an unencrypted connection without
  `AllowInsecureAuth`.
- `sasl.Select` tries the strongest mechanism both sides have. `imap` falls
  back to `LOGIN` when none fits and there is a password.
- `WithTrace` hides passwords and tokens, but shows everything else in plain
  text, mail included. Treat a trace as confidential.

## Injection

CR, LF and NUL are refused in addresses, command arguments and header values
that you set:

```go
var h eml.Header
err := h.Set("Subject", "Hello\r\nBcc: eve@example.net")
fmt.Println(err)
```

A `Client` in `smtp` also removes `Bcc` and `Resent-Bcc`, and turns a bare CR or
LF into CRLF so that a message cannot smuggle a second one past a server.
`smtp.Conn` and BINARYMIME content are sent as they are. A message you write
yourself from a draft keeps its `Bcc` field.

## Showing mail

For hostile HTML, CSS, URLs and attachment data, the output of `display` holds
no script, event handler, frame, form, plug-in, SVG or MathML, cannot restyle
the page around it, and loads nothing from the network unless your options
allow it.

- Remote images and backgrounds are blocked. `AllowRemoteContent` keeps them,
  which tells the sender the message was opened. `WithPolicy` decides each URL.
  Fonts of a message are never used: a font family it declares would hold for
  the whole page.
- Links stay. The sanitiser does not judge where they lead or whether their
  text is honest.
- It does not say who sent a message, or stop a body imitating your interface
  inside its own box.
- A body can draw a header block or an attachment list of its own, below the
  real header or on a second page. Readers can trust only what stands first.
- Subjects, names, addresses and file names are the sender's words. The header
  block and attachment list take out direction controls and characters that
  show nothing, keep at most four combining marks on a character, isolate the
  subject and each name from the text around it, and keep the domain of a long
  address and the end of a long file name. The calendar card does the same for
  its title, names and addresses.
  Letters that merely look alike remain.
- Show the result in an iframe with the `sandbox` attribute (without
  `allow-scripts` or `allow-same-origin`) or a view with scripting off, one
  message per document, with a Content-Security-Policy behind it. Messages that
  share a page are not isolated: the style rules of one apply to all of them.
- Put the HTML in flow content such as a `div`, not directly inside `table` or
  `tr`, where browsers move parts of it out of its box.
- `render` repeats table header and footer rows on the pages a long table runs
  over, except those taller than a quarter of the page, which are drawn once.
  Tall repeated rows could otherwise push the header block and attachment list
  out of the document.
- `render` keeps the body in its box on every page of a PDF or PNG. If you
  print the HTML yourself, the page breaks and the clipping are your
  browser's or engine's.

Anything you supply (policy, resolver and attachment functions, the host page)
is trusted.

## A valid signature is not a trusted sender

Three separate questions have to be answered:

1. **Is the signature sound?** It was made over exactly these bytes by the
   holder of the key.
2. **Is the signer trusted?** The certificate chains to a root you gave
   (S/MIME), or you supplied the certificate (OpenPGP). A key that arrives with
   the message proves nothing.
3. **Is the signer the sender?** The certificate names the address in `From`.

In `crypto/smime` and `crypto/openpgp`, `Result.Verify` asks all three and also
checks that nothing unsigned was added around the content. Show only
`Result.Content` as verified; other parts and header fields such as the subject
are normally not covered.

S/MIME revocation is checked only by the lists and responses you give
(`smime.WithCRLs`, `smime.WithOCSPResponses`) and those the message carries;
nothing is fetched. A certificate known to be revoked, anywhere in the chain,
is never trusted. By default one whose status is unknown is trusted, and
`SignerResult.Revocation` says so. With `smime.WithRevocation` the status must
be known, and `Verify` answers `smime.ErrRevocationUnknown` for a signature that
is otherwise in order: show it as signed but not checked.

Encryption alone says nothing about who wrote a message. Most encrypted mail
does not detect tampering, so do not load remote content from decrypted mail,
and do not let a sender learn whether decryption failed.

An OpenPGP certificate object with a secret key that no passphrase protects
keeps the private key in memory for as long as the object lives, even if you
wipe or remove its secret data. Drop every reference to it when you are done.

For DKIM, a pass names the signing domain only; compare it with `From` using
`Alignment`. By default a signature also fails when it leaves part of the body
unsigned (`l=`), leaves a `From` field unsigned, or uses `rsa-sha1`. Keys come
from DNS, by default the system's name servers, so a result is only as
trustworthy as the path to them.

## Hostile input

Parsers treat every byte as untrusted: lengths and offsets are checked, depth
and size are [limited](damaged-mail.md#limits), and the parsers have fuzz
targets. Attachment and folder names come from the input; never use one as a
path without making it safe.

A calendar can ask for unbounded work in its recurrence rules and time zones.
Expansion is [bounded for each call](damaged-mail.md#calendars); share a budget
when you make one call for each event of a file you did not write.

## Files

- PST edits commit all or nothing, and freed space is overwritten with zeros
  unless you ask to keep it.
- An edit frees only blocks that nothing else names, whatever their reference
  counts say; where not every reference can be read, it frees none. A message
  that cannot be read whole is not replaced, only deleted.
- An open PST is locked. The lock is enforced on Windows and advisory
  elsewhere.
- Recovery never writes to the source.

## Network access

Only `smtp`, `imap`, `pop3`, `sasl/krb5` (the Kerberos servers), the DNS
client of `dkim` and `crypto/openpgp/wkd` (Web Key Directory lookup) open
connections. Reading, converting, displaying and rendering mail never do;
allowing remote content lets the page that shows the HTML load it.
