// Package tnef reads and writes TNEF, the Transport Neutral Encapsulation
// Format of winmail.dat files (MS-OXTNEF).
//
// There are two layers. The attribute layer ([Document] and [Writer]) gives
// the stream as it is written: a signature, a legacy key and a list of
// attributes, each with its checksum. The message layer ([Parse], [Open],
// [NewFile] and [Write]) turns a stream into a
// [recursiveai.org/go/onemail/mapi.Message] with its recipients, attachments,
// embedded messages and named properties, and back.
//
// The data of an attachment that the stream ends inside is read as far as it
// goes and is incomplete (see [item.Incomplete]).
//
// Damage does not stop reading: it is reported as defects. Errors are for
// failed input and output, and [ErrFormat] for bytes that are not TNEF.
package tnef
