package ndb

import (
	"encoding/binary"

	"recursiveai.org/go/onemail/internal/formaterr"
	"recursiveai.org/go/onemail/item"
)

var le = binary.LittleEndian

// ErrFormat is returned for input that has no usable PST or OST header.
var ErrFormat = formaterr.New("pst: not a PST or OST file")

// Client magic values: what kind of store a file is.
const (
	MagicPST uint16 = 0x4d53
	MagicOST uint16 = 0x4f53
	MagicPAB uint16 = 0x4241
)

// Header sizes.
const (
	headerSizeANSI    = 512
	headerSizeUnicode = 564
)

// Root is the ROOT structure of a header (MS-PST section 2.2.2.5).
type Root struct {
	FileEOF   uint64
	AMapLast  uint64
	AMapFree  uint64
	PMapFree  uint64
	NodeBTree BREF
	BlockTree BREF
	AMapValid uint8
}

// Header is the header of a store (MS-PST section 2.2.2.6).
type Header struct {
	// Layout is told by the version. For versions above 36 [File] decides it
	// from the node B-tree root; [ParseHeader] gives Unicode4K.
	Layout         Layout
	ClientMagic    uint16
	Version        uint16
	ClientVersion  uint16
	PlatformCreate uint8
	PlatformAccess uint8
	// NextBlockBID and NextPageBID are the identifiers to be given out next.
	NextBlockBID uint64
	NextPageBID  uint64
	Unique       uint32
	NodeCounters [32]uint32
	Root         Root
	Sentinel     uint8
	Encryption   Encryption
	// PartialCRCValid and FullCRCValid report the header's checksums. An ANSI
	// header has no full checksum, so FullCRCValid is false there.
	PartialCRCValid bool
	FullCRCValid    bool
}

// ParseHeader reads a header from the first bytes of a file: 512 for an ANSI
// store, 564 for the others. It returns [ErrFormat] when the bytes are too few,
// are not a store header or state a version that is not known.
func ParseHeader(b []byte) (*Header, []item.Defect, error) {
	if len(b) < headerSizeANSI || string(b[:4]) != "!BDN" {
		return nil, nil, ErrFormat
	}
	h := &Header{
		ClientMagic:    le.Uint16(b[8:]),
		Version:        le.Uint16(b[10:]),
		ClientVersion:  le.Uint16(b[12:]),
		PlatformCreate: b[14],
		PlatformAccess: b[15],
	}
	switch v := h.Version; {
	case v == 14 || v == 15:
		h.Layout = ANSI
	case v == 21 || v == 23:
		h.Layout = Unicode
	case v >= 36:
		h.Layout = Unicode4K
	default:
		return nil, nil, ErrFormat
	}
	var defects []item.Defect
	report := func(c item.Code) { defects = append(defects, defect(c, 0)) }

	h.PartialCRCValid = CRC(0, b[8:479]) == le.Uint32(b[4:])
	if !h.PartialCRCValid {
		report(DefectHeaderPartialCRCMismatch)
	}
	var counters int
	if h.Layout == ANSI {
		h.NextBlockBID = uint64(le.Uint32(b[24:]))
		h.NextPageBID = uint64(le.Uint32(b[28:]))
		h.Unique = le.Uint32(b[32:])
		counters = 36
		r := b[164:204]
		h.Root = Root{
			FileEOF:   uint64(le.Uint32(r[4:])),
			AMapLast:  uint64(le.Uint32(r[8:])),
			AMapFree:  uint64(le.Uint32(r[12:])),
			PMapFree:  uint64(le.Uint32(r[16:])),
			NodeBTree: BREF{BID(le.Uint32(r[20:])), int64(le.Uint32(r[24:]))},
			BlockTree: BREF{BID(le.Uint32(r[28:])), int64(le.Uint32(r[32:]))},
			AMapValid: r[36],
		}
		h.Sentinel, h.Encryption = b[460], Encryption(b[461])
	} else {
		if len(b) < headerSizeUnicode {
			return nil, nil, ErrFormat
		}
		h.NextPageBID = le.Uint64(b[32:])
		h.Unique = le.Uint32(b[40:])
		counters = 44
		r := b[180:252]
		h.Root = Root{
			FileEOF:   le.Uint64(r[4:]),
			AMapLast:  le.Uint64(r[12:]),
			AMapFree:  le.Uint64(r[20:]),
			PMapFree:  le.Uint64(r[28:]),
			NodeBTree: BREF{BID(le.Uint64(r[36:])), int64(le.Uint64(r[44:]))},
			BlockTree: BREF{BID(le.Uint64(r[52:])), int64(le.Uint64(r[60:]))},
			AMapValid: r[68],
		}
		h.Sentinel, h.Encryption = b[512], Encryption(b[513])
		h.NextBlockBID = le.Uint64(b[516:])
		h.FullCRCValid = CRC(0, b[8:524]) == le.Uint32(b[524:])
		if !h.FullCRCValid {
			report(DefectHeaderFullCRCMismatch)
		}
	}
	for i := range h.NodeCounters {
		h.NodeCounters[i] = le.Uint32(b[counters+4*i:])
	}
	switch h.ClientMagic {
	case MagicPST, MagicOST, MagicPAB:
	default:
		report(DefectUnknownClientMagic)
	}
	if h.Sentinel != 0x80 {
		report(DefectBadSentinel)
	}
	switch h.Encryption {
	case EncryptionNone, EncryptionPermute, EncryptionCyclic:
	case EncryptionWIP:
		report(DefectProtectedContent)
	default:
		report(DefectUnknownEncryption)
	}
	if v := h.Root.AMapValid; v != 1 && v != 2 {
		report(DefectAMapFlagInvalid)
	}
	return h, defects, nil
}
