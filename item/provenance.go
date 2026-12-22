package item

// Format names a file or container format.
type Format string

// FormatEML is a single MIME message (RFC 5322 and RFC 2045).
const FormatEML Format = "eml"

// Provenance says where an item was read from. Numbers that do not apply are
// -1.
type Provenance struct {
	// Format is the format of the container the item was read from.
	Format Format
	// Folder is the path of the folder within a store, names joined by "/",
	// or "".
	Folder string
	// Offset and Length are the item's byte range in its container file; -1
	// when the item is not a byte range, as in a PST.
	Offset, Length int64
	// Index is the item's position in the order the store lists them, from 0;
	// -1 for a single item.
	Index int64
}
