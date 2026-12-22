// Package contact reads, edits and writes vCard 2.1, 3.0 (RFC 2426) and 4.0
// (RFC 6350).
//
// [Parse] builds a [File] over a contentline.Document, which keeps every
// byte: an unchanged file writes back exactly as read. A [Card] is a typed
// view of one VCARD and is an item.Item. Its accessors read the tree on each
// call and return every occurrence in file order; a value that cannot be read
// is left out and stays in the tree.
//
// The jCard and xCard forms are in the contentline package.
package contact
