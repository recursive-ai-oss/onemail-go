// Package ndbhook gives package pst what it needs of an ndb editor and callers
// of ndb do not. Package ndb sets the functions; editor is an *ndb.Editor.
package ndbhook

var (
	// CountDamage counts n defects that pst found while opening towards the
	// editor's threshold, together with those of the node database.
	CountDamage func(editor any, n int) error
	// NoteNID raises the counter of the identifier's type to its index.
	NoteNID func(editor any, id uint32)
	// Stop makes the editor refuse further use because of err, which it
	// returns, wrapped.
	Stop func(editor any, err error) error
	// SubnodesWhole reports whether every entry of a subnode tree of file, an
	// *ndb.File, can be read.
	SubnodesWhole func(file any, id uint64) (bool, error)
	// ChecksumFailed reports whether a block of the node with the data and
	// subnode tree given fails its checksum.
	ChecksumFailed func(file any, data, sub uint64) (bool, error)
)
