// Package ltp reads the lists, tables and properties layer of PST and OST files
// (MS-PST section 2.3): the heap on a node, the B-tree on a heap, property
// contexts and table contexts. It sits on [recursiveai.org/go/onemail/pst/ndb]
// and gives values no meaning: a value is a property identifier, a property
// type and bytes.
//
// [PropertyBuilder], [TableBuilder], [HeapBuilder] and [BTHBuilder] write the
// same structures as blocks of a Unicode store, and [PropertyEditor] and
// [TableEditor] write one again with changes.
//
// [OpenNode] opens the heap of a node of an open file, and [OpenHeap] one
// given by its blocks. Most programs want package pst, which uses this layer.
//
// Damage never stops reading: what is wrong is recorded on the [Heap] as an
// [recursiveai.org/go/onemail/item.Defect], and what is wrong with the blocks
// underneath on the [recursiveai.org/go/onemail/pst/ndb.File]. Errors are
// failures to read the underlying bytes.
//
// A Heap, and what is opened on it, is not safe for concurrent use. Separate
// heaps of one file may be used at the same time.
package ltp
