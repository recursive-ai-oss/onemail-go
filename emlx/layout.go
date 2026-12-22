package emlx

import (
	"bytes"
	"strconv"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "emlx"

// The defects.
const (
	// DefectBadByteCount: the file does not start with a line holding a byte
	// count. There is no message, and the whole file is the trailer.
	DefectBadByteCount item.Code = "bad-byte-count"
	// DefectTruncatedMessage: the count reaches past the end of the file. The
	// message is what there is.
	DefectTruncatedMessage item.Code = "truncated-message"
)

// maxCountLine is the longest count line read.
const maxCountLine = 64

// Layout says where the parts of a file are.
type Layout struct {
	// ByteCount is what the first line states, -1 when it states nothing
	// usable.
	ByteCount int64
	// CountLineLength is the length of the first line with its line ending.
	CountLineLength int
	// MessageOffset and MessageLength are the message.
	MessageOffset, MessageLength int64
	// TrailerOffset and TrailerLength are what follows the message, usually
	// the property list.
	TrailerOffset, TrailerLength int64

	Defects []item.Defect
}

// ParseLayout finds the parts of a file of size bytes from head, its start. A
// head of 64 bytes is enough.
func ParseLayout(head []byte, size int64) Layout {
	size = max(size, 0)
	bad := Layout{ByteCount: -1, TrailerLength: size,
		Defects: []item.Defect{{Family: Family, Code: DefectBadByteCount, Offset: 0}}}
	head = head[:min(int64(len(head)), maxCountLine, size)]
	i := bytes.IndexByte(head, '\n')
	if i < 0 {
		return bad
	}
	// Mail pads the count with spaces.
	n, err := strconv.ParseUint(string(bytes.Trim(head[:i], " \t\r")), 10, 63)
	if err != nil {
		return bad
	}
	l := Layout{ByteCount: int64(n), CountLineLength: i + 1, MessageOffset: int64(i + 1)}
	rest := size - l.MessageOffset
	l.MessageLength = min(l.ByteCount, rest)
	l.TrailerOffset = l.MessageOffset + l.MessageLength
	l.TrailerLength = size - l.TrailerOffset
	if l.ByteCount > rest {
		l.Defects = []item.Defect{{Family: Family, Code: DefectTruncatedMessage, Offset: size}}
	}
	return l
}

// Detect reports whether data, the start of a file of size bytes, begins as an
// .emlx file does: a byte count that fits the file, then a message header. A few
// kilobytes are enough.
func Detect(data []byte, size int64) bool {
	l := ParseLayout(data, size)
	if l.ByteCount <= 0 || len(l.Defects) > 0 || l.MessageOffset >= int64(len(data)) {
		return false
	}
	_, ok := eml.ScanHeaderBlock(data[l.MessageOffset:], 0)
	return ok
}
