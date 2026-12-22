package msg

import (
	"bytes"
	"encoding/binary"
	"unicode/utf16"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// The sizes of the two fixed structures of a compound file.
const (
	headerBytes         = 512
	directoryEntryBytes = 128
)

var signature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// ParseHeader reads the header at the start of a compound file on its own
// (MS-CFB section 2.2), as a tool does when it searches damaged data for
// message files. It reports false when b is shorter than the 512 bytes of a
// header or does not start with the signature. A header whose fixed fields are
// wrong is returned as stored with a DefectCompoundFileInvalid; a sector size
// outside what a shift of 32 bits can name is given as 0.
func ParseHeader(b []byte) (cfb.Header, []item.Defect, bool) {
	if len(b) < headerBytes || !bytes.Equal(b[:8], signature) {
		return cfb.Header{}, nil, false
	}
	le := binary.LittleEndian
	u16 := func(at int) uint16 { return le.Uint16(b[at:]) }
	u32 := func(at int) uint32 { return le.Uint32(b[at:]) }
	size := func(shift uint16) int {
		if shift > 30 {
			return 0
		}
		return 1 << shift
	}
	h := cfb.Header{
		CLSID: cfb.CLSID(b[8:24]), MinorVersion: u16(24), MajorVersion: u16(26),
		SectorSize: size(u16(30)), MiniSectorSize: size(u16(32)),
		DirectorySectors: u32(40), FATSectors: u32(44), FirstDirectorySector: u32(48),
		TransactionSignature: u32(52), MiniStreamCutoff: u32(56),
		FirstMiniFATSector: u32(60), MiniFATSectors: u32(64),
		FirstDIFATSector: u32(68), DIFATSectors: u32(72),
	}
	for i := range h.DIFAT {
		h.DIFAT[i] = u32(76 + 4*i)
	}
	var defects []item.Defect
	sound := u16(28) == 0xFFFE && h.MiniSectorSize == 64 && h.MiniStreamCutoff == 4096 &&
		(h.MajorVersion == 3 && h.SectorSize == 512 || h.MajorVersion == 4 && h.SectorSize == 4096)
	if !sound {
		defects = []item.Defect{{Family: mapi.Family, Code: DefectCompoundFileInvalid, Offset: -1}}
	}
	return h, defects, true
}

// DirectoryEntry is one entry of a compound file's directory, as stored.
type DirectoryEntry struct {
	// Name ends at its stored length or its first null, whichever is first.
	Name string
	// Type is cfb.TypeStorage, cfb.TypeStream, cfb.TypeRoot or, for an entry
	// not in use or damaged, another value.
	Type  cfb.EntryType
	Color cfb.Color
	// Left, Right and Child are entry numbers; cfb.NoStream is none.
	Left, Right, Child uint32
	ClassID            mapi.GUID
	StateBits          uint32
	// Created and Modified are FILETIME values; 0 is not recorded.
	Created, Modified uint64
	StartSector       uint32
	// Size is the whole 64-bit field. In a version 3 file only its low half
	// counts (MS-CFB section 2.6.1).
	Size uint64
}

// ParseDirectoryEntry reads the 128 bytes of one directory entry at the start
// of b (MS-CFB section 2.6.1), and reports false when b is shorter. It judges
// nothing: what the bytes say is returned.
func ParseDirectoryEntry(b []byte) (DirectoryEntry, bool) {
	if len(b) < directoryEntryBytes {
		return DirectoryEntry{}, false
	}
	le := binary.LittleEndian
	// The stored length counts the terminating null, in bytes of 64.
	units := make([]uint16, 0, 32)
	for i := range min(int(le.Uint16(b[64:])), 64) / 2 {
		u := le.Uint16(b[2*i:])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return DirectoryEntry{
		Name: string(utf16.Decode(units)), Type: cfb.EntryType(b[66]), Color: cfb.Color(b[67]),
		Left: le.Uint32(b[68:]), Right: le.Uint32(b[72:]), Child: le.Uint32(b[76:]),
		ClassID: mapi.GUID(b[80:96]), StateBits: le.Uint32(b[96:]),
		Created: le.Uint64(b[100:]), Modified: le.Uint64(b[108:]),
		StartSector: le.Uint32(b[116:]), Size: le.Uint64(b[120:]),
	}, true
}
