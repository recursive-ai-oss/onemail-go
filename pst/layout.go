package pst

import (
	"cmp"
	"slices"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ndb"
)

// The columns of the tables of a store, as Outlook writes them (MS-PST sections
// 2.4.4 to 2.4.6). The row identifier and version columns every table has are
// not listed.
var (
	hierarchyColumns = tags(0x0e300102, 0x0e330014, 0x0e340102, 0x0e380003, 0x3001001f, 0x36020003, 0x36030003,
		0x360a000b, 0x3613001f, 0x66350003, 0x66360003)
	contentsColumns = tags(0x00170003, 0x001a001f, 0x00360003, 0x0037001f, 0x00390040, 0x0042001f, 0x0057000b,
		0x0058000b, 0x0070001f, 0x00710102, 0x0e03001f, 0x0e04001f, 0x0e060040, 0x0e070003, 0x0e080003,
		0x0e170003, 0x0e300102, 0x0e330014, 0x0e340102, 0x0e380003, 0x0e3c0102, 0x0e3d0102, 0x10970003,
		0x30080040, 0x30130102, 0x65c60003)
	associatedColumns = tags(0x001a001f, 0x0e070003, 0x0e170003, 0x3001001f, 0x6800001f, 0x6803000b, 0x68051003,
		0x682f001f, 0x70030003, 0x70040102, 0x70050102, 0x7006001f, 0x70070003)
	searchColumns = tags(0x00170003, 0x001a001f, 0x00360003, 0x0037001f, 0x0042001f, 0x0057000b, 0x0058000b,
		0x0e03001f, 0x0e04001f, 0x0e05001f, 0x0e060040, 0x0e070003, 0x0e080003, 0x0e170003, 0x0e2a000b,
		0x30080040, 0x67f10003)
	recipientColumns = tags(0x0c150003, 0x0e0f000b, 0x0ff90102, 0x0ffe0003, 0x0fff0102, 0x3001001f, 0x3002001f,
		0x3003001f, 0x300b0102, 0x39000003, 0x39ff001f, 0x3a40000b)
	attachmentColumns = tags(0x0e200003, 0x3704001f, 0x37050003, 0x370b0003)
	receiveColumns    = tags(0x001a001f, 0x66050003)
	outgoingColumns   = tags(0x000f0040, 0x00390040, 0x0e070003, 0x0e100003, 0x0e140003, 0x0e29001f,
		0x0ea20003, 0x67f10003)
)

func tags(v ...uint32) []mapi.Tag {
	out := make([]mapi.Tag, len(v))
	for i, t := range v {
		out[i] = mapi.Tag(t)
	}
	return out
}

// The nodes of a new store beside its folders (MS-PST section 2.7.1 and the
// further ones Outlook's repair tool looks for).
const (
	nidSearchQueue    ndb.NID = 0x1e1
	nidSearchActivity ndb.NID = 0x201
	nidReceiveFolders ndb.NID = 0x62b
	nidOutgoingQueue  ndb.NID = 0x64c
	nidUnnamedMap     ndb.NID = 0xc01
	nidUnnamedEmpty   ndb.NID = 0xec1

	nidIPMSubtree   ndb.NID = 0x8022
	nidSearchRoot   ndb.NID = 0x8042
	nidDeletedItems ndb.NID = 0x8062
	nidSpamSearch   ndb.NID = 0x2223
)

// templates are the empty tables whose columns new tables start from.
var templates = []struct {
	nid     ndb.NID
	columns []mapi.Tag
}{
	{0x60d, hierarchyColumns},
	{0x60e, contentsColumns},
	{0x60f, associatedColumns},
	{0x610, searchColumns},
	{nidAttachmentTable, attachmentColumns},
	{nidRecipientTable, recipientColumns},
	{0x6b6, tags(0x0e330014, 0x0e370102, 0x0e380003)},
	{0x6d7, tags(0x001a001f, 0x0e300102, 0x0e310102, 0x0e330014, 0x0e340102, 0x0e380003, 0x0e3e0102)},
	{0x6f8, tags(0x0e330014, 0x30070040)},
}

// sibling returns the node of type t that has a folder's index: its tables.
func sibling(folder ndb.NID, t ndb.NIDType) ndb.NID { return folder&^0x1f | ndb.NID(t) }

func compareNID(a, b ndb.NID) int { return cmp.Compare(a, b) }

func hasColumn(columns []mapi.Tag, t mapi.Tag) bool { return slices.Contains(columns, t) }
