// Package emlx reads and writes Apple Mail message files (.emlx) and reads
// Apple Mail mailbox bundles.
//
// An .emlx file is a line holding a byte count, that many bytes of message, and
// usually an XML property list with the state Mail keeps: flags and dates.
// [Open] and [NewMessage] read a file and give the message byte for byte;
// [Write] makes one. [OpenBundle] lists the files of a mailbox directory.
// [ParsePlist] and [MarshalPlist] are the property list layer.
//
// Reading does not fail on damaged content: what is wrong is an [item.Defect],
// whose offset is a position in the file.
//
// The layout and Mail's flag word are not published by Apple; they follow what
// is publicly documented about the files Mail writes.
package emlx
