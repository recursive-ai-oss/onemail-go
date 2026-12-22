// Package mapi is the Outlook data model: the properties of a message, its
// recipients and its attachments, and what Outlook means by them (MS-OXCDATA,
// MS-OXPROPS, MS-OXOCAL, MS-OXOCNTC, MS-OXOTASK). It is the same whichever
// file the item came from, and it is what the MSG, PST and TNEF readers hand
// out.
//
// A [Message] is an [item.Item]. Its [Bag] of properties is the truth: every
// other method reads it on demand. Values are kept as the bytes that were
// stored, unknown types and malformed values included, so that writing an item
// back changes nothing. Typed accessors decode when asked and report false for
// a value that is not of the type asked for.
//
// Properties are named by a [Key]: an [ID] such as [PidTagSubject], or a
// [PropertyName] such as [PidLidLocation].
//
// The readers of packages msg, pst and tnef return a [Message]; [NewMessage]
// starts an empty one.
//
// Objects are safe for concurrent reading only when nothing modifies them and
// every lazily read value and loader is.
package mapi
