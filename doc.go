// Package onemail is the short way to read, write and send mail. It opens
// whatever holds mail, converts items, sends messages and answers them, each
// call a thin one into the package that does the work.
//
// [Parse] reads one message from bytes; [Open] and [OpenFile] read anything
// that holds mail, one message or a whole store. What they return is an
// [item.Item]. Code that needs what only one format has asserts the item's
// type, such as *eml.Message, or uses that format's package, which also has the
// options these calls leave at their defaults.
package onemail
