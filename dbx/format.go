package dbx

import (
	"bytes"
	"encoding/binary"
	"time"

	"recursiveai.org/go/onemail/charset"
)

// Layout of a file. Every object starts with its own file offset, and pointers
// between objects are file offsets.
const (
	headerSize    = 0x24bc // the fixed header; no object starts before it
	headerEntries = 0xc4   // number of records the main tree holds
	headerRoot    = 0xe4   // root node of the main tree

	nodeSize    = 0x27c
	nodeHeader  = 0x18
	nodeEntry   = 12 // record pointer, child node, records below the child
	nodeEntries = 0x33

	recordHeader = 12

	segmentHeader = 0x10
	segmentText   = 0x200
	segmentSize   = segmentHeader + segmentText
	freedBody     = 0x1fc // the body length a freed segment states
)

var magic = []byte{0xcf, 0xad, 0x12, 0xfe}

var le = binary.LittleEndian

// Kind says what a .dbx file holds.
type Kind uint8

// The kinds. The zero value is KindUnknown: not an Outlook Express file.
const (
	KindUnknown Kind = iota
	// KindMessages is the message database of one folder.
	KindMessages
	// KindFolders is Folders.dbx, the folder list.
	KindFolders
	// KindPOP3UIDL is Pop3uidl.dbx, which records downloaded POP3 messages and
	// holds no mail.
	KindPOP3UIDL
	// KindOffline is Offline.dbx, which queues offline changes and holds no
	// mail.
	KindOffline
)

var kinds = [...]struct {
	name  string
	class string
}{
	KindUnknown:  {"unknown", ""},
	KindMessages: {"messages", "\xc5\xfd\x74\x6f"},
	KindFolders:  {"folders", "\xc6\xfd\x74\x6f"},
	KindPOP3UIDL: {"pop3-uidl", "\xc7\xfd\x74\x6f"},
	KindOffline:  {"offline", "\x30\x9d\xfe\x26"},
}

// String returns the lower-case name of the kind, such as "pop3-uidl".
func (k Kind) String() string {
	if int(k) >= len(kinds) {
		k = KindUnknown
	}
	return kinds[k].name
}

// Detect says what kind of file starts with head. It looks at the first eight
// bytes and returns KindUnknown when there are fewer.
func Detect(head []byte) Kind {
	if len(head) < 8 || !bytes.Equal(head[:4], magic) {
		return KindUnknown
	}
	for k := KindMessages; int(k) < len(kinds); k++ {
		if string(head[4:8]) == kinds[k].class {
			return k
		}
	}
	return KindUnknown
}

// decodeString reads a zero-terminated string in windows-1252. The format does
// not record the code page of the machine that wrote the file.
func decodeString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	// Every byte has a reading in windows-1252, so there are no issues.
	text, _ := charset.Windows1252.Decode(b)
	return text
}

// fileTime converts a Windows FILETIME, 100 ns ticks since 1601 UTC. Zero and
// times after the year 9999 give the zero Time.
func fileTime(ticks uint64) time.Time {
	const perSecond = 10_000_000
	const toUnix = 11_644_473_600
	const max = 265_046_774_400 // 1 January 10000, in seconds since 1601
	seconds := ticks / perSecond
	if ticks == 0 || seconds >= max {
		return time.Time{}
	}
	return time.Unix(int64(seconds)-toUnix, int64(ticks%perSecond)*100).UTC()
}
