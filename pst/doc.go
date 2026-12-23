// Package pst reads the folders and messages of PST and OST files (MS-PST
// section 2.4): ANSI, Unicode and the 4 KiB page form of Outlook 2013 and
// later. It writes new Unicode stores and changes existing ones in place.
//
// [Open] reads the folder tree. Messages are read as they are listed, one at a
// time, so memory does not grow with the size of a folder:
//
//	for m, err := range store.Messages() {
//		if err != nil {
//			return err
//		}
//		subject, _ := m.Subject()
//		fmt.Println(subject)
//	}
//
// A [Message] is a [mapi.Message], and so an
// [recursiveai.org/go/onemail/item.Item]. Small values are read with the
// message; long ones, such as large bodies and attachments, stay in the file
// until asked for, so a message is usable only while its store is open.
//
// Damage never stops reading: what is wrong is recorded, in [Store.Defects]
// and on the message concerned, and what can still be read is returned. Errors
// are failures to read the underlying bytes, and [ErrFormat].
//
// A store may name the same blocks, messages or tables any number of times, so
// reading is bounded in proportion to the file (see [Limits]). A message or
// folder listed twice comes once. A message that no longer fits is still
// listed, with the cells of its table row and a defect, and an attachment
// whose content was left out says so ([mapi.Attachment.Missing]); one that is
// cut short says it is incomplete ([recursiveai.org/go/onemail/item.Incomplete]).
//
// [Create] returns a [Builder] that writes a new store: folders, and in them
// messages, each written as it is added, so memory does not grow with their
// number. A property is written with its type and bytes, a named one under an
// identifier of the new file; [Builder.Defects] says what was added, changed or
// left out. The file is a store once [Builder.Complete] has written its header.
//
// [OpenEditor] opens a Unicode PST to add, replace, move and delete messages and
// folders and to set their properties. Nothing is the state of the file until
// [Editor.Commit], which leaves the old state or the new one whenever the
// process or the power fails. ANSI files, OST files and damaged files are
// refused; see [ndb.RefusedError] for what a caller may accept. Keep a copy of
// a file that cannot be replaced.
//
// An open store is locked: reading a file that is being written fails with
// ndb.ErrLocked. The lock is enforced by Windows; elsewhere it is advisory and
// holds only against programs that take it.
//
// Recover opens a store that is damaged, or has had items deleted, and lists
// what it still holds, each item with a status, the bytes it came from and what
// is missing. Only blocks that pass their checks are read, so bytes written
// over an item never come back as its content. Recovery.RepairTo writes the
// result into a new store. The source is never written to.
//
// The layers below are public: recursiveai.org/go/onemail/pst/ltp (heaps,
// tables and properties) and recursiveai.org/go/onemail/pst/ndb (nodes and
// blocks).
//
// A store may be used from several goroutines at once if its io.ReaderAt may,
// as *os.File and *bytes.Reader do. A message, with its recipients,
// attachments and embedded messages, is for one goroutine at a time.
package pst
