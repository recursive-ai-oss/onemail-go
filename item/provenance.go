package item

// Format names a file or container format.
type Format string

// The formats. The zero value means none is stated.
const (
	// FormatEML is a single MIME message (RFC 5322 and RFC 2045).
	FormatEML Format = "eml"
	// FormatMbox is an mbox file.
	FormatMbox Format = "mbox"
	// FormatMaildir is a Maildir directory.
	FormatMaildir Format = "maildir"
	// FormatEMLX is an Apple Mail message file.
	FormatEMLX Format = "emlx"
	// FormatMSG is an Outlook message file (MS-OXMSG).
	FormatMSG Format = "msg"
	// FormatOFT is an Outlook template file.
	FormatOFT Format = "oft"
	// FormatPST is an Outlook personal folders file (MS-PST).
	FormatPST Format = "pst"
	// FormatOST is an Outlook offline folders file.
	FormatOST Format = "ost"
	// FormatTNEF is a Transport Neutral Encapsulation Format stream
	// (MS-OXTNEF).
	FormatTNEF Format = "tnef"
	// FormatOLM is an Outlook for Mac archive.
	FormatOLM Format = "olm"
	// FormatDBX is an Outlook Express store.
	FormatDBX Format = "dbx"
	// FormatICS is an iCalendar file (RFC 5545).
	FormatICS Format = "ics"
	// FormatVCard is a vCard file (RFC 6350).
	FormatVCard Format = "vcard"
	// FormatMHTML is a web page saved as a MIME message (RFC 2557).
	FormatMHTML Format = "mhtml"
	// FormatJCal is iCalendar as JSON (RFC 7265).
	FormatJCal Format = "jcal"
	// FormatJCard is vCard as JSON (RFC 7095).
	FormatJCard Format = "jcard"
	// FormatXCal is iCalendar as XML (RFC 6321).
	FormatXCal Format = "xcal"
	// FormatXCard is vCard as XML (RFC 6351).
	FormatXCard Format = "xcard"
)

// Provenance says where an item was read from. Numbers that do not apply are
// -1.
type Provenance struct {
	// Format is the format of the file the item was read from. In a directory
	// store it is that of the messages, such as FormatMaildir or FormatEMLX;
	// what kind of directory it was is told by the Format of the source.
	Format Format
	// Folder is the path of the folder within a store: the folder names from
	// the root down, each as stored, since a name may itself contain "/". It
	// is nil when the item is not in a folder.
	Folder []string
	// Offset and Length are the item's byte range in its container file; -1
	// when the item is not a byte range, as in a PST.
	Offset, Length int64
	// Index is the item's position in the order its container lists it, from 0:
	// its folder, where the store has folders. It is -1 for a single item,
	// such as a message file, which is in no list.
	Index int64
	// Recovery is set on an item a recovery reader returned, and on nothing
	// else. It is shared by the copies of a Provenance, and not to be changed.
	Recovery *Recovery
}
