package mapi

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// The provider identifier of a one-off entry ID (MS-OXCDATA section 2.2.5.1).
var oneOffProvider = GUID{0x81, 0x2B, 0x1F, 0xA4, 0xBE, 0xA3, 0x10, 0x19, 0x9D, 0x6E, 0x00, 0xDD, 0x01, 0x0F, 0x54, 0x02}

// The flags of a one-off entry ID.
const (
	// OneOffUnicode marks strings held as UTF-16LE.
	OneOffUnicode uint16 = 0x8000
	// OneOffNoRichInfo asks for no rich text in mail to the address.
	OneOffNoRichInfo uint16 = 0x0001
)

// OneOff is an address held inside an entry ID, for a recipient that is in no
// address book (MS-OXCDATA section 2.2.5.1).
type OneOff struct {
	Name        string
	AddressType string
	Address     string
	Flags       uint16
}

var errEntryID = errors.New("mapi: malformed entry ID")

// ParseOneOff reads a one-off entry ID. Strings not marked as Unicode are
// decoded with the encoding of the object they come from, given by enc.
func ParseOneOff(b []byte, enc Decoder) (OneOff, error) {
	var o OneOff
	if len(b) < 24 || GUID(b[4:20]) != oneOffProvider {
		return o, errEntryID
	}
	o.Flags = binary.LittleEndian.Uint16(b[22:])
	rest := b[24:]
	for _, s := range []*string{&o.Name, &o.AddressType, &o.Address} {
		if o.Flags&OneOffUnicode != 0 {
			end := 0
			for end+1 < len(rest) && (rest[end] != 0 || rest[end+1] != 0) {
				end += 2
			}
			if end+1 >= len(rest) {
				return o, errEntryID
			}
			*s, rest = utf16String(rest[:end]), rest[end+2:]
			continue
		}
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return o, errEntryID
		}
		*s, _ = enc.Decode(rest[:end])
		rest = rest[end+1:]
	}
	return o, nil
}

// EntryID returns the one-off entry ID of the address, with its strings in
// UTF-16LE: [OneOffUnicode] is set whatever Flags says.
func (o OneOff) EntryID() []byte {
	b := make([]byte, 4, 64)
	b = append(b, oneOffProvider[:]...)
	b = append(b, 0, 0)
	b = binary.LittleEndian.AppendUint16(b, o.Flags|OneOffUnicode)
	for _, s := range []string{o.Name, o.AddressType, o.Address} {
		b = append(append(b, utf16Bytes(s)...), 0, 0)
	}
	return b
}

// ParseEntryList reads a flat entry list, such as PidTagReplyRecipientEntries
// (MS-OXCDATA section 2.3.3). It returns the entry IDs that are whole, and an
// error when the list is damaged.
func ParseEntryList(b []byte) ([][]byte, error) {
	if len(b) < 8 {
		return nil, errEntryID
	}
	count := binary.LittleEndian.Uint32(b)
	rest := b[8:]
	var out [][]byte
	for range count {
		if len(rest) < 4 {
			return out, errEntryID
		}
		n := binary.LittleEndian.Uint32(rest)
		rest = rest[4:]
		if uint64(n) > uint64(len(rest)) {
			return out, errEntryID
		}
		out = append(out, rest[:n])
		// Each entry is padded to a multiple of four bytes.
		rest = rest[min(len(rest), (int(n)+3)&^3):]
	}
	return out, nil
}
