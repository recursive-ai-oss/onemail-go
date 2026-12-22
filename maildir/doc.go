// Package maildir reads and writes Maildir and Maildir++ directories.
//
// [OpenStore] and [NewStore] open a mailbox. Its folders are the inbox, named
// "", and the Maildir++ folders, directories named ".Name"; a dot within a name
// is the hierarchy separator, and the name is reported as one. Listing gives a
// [Message] for each file of cur and then new, by file name, with the flags its
// name carries and the keywords of Dovecot's or Courier's control files. The
// message is the file, byte for byte.
//
//	store, err := maildir.OpenStore(dir)
//	...
//	inbox, err := store.CreateFolder("")
//	...
//	m, err := inbox.Deliver(r, item.FlagSeen)
//
// # Writing
//
// Writing needs a file system that implements [FS]: [Dir] for a directory on
// disk, [MemFS] in memory, or the caller's own. Delivery writes the message
// under tmp, syncs it and then moves it into new or cur, so that a crash never
// leaves a partial message listed. Changing flags renames the file.
//
// Nothing is locked. Delivery and renaming are safe beside other programs, as
// Maildir is designed to be; two programs adding keywords to one folder at the
// same moment can lose one another's.
//
// # Names
//
// A file name is unique[:2,flags[,extra]]. Both ":" and the ";" that Windows
// tools use are read; [WithSeparator] chooses the one written. Folder names,
// unique names and paths are checked so that nothing is written outside the
// mailbox. Symbolic links inside it are followed, as mail programs do.
package maildir
