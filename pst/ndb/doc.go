// Package ndb reads the node database of PST and OST files (MS-PST section
// 2.2): the header, the pages of the node and block B-trees, blocks, data and
// subnode trees and the allocation maps, in the ANSI, Unicode and 4 KiB page
// forms.
//
// [File] reads a whole store. [Writer] writes a new Unicode store from front to
// back, an [Editor] changes one in place with a crash-consistent commit, and a
// [BlockBuilder] makes blocks for a caller to place. The Parse functions
// read one structure from a span of bytes, wherever it was found, so that damaged files and unreferenced
// space can be examined.
//
// Scan finds pages and blocks without the B-trees, and NewIndexedFile reads a
// store by an index the caller rebuilt from them.
//
// Damage never stops reading: what is wrong is recorded as an
// [recursiveai.org/go/onemail/item.Defect] and what can still be read is
// returned. Errors are failures to read the underlying bytes, and [ErrFormat].
package ndb
