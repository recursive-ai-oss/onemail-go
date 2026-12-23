// Package compose makes the replies and forwards a mail client would make, from
// any [item.Item]: a MIME message, an Outlook message or a stored record.
//
// [Reply], [ReplyAll] and [Forward] return a new [eml.Message]. Nothing is sent
// and the original is not changed. A new message is made with the Message
// method of an [eml.Draft].
//
// Attachments of the original are not copied: the new message reads them from
// the original when it is written, so write it while the original's source is
// still open.
//
// # Subject
//
// Every leading reply or forward prefix is removed (see [StripPrefixes]) and
// one new prefix is put on, "Re: " or "Fwd: ".
//
// # Threading
//
// A reply has In-Reply-To (the original's Message-ID) and References (the
// original's References, or its In-Reply-To when that holds one identifier,
// then its Message-ID; RFC 5322 section 3.6.4). An Outlook item, or a message
// with a conversation index, also gets Thread-Topic and Thread-Index with one
// more level (MS-OXOMSG 2.2.1.3). A forward has the same threading for those
// two kinds of original and starts no thread otherwise.
//
// # Recipients
//
// A reply goes to Mail-Reply-To, else Reply-To, else From; when all of those
// are the user's own addresses it goes to whom the original went. Reply-all
// adds To and Cc, removes the user's addresses and lists each address once; a
// Mail-Followup-To field replaces that list. A forward has no recipients: add
// them with eml.Header.SetAddresses.
//
// # Quoting
//
// The author's text comes first, then the quoted original. Plain text is quoted
// with ">", keeping format=flowed (RFC 3676 section 4.5); HTML goes into a
// blockquote. Both forms are quoted when the original has both. Neither form of
// the original is converted into the other, and the quoted HTML is not
// sanitized: it is as hostile as the original.
//
// What the author gives is never left out. Text given alone is also put into
// the HTML. HTML given alone is also written as plain text, converted by
// [display.Text], wherever there is a plain part; so a reply to a message with
// plain text only carries the author's words without their formatting. When
// both are given, the text stands for the HTML where no HTML part is written.
//
// # Attachments
//
// An attachment is carried whole or not at all, and one left out is reported
// with [DefectAttachmentSkipped]: one whose content is missing or cannot be
// read, one that damage cut short (see [item.Incomplete]), a part whose content
// Apple Mail keeps in a separate file, and what does not fit in
// [Limits.MaxCarriedBytes]. An empty file is carried as an empty file. Bytes
// that are all there but fail a checksum are carried; the source they came from
// reports the defect. A MIME original attached whole goes byte for byte, and
// what it lacks is still reported. Attachments are read through while composing
// to find this out, without being held, and again when the message is written.
//
// # Outlook originals
//
// The result is a MIME message. An Outlook item attached to a forward (see
// [mapi.Of]) is converted by [convert.ToMIME], and what that does not carry is
// listed in [Result.Report]. Any other item that is not a MIME message, such as
// one of an Outlook for Mac archive, is rebuilt from what [item.Item] shows and
// reported with [DefectParentSynthesized]. [WithExporter] supplies another
// conversion for either.
package compose
