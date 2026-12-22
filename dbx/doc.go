// Package dbx reads Outlook Express 5 and 6 stores (.dbx files).
//
// A store is a directory: Folders.dbx holds the folder list, each folder's
// messages are in a file of their own, and Pop3uidl.dbx and Offline.dbx hold
// no mail. [OpenStore] and [NewStore] read the directory; [Open] and [NewFile]
// read one file. Reading never writes.
//
//	store, err := dbx.OpenStore(dir)
//	...
//	for m, err := range store.Messages() {
//		if err != nil {
//			return err
//		}
//		msg, err := m.Item() // a *eml.Message
//		...
//	}
//
// Listing yields records: what the store knows about a message, without its
// text. The text is read when asked for, from [Message.Open], [Message.Raw] or
// [Message.Item], and comes back byte for byte as Outlook Express stored it.
// Listing uses memory that does not grow with the number of messages.
//
// # Damage
//
// Reading does not fail on damaged content. What can be read is returned and
// what had to be cut, skipped or guessed is recorded as an [item.Defect], whose
// offset is a position in the .dbx file. Errors are returned only for I/O and
// for input that is not an Outlook Express file at all. [Limits] bound what a
// hostile file can make the reader do.
//
// Deleted messages are not listed. [File.Recover] and [Folder.Recover] find
// what is left of them, and whole messages nothing points to.
//
// The file layout follows the public "OE dbx file format" notes by Arne Schloh,
// updated by Zvonko Tesic (https://www.infobyte.hr/oedbx/doc/).
package dbx
