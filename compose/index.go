package compose

import (
	"encoding/binary"
	"errors"
	"slices"
	"time"
)

// A conversation index (PidTagConversationIndex, the Thread-Index field) is a
// 22-byte header and five bytes for every answer (MS-OXOMSG 2.2.1.3).
//
// The specification draws the header as a reserved byte 0x01 and a 40-bit
// time. Outlook writes the first six bytes of the FILETIME instead, whose first
// byte is 0x01 for every date from 1829 to 2057; that form is read and written
// here.
const (
	indexHeader = 22
	indexLevel  = 5
	// An index that would grow past this is kept as it is.
	indexFull = 255
	// A longer one than this is not copied into a header at all.
	indexMax = 512
)

// ErrConversationIndex reports bytes that are not a conversation index.
var ErrConversationIndex = errors.New("compose: not a conversation index")

// ConversationIndex is a decoded conversation index.
type ConversationIndex struct {
	// Start is when the conversation began, to about 6.5 ms.
	Start time.Time
	// ID is the conversation's GUID, in the order stored.
	ID [16]byte
	// Levels holds one entry for each answer, oldest first.
	Levels []IndexLevel
}

// IndexLevel is one answer in a [ConversationIndex].
type IndexLevel struct {
	// DeltaCode says which bits of the time difference Delta holds.
	DeltaCode bool
	// Delta is the 31-bit time difference from the start.
	Delta uint32
	// Random tells apart answers made at the same time.
	Random byte
}

// Elapsed is the time from the start that the level records, in units of
// 100 nanoseconds. Its precision is about 26 ms, or 0.84 s with DeltaCode.
func (l IndexLevel) Elapsed() uint64 {
	if l.DeltaCode {
		return uint64(l.Delta) << 23
	}
	return uint64(l.Delta) << 18
}

// ParseConversationIndex decodes a conversation index.
func ParseConversationIndex(b []byte) (ConversationIndex, error) {
	var x ConversationIndex
	if len(b) < indexHeader || (len(b)-indexHeader)%indexLevel != 0 || b[0] != 0x01 {
		return x, ErrConversationIndex
	}
	var ft [8]byte
	copy(ft[:6], b)
	x.Start = fromFiletime(binary.BigEndian.Uint64(ft[:]))
	copy(x.ID[:], b[6:indexHeader])
	for p := b[indexHeader:]; len(p) >= indexLevel; p = p[indexLevel:] {
		v := binary.BigEndian.Uint32(p)
		x.Levels = append(x.Levels, IndexLevel{DeltaCode: v&0x80000000 != 0, Delta: v & 0x7FFFFFFF, Random: p[4]})
	}
	return x, nil
}

// NewConversationIndex returns the index of a conversation that starts at
// start: a header with no level.
func NewConversationIndex(start time.Time, id [16]byte) []byte {
	var ft [8]byte
	binary.BigEndian.PutUint64(ft[:], toFiletime(start))
	return append(append(make([]byte, 0, indexHeader), ft[:6]...), id[:]...)
}

// AppendConversationIndex returns index with a level for an answer made at t;
// index is not changed. An index with no room for another level (255 bytes) is
// returned as it is. clamped reports that t is before the conversation's start,
// which is recorded as no time passed.
func AppendConversationIndex(index []byte, t time.Time, random byte) (out []byte, clamped bool, err error) {
	x, err := ParseConversationIndex(index)
	if err != nil {
		return nil, false, err
	}
	if len(index)+indexLevel > indexFull {
		return slices.Clone(index), false, nil
	}
	now, start := toFiletime(t), toFiletime(x.Start)
	var diff uint64
	if now < start {
		clamped = true
	} else {
		diff = now - start
	}
	// MS-OXOMSG 2.2.1.3: the shorter shift while the difference is small.
	var v uint32
	if uint32(diff>>32)&0x00FE0000 == 0 {
		v = uint32(diff>>18) & 0x7FFFFFFF
	} else {
		v = uint32(diff>>23)&0x7FFFFFFF | 0x80000000
	}
	out = binary.BigEndian.AppendUint32(append(make([]byte, 0, len(index)+indexLevel), index...), v)
	return append(out, random), clamped, nil
}

// A FILETIME counts 100 ns from 1601; this is that date in Unix seconds.
const filetimeEpoch = -11644473600

func toFiletime(t time.Time) uint64 {
	s := t.Unix()
	// The upper bound keeps the multiplication below from wrapping.
	if s < filetimeEpoch {
		return 0
	}
	if s > filetimeEpoch+1<<60/10_000_000 {
		return 1 << 60
	}
	return uint64(s-filetimeEpoch)*10_000_000 + uint64(t.Nanosecond()/100)
}

func fromFiletime(ft uint64) time.Time {
	return time.Unix(int64(ft/10_000_000)+filetimeEpoch, int64(ft%10_000_000)*100).UTC()
}
