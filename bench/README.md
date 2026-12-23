# Benchmarks

A separate module, so that none of the libraries compared here is a dependency
of onemail. Each row does the same work in every library on the same generated
input. Before a library is timed its answer is checked in full; one that gives a
wrong answer is reported and not timed.

Two rows name what makes them compare like with like:

- TNEF: `onemail` reads with `tnef.WithoutChecksums`, since the other readers do not verify checksums; `onemail-checksums` is the default, which does.
- IMAP: `go-imap-v2` keeps each body in memory, as `onemail` does; `go-imap-v2-discard` streams each body away unkept.

## Running

The module builds against the checkout around it through a workspace file kept
outside the repository:

    go work init /path/to/onemail-go /path/to/onemail-go/bench
    export GOWORK=$PWD/go.work
    cd /path/to/onemail-go/bench
    go test -run TestCorrect -v          # which libraries answer correctly
    go test -run '^$' -bench . -benchmem

To compare two libraries fairly, repeat whole runs (`-count 1`, several times)
and give the output to `benchstat`, so that their measurements alternate.

## Inputs

All inputs are made by the code in this directory from invented words, names and
reserved example domains (CC0).

## Libraries compared

| Library | Version | Licence | Rows |
|---|---|---|---|
| github.com/jhillyerd/enmime/v2 | v2.5.0 | MIT | parse, write |
| github.com/emersion/go-message | v0.18.2 | MIT | parse, write |
| github.com/mnako/letters | v0.4.1 | MIT | parse |
| github.com/mjl-/mox | v0.0.17 | MIT | parse, DKIM |
| github.com/zostay/go-email/v2 | v2.3.1 | MIT | parse |
| net/mail with mime/multipart | Go's own | BSD | parse |
| github.com/wneessen/go-mail | v0.8.1 | MIT | write, send |
| gopkg.in/gomail.v2 | v2.0.0-20160411212932 | MIT | write |
| github.com/jordan-wright/email | v4.0.1-0.20210109023952 | MIT | write |
| github.com/emersion/go-mbox | v1.0.4 | MIT | mbox |
| github.com/teamwork/tnef | v0.0.0-20200108124832 | MIT | TNEF |
| github.com/uponusolutions/tnef | v1.0.1 | MIT | TNEF |
| github.com/AkmalOt/gomsg | v0.0.0-20260407083308 | MIT | MSG |
| github.com/ffois/mailfmt | v0.3.0 | MIT | MSG |
| github.com/mooijtech/go-pst/v6 | v6.0.2 | Apache-2.0 | PST |
| github.com/arran4/golang-ical | v0.4.0 | Apache-2.0 | ICS |
| github.com/emersion/go-ical | v0.0.0-20261112170022 | MIT | ICS |
| github.com/saltfishpr/ical | v1.0.0 | MIT | ICS, recurrence |
| github.com/teambition/rrule-go | v1.8.2 | MIT | recurrence |
| github.com/emersion/go-vcard | v0.1.0 | MIT | vCard |
| github.com/microcosm-cc/bluemonday | v1.0.27 | BSD-3-Clause | sanitise |
| github.com/emersion/go-imap | v1.2.1 and v2.0.0-beta.10 | MIT | IMAP |
| github.com/emersion/go-smtp | v0.26.0 | MIT | SMTP |
| github.com/knadh/go-pop3 | v1.0.2 | MIT | POP3 |
| github.com/emersion/go-msgauth | v0.7.1 | MIT | DKIM |

Not run: github.com/BrianLeishman/go-imap connects over TLS only and returns
parsed mail rather than the messages' bytes, so it does different work;
github.com/willthrom/outlook-msg-parser is GPL-3.0 and is not linked into this
module.

OLM and DBX have no other Go reader; their rows time onemail alone, as does
building a PST.
