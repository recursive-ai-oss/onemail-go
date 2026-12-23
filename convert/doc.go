// Package convert turns an item of one model into an item of another: Outlook
// items (package mapi) to and from mail messages, iCalendar and vCard.
//
// Nothing converts behind the caller's back, and nothing is lost silently.
// Each conversion returns its result together with a [item.LossReport] that names what
// it could not carry: every property of the source is carried, derivable from
// what was carried, or listed.
//
// Conversions never fail on damaged content. What cannot be used is left out
// and reported. An error means the source could not be read, such as an I/O
// failure while loading a message's tables or content.
//
// An attachment whose data is only partly there, as damage leaves some (see
// [item.Incomplete]), is carried as far as it goes and reported with
// [CodeAttachmentIncomplete]; see [WithoutIncompleteAttachments].
//
// The results are deterministic: the same item and options give the same bytes.
// Where a format needs a time or an identifier that the source lacks, it is
// taken or derived from the source, never from the clock.
//
// [FromICalendar] and [ToICalendar] go between Outlook items and iCalendar,
// [FromVCard] and [ToVCard] between contacts, distribution lists and vCard, and
// [OLMToICalendar] and [OLMToVCard] from the records of Outlook for Mac.
// Contacts follow MS-OXVCARD.
//
// The mapping between messages follows MS-OXCMAIL and MS-OXOSMIME, and that
// of Outlook calendar and task items follows MS-OXCICAL, MS-OXOCAL
// and MS-OXOTASK.
package convert
