package ndb

import "strconv"

// Layout is one of the three on-disk forms of a store.
type Layout uint8

// The layouts.
const (
	// ANSI has 32-bit identifiers and offsets and 512-byte pages.
	ANSI Layout = iota + 1
	// Unicode has 64-bit identifiers and offsets and 512-byte pages.
	Unicode
	// Unicode4K is the form Outlook 2013 and later write offline stores in:
	// 4096-byte pages, blocks of up to 64 KiB that may be compressed.
	// MS-PST does not describe it.
	Unicode4K
)

// String returns "ansi", "unicode" or "unicode-4k".
func (l Layout) String() string {
	switch l {
	case ANSI:
		return "ansi"
	case Unicode:
		return "unicode"
	case Unicode4K:
		return "unicode-4k"
	}
	return "layout(" + strconv.Itoa(int(l)) + ")"
}

type geometry struct {
	idSize       int   // size of an identifier or offset
	page         int   // page size
	pageTrailer  int   // page trailer size
	blockTrailer int   // block trailer size
	align        int   // block alignment
	maxBlock     int   // largest block, trailer included
	footer       int   // offset of cEnt in a B-tree page
	firstMap     int64 // offset of the first allocation map
	densityList  int64 // offset of the density list page
	mapStart     int   // offset of the bits in an allocation map page
	mapBytes     int   // bytes of bits in an allocation map page
	slot         int64 // bytes one allocation bit stands for
}

var geometries = [...]geometry{
	ANSI:      {4, 512, 12, 12, 64, 8192, 496, 0x4400, 0x4200, 4, 496, 64},
	Unicode:   {8, 512, 16, 16, 64, 8192, 488, 0x4400, 0x4200, 0, 496, 64},
	Unicode4K: {8, 4096, 24, 24, 512, 65536, 4056, 0x22000, 0x21000, 0, 4072, 512},
}

// geometry of an unknown layout is that of Unicode.
func (l Layout) geometry() *geometry {
	if l < ANSI || l > Unicode4K {
		l = Unicode
	}
	return &geometries[l]
}

// PageSize returns the size of a page.
func (l Layout) PageSize() int { return l.geometry().page }

// MaxBlockData returns the largest number of data bytes one block holds.
func (l Layout) MaxBlockData() int { g := l.geometry(); return g.maxBlock - g.blockTrailer }

// BlockExtent returns the number of bytes a block with n data bytes occupies:
// the data, padding and the trailer.
func (l Layout) BlockExtent(n int) int {
	g := l.geometry()
	return (n + g.blockTrailer + g.align - 1) / g.align * g.align
}

// NID identifies a node or a subnode: a type in the low five bits and an index
// above them.
type NID uint32

// Type returns the node type.
func (n NID) Type() NIDType { return NIDType(n & 0x1f) }

// Index returns the part of the identifier above the type.
func (n NID) Index() uint32 { return uint32(n >> 5) }

// NIDType is the type of a node (MS-PST section 2.2.2.1).
type NIDType uint8

// The node types.
const (
	NIDTypeHID                 NIDType = 0x00
	NIDTypeInternal            NIDType = 0x01
	NIDTypeNormalFolder        NIDType = 0x02
	NIDTypeSearchFolder        NIDType = 0x03
	NIDTypeNormalMessage       NIDType = 0x04
	NIDTypeAttachment          NIDType = 0x05
	NIDTypeSearchUpdateQueue   NIDType = 0x06
	NIDTypeSearchCriteria      NIDType = 0x07
	NIDTypeAssocMessage        NIDType = 0x08
	NIDTypeContentsTableIndex  NIDType = 0x0a
	NIDTypeReceiveFolderTable  NIDType = 0x0b
	NIDTypeOutgoingQueueTable  NIDType = 0x0c
	NIDTypeHierarchyTable      NIDType = 0x0d
	NIDTypeContentsTable       NIDType = 0x0e
	NIDTypeAssocContentsTable  NIDType = 0x0f
	NIDTypeSearchContentsTable NIDType = 0x10
	NIDTypeAttachmentTable     NIDType = 0x11
	NIDTypeRecipientTable      NIDType = 0x12
	NIDTypeSearchTableIndex    NIDType = 0x13
	NIDTypeLTP                 NIDType = 0x1f
)

// The nodes that exist once in a store (MS-PST section 2.4.1).
const (
	NIDMessageStore NID = 0x21
	NIDNameToIDMap  NID = 0x61
	NIDRootFolder   NID = 0x122
)

// BID identifies a block or page. Bit 1 marks an internal block, one that holds
// identifiers and not data; bit 0 is reserved and ignored in lookups.
type BID uint64

// IsInternal reports whether the block is part of a data or subnode tree.
func (b BID) IsInternal() bool { return b&2 != 0 }

func (b BID) key() uint64 { return uint64(b) &^ 1 }

// BREF is a block or page identifier and the offset where it is stored.
type BREF struct {
	BID    BID
	Offset int64
}

// Node is an entry of the node B-tree.
type Node struct {
	NID NID
	// Data is the root block of the node's data and Sub that of its subnode
	// tree; zero when there is none.
	Data, Sub BID
	// Parent is the folder a message or folder belongs to, or zero.
	Parent NID
}

// Block is an entry of the block B-tree.
type Block struct {
	BID    BID
	Offset int64
	// Size is the number of bytes stored, without padding and trailer.
	Size int
	// Refs is the reference count the file states.
	Refs uint16
}

// Encryption is the obfuscation applied to data blocks (MS-PST section 5). It
// protects nothing: no key is needed to reverse it.
type Encryption uint8

// The methods.
const (
	EncryptionNone    Encryption = 0x00
	EncryptionPermute Encryption = 0x01
	EncryptionCyclic  Encryption = 0x02
	// EncryptionWIP is Windows Information Protection, real encryption that
	// cannot be read without the key.
	EncryptionWIP Encryption = 0x10
)

// String returns "none", "permute", "cyclic", "wip" or "unknown".
func (e Encryption) String() string {
	switch e {
	case EncryptionNone:
		return "none"
	case EncryptionPermute:
		return "permute"
	case EncryptionCyclic:
		return "cyclic"
	case EncryptionWIP:
		return "wip"
	}
	return "unknown"
}
