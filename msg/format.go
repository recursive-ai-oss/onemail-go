package msg

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onemail/mapi"
)

// The names of MS-OXMSG sections 2.1 and 2.2.
const (
	propertiesName   = "__properties_version1.0"
	namesName        = "__nameid_version1.0"
	valuePrefix      = "__substg1.0_"
	recipientPrefix  = "__recip_version1.0_#"
	attachmentPrefix = "__attach_version1.0_#"

	guidStreamTag   = 0x00020102
	entryStreamTag  = 0x00030102
	stringStreamTag = 0x00040102

	objectTag = uint32(mapi.PidTagAttachDataBinary)<<16 | uint32(mapi.TypeObject)

	// The sizes of the property stream headers (section 2.4.1).
	topHeader      = 32
	embeddedHeader = 24
	objectHeader   = 8
	entrySize      = 16

	// storeUnicodeOK in PidTagStoreSupportMask says strings are Unicode
	// (section 2.1.1.1).
	storeUnicodeOK = 0x00040000
	// messageUnsent is MSGFLAG_UNSENT of PidTagMessageFlags.
	messageUnsent        = 0x00000008
	messageHasAttachment = 0x00000010

	// Named properties have the IDs from 0x8000 to 0xFFFE.
	maxNamed = 0x7FFF
)

// The root class IDs Outlook gives its files, as stored.
var (
	messageClassID  = mustGUID("00020d0b-0000-0000-c000-000000000046")
	templateClassID = mustGUID("0006f046-0000-0000-c000-000000000046")
)

func mustGUID(s string) mapi.GUID {
	g, err := mapi.ParseGUID(s)
	if err != nil {
		panic(err)
	}
	return g
}

// inlineSize returns the number of bytes of a value held in the property entry
// itself, or 0 for a value held in a stream.
func inlineSize(t mapi.PropType) int {
	switch t {
	case mapi.TypeBoolean:
		return 1
	case mapi.TypeInt16:
		return 2
	case mapi.TypeInt32, mapi.TypeFloat32, mapi.TypeError:
		return 4
	case mapi.TypeNull, mapi.TypeFloat64, mapi.TypeCurrency, mapi.TypeAppTime, mapi.TypeInt64, mapi.TypeTime:
		return 8
	}
	return 0
}

// elementSize returns the width of one value of a multi-valued property of
// fixed width, or 0.
func elementSize(t mapi.PropType) int {
	switch t {
	case mapi.TypeInt16:
		return 2
	case mapi.TypeInt32, mapi.TypeFloat32:
		return 4
	case mapi.TypeFloat64, mapi.TypeCurrency, mapi.TypeAppTime, mapi.TypeInt64, mapi.TypeTime:
		return 8
	case mapi.TypeGUID:
		return 16
	}
	return 0
}

// lengthSize returns the size of one record of the length stream of a
// multi-valued property of variable width, or 0.
func lengthSize(t mapi.PropType) int {
	switch t {
	case mapi.TypeString8, mapi.TypeUnicode:
		return 4
	case mapi.TypeBinary:
		return 8
	}
	return 0
}

// multiple reports whether t is stored as several values, and in which layout.
func multiple(t mapi.PropType) bool {
	return t.Multi() && (elementSize(t.Element()) > 0 || lengthSize(t.Element()) > 0)
}

// terminator returns the number of bytes that end a string of the type.
func terminator(t mapi.PropType) int {
	switch t {
	case mapi.TypeString8:
		return 1
	case mapi.TypeUnicode:
		return 2
	}
	return 0
}

const hexDigits = "0123456789ABCDEF"

func hex8(v uint32) string {
	var b [8]byte
	for i := 7; i >= 0; i-- {
		b[i] = hexDigits[v&15]
		v >>= 4
	}
	return string(b[:])
}

func valueName(tag uint32) string { return valuePrefix + hex8(tag) }

func parseHex8(s string) (uint32, bool) {
	if len(s) != 8 {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	return uint32(v), err == nil
}

// cutPrefix is strings.CutPrefix without regard to ASCII case, which is how
// compound files compare names.
func cutPrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}
