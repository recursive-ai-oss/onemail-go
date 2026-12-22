// Package mbox reads and writes mbox files (RFC 4155 and the mboxo, mboxrd,
// mboxcl and mboxcl2 variants).
//
// [Open] and [NewFile] read a file. Listing yields one [Message] a record: where
// it is, its envelope line, what the mail program noted in its header, and
// what was irregular. The message itself is read when asked for, from
// [Message.Open], [Message.Raw] or [Message.Item], with the variant's quoting
// removed. Listing uses memory that does not grow with the file or with the
// number of messages.
//
// # Records
//
// A file is an optional preamble and then records, which tile it: an envelope
// line starting "From ", the message as stored, and an empty separator line.
// A record ends where its Content-Length header says it does, when the variant
// has one and the length leads to the end of the file or to an envelope line;
// otherwise at the next envelope line. Copying the preamble and every record
// with a [Writer] reproduces the file byte for byte.
//
// Reading does not fail on any content: what is doubtful is an [item.Defect],
// whose offset is a position in the file.
//
// A [Writer] appends messages, quoting as the variant requires. Message bytes
// are never converted; a message that does not end in a line ending gets one.
package mbox
