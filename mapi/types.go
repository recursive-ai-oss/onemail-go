package mapi

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"recursiveai.org/go/onemail/internal/brief"
)

// PropType is the type of a property value (MS-OXCDATA section 2.11.1). Types
// this package does not know are kept as they are.
type PropType uint16

// The property types. A multi-valued property has the type of its elements
// with [TypeMulti] added.
const (
	TypeUnspecified PropType = 0x0000
	TypeNull        PropType = 0x0001
	TypeInt16       PropType = 0x0002
	TypeInt32       PropType = 0x0003
	TypeFloat32     PropType = 0x0004
	TypeFloat64     PropType = 0x0005
	// TypeCurrency is a 64-bit integer count of ten thousandths.
	TypeCurrency PropType = 0x0006
	// TypeAppTime is a floating-point count of days since 30 December 1899.
	TypeAppTime PropType = 0x0007
	TypeError   PropType = 0x000A
	TypeBoolean PropType = 0x000B
	// TypeObject is an embedded message, an OLE object or another storage.
	TypeObject PropType = 0x000D
	TypeInt64  PropType = 0x0014
	// TypeString8 is text in the item's code page.
	TypeString8 PropType = 0x001E
	// TypeUnicode is UTF-16LE text.
	TypeUnicode PropType = 0x001F
	// TypeTime is a FILETIME: 100 ns ticks since 1601 in UTC.
	TypeTime        PropType = 0x0040
	TypeGUID        PropType = 0x0048
	TypeServerID    PropType = 0x00FB
	TypeRestriction PropType = 0x00FD
	TypeRuleAction  PropType = 0x00FE
	TypeBinary      PropType = 0x0102

	// TypeMulti marks a property with several values of the type it is added
	// to.
	TypeMulti PropType = 0x1000
)

// Multi reports whether the type holds several values.
func (t PropType) Multi() bool { return t&TypeMulti != 0 }

// Element returns the type of one value: t without [TypeMulti].
func (t PropType) Element() PropType { return t &^ TypeMulti }

// IsString reports whether the values are text.
func (t PropType) IsString() bool {
	e := t.Element()
	return e == TypeString8 || e == TypeUnicode
}

// FixedSize returns the number of bytes of each value of a fixed-size type, and
// 0 for a type of variable size or an unknown one.
func (t PropType) FixedSize() int {
	switch t.Element() {
	case TypeInt16:
		return 2
	case TypeBoolean:
		return 1
	case TypeInt32, TypeFloat32, TypeError:
		return 4
	case TypeFloat64, TypeCurrency, TypeAppTime, TypeInt64, TypeTime:
		return 8
	case TypeGUID:
		return 16
	}
	return 0
}

var typeNames = map[PropType]string{
	TypeUnspecified: "unspecified", TypeNull: "null", TypeInt16: "int16", TypeInt32: "int32",
	TypeFloat32: "float32", TypeFloat64: "float64", TypeCurrency: "currency", TypeAppTime: "app-time",
	TypeError: "error", TypeBoolean: "boolean", TypeObject: "object", TypeInt64: "int64",
	TypeString8: "string8", TypeUnicode: "unicode", TypeTime: "time", TypeGUID: "guid",
	TypeServerID: "server-id", TypeRestriction: "restriction", TypeRuleAction: "rule-action",
	TypeBinary: "binary",
}

// Known reports whether the type is one MS-OXCDATA defines. Of the
// multi-valued forms it knows those of the numbers, currency, times, GUIDs,
// strings and binary.
func (t PropType) Known() bool {
	if t.Multi() {
		switch t.Element() {
		case TypeInt16, TypeInt32, TypeFloat32, TypeFloat64, TypeCurrency, TypeAppTime,
			TypeInt64, TypeString8, TypeUnicode, TypeTime, TypeGUID, TypeBinary:
			return true
		}
		return false
	}
	_, ok := typeNames[t]
	return ok
}

// String returns a lower-case name such as "int32" or "multi-unicode", or the
// number in hexadecimal for an unknown type.
func (t PropType) String() string {
	if !t.Known() {
		return fmt.Sprintf("0x%04x", uint16(t))
	}
	if t.Multi() {
		return "multi-" + typeNames[t.Element()]
	}
	return typeNames[t]
}

// Tag is a property tag: the property ID in the high half and the type in the
// low one (MS-OXCDATA section 2.9).
type Tag uint32

// MakeTag joins an ID and a type.
func MakeTag(id ID, t PropType) Tag { return Tag(uint32(id)<<16 | uint32(t)) }

// ID returns the property ID.
func (t Tag) ID() ID { return ID(t >> 16) }

// Type returns the value type.
func (t Tag) Type() PropType { return PropType(t) }

// String returns the tag as "0x0037001F".
func (t Tag) String() string { return fmt.Sprintf("0x%08X", uint32(t)) }

// ID is a property ID. IDs from 0x8000 up stand for named properties, and mean
// nothing outside the file that assigned them: find those by [PropertyName].
type ID uint16

// Named reports whether the ID is in the range of named properties.
func (id ID) Named() bool { return id >= 0x8000 }

// String returns the ID as "0x0037".
func (id ID) String() string { return fmt.Sprintf("0x%04X", uint16(id)) }

// Key says which property is meant: an [ID] or a [PropertyName].
type Key interface {
	String() string
	key()
}

func (ID) key()           {}
func (PropertyName) key() {}

// PropertyName is the identity of a named property: a property set and either
// a number (a "long ID") or a string (MS-OXCDATA section 2.6.1). Values are
// comparable.
type PropertyName struct {
	Set GUID
	// LID is the number, used when Name is "".
	LID uint32
	// Name is the string name, "" for a numbered property.
	Name string
}

// String returns the set and the name, such as
// "00062002-0000-0000-c000-000000000046/0x8208". A name of more than 256
// bytes is cut and ends in an ellipsis, here and in loss reports.
func (n PropertyName) String() string {
	if n.Name != "" {
		return n.Set.String() + "/" + brief.Name(n.Name)
	}
	return fmt.Sprintf("%s/0x%04X", n.Set, n.LID)
}

// GUID is a globally unique identifier, held in the order files store it: the
// first three fields little-endian (MS-DTYP section 2.3.4).
type GUID [16]byte

// String returns the lower-case form "00062002-0000-0000-c000-000000000046".
func (g GUID) String() string {
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", binary.LittleEndian.Uint32(g[0:]),
		binary.LittleEndian.Uint16(g[4:]), binary.LittleEndian.Uint16(g[6:]), g[8:10], g[10:16])
}

// ParseGUID reads the form [GUID.String] writes, in either case, with or
// without braces.
func ParseGUID(s string) (GUID, error) {
	var g GUID
	t := strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
	if len(t) != 36 || t[8] != '-' || t[13] != '-' || t[18] != '-' || t[23] != '-' {
		return g, errBadGUID
	}
	b, err := hex.DecodeString(t[:8] + t[9:13] + t[14:18] + t[19:23] + t[24:])
	if err != nil {
		return g, errBadGUID
	}
	g = GUID{b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6]}
	copy(g[8:], b[8:])
	return g, nil
}

var errBadGUID = errors.New("mapi: not a GUID")

func guid(s string) GUID {
	g, err := ParseGUID(s)
	if err != nil {
		panic(err)
	}
	return g
}
