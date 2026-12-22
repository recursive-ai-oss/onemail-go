// Package msg reads and writes Outlook message files (.msg) and templates
// (.oft), as described by MS-OXMSG: a compound file (MS-CFB) holding one item
// with its recipients, attachments, embedded messages and named properties.
//
// [Open], [NewFile] and [Parse] read a file into a [mapi.Message]. Opening
// reads the directory and the top-level properties; value streams, the
// recipient and attachment tables and embedded messages are read when asked
// for, so the [File] must stay open while the message is in use. Every value is
// kept as the bytes that were stored.
//
// [Write] and [WriteFile] write any [mapi.Message], whichever format it came
// from. Properties written with [WithStrings]([StringsAsGiven]) and
// [WithoutRequiredProperties] read back exactly as they were.
//
// Damage is reported as [item.Defect] values of the family [mapi.Family], never
// as errors: errors are for I/O, for input that is not a message file and for
// limits that leave nothing to return.
//
// A defect of one stream or storage names it in File, as the names from the
// root joined by "/", each as a compound file safe name, and Offset is a
// byte of that stream. File is empty for a defect of a whole object.
package msg
