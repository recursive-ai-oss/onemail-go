package dbx_test

import (
	"bytes"
	"strings"
	"testing/fstest"

	"encoding/binary"
)

// A small writer of synthetic stores, from the public format notes.

const (
	headerSize = 0x24bc
	nodeSize   = 0x27c
	segSize    = 0x210
)

var classes = map[string]string{
	"messages": "\xc5\xfd\x74\x6f",
	"folders":  "\xc6\xfd\x74\x6f",
	"offline":  "\x30\x9d\xfe\x26",
}

type builder struct{ b []byte }

func newBuilder(kind string) *builder {
	b := make([]byte, headerSize)
	copy(b, "\xcf\xad\x12\xfe"+classes[kind])
	return &builder{b}
}

func (d *builder) at() uint32 { return uint32(len(d.b)) }

func (d *builder) u32(v ...uint32) {
	for _, x := range v {
		d.b = binary.LittleEndian.AppendUint32(d.b, x)
	}
}

func (d *builder) segment(text string, next uint32) uint32 {
	at := d.at()
	d.u32(at, 0x200, uint32(len(text)), next)
	d.b = append(d.b, text...)
	d.b = append(d.b, make([]byte, 0x200-len(text))...)
	return at
}

// chain writes text as consecutive segments and returns the first.
func (d *builder) chain(text string) uint32 {
	first := d.at()
	for len(text) > 0x200 {
		d.segment(text[:0x200], d.at()+segSize)
		text = text[0x200:]
	}
	d.segment(text, 0)
	return first
}

// record writes fields in the order given: int values are held in the entry,
// strings and byte slices in the data area.
func (d *builder) record(fields ...any) uint32 {
	var entries, data []byte
	for i := 0; i < len(fields); i += 2 {
		number := byte(fields[i].(int))
		switch v := fields[i+1].(type) {
		case int:
			entries = append(entries, number|0x80, byte(v), byte(v>>8), byte(v>>16))
			continue
		case uint32:
			entries = append(entries, number|0x80, byte(v), byte(v>>8), byte(v>>16))
			continue
		case string:
			entries = append(entries, number, byte(len(data)), byte(len(data)>>8), 0)
			data = append(append(data, v...), 0)
		case []byte:
			entries = append(entries, number, byte(len(data)), byte(len(data)>>8), 0)
			data = append(data, v...)
		}
	}
	at := d.at()
	d.u32(at, uint32(len(entries)+len(data)))
	d.b = append(d.b, 0, 0, byte(len(entries)/4), 1)
	d.b = append(append(d.b, entries...), data...)
	return at
}

// node writes one index node; left and each entry's child may be 0.
func (d *builder) node(left uint32, entries ...[2]uint32) uint32 {
	at := d.at()
	d.u32(at, 0, left, 0)
	d.b = append(d.b, 0, byte(len(entries)), 0, 0)
	d.u32(0)
	for _, e := range entries {
		d.u32(e[0], e[1], 0)
	}
	d.b = append(d.b, make([]byte, int(at)+nodeSize-len(d.b))...)
	return at
}

func (d *builder) finish(root uint32, count int) []byte {
	binary.LittleEndian.PutUint32(d.b[0xc4:], uint32(count))
	binary.LittleEndian.PutUint32(d.b[0xe4:], root)
	return d.b
}

// index finishes the file with the records in one node, or a chain of them.
func (d *builder) index(records ...uint32) []byte {
	var root uint32
	for end := len(records); end > 0; {
		start := max(end-0x33, 0)
		var entries [][2]uint32
		for _, r := range records[start:end] {
			entries = append(entries, [2]uint32{r, 0})
		}
		if root != 0 {
			entries[len(entries)-1][1] = root
		}
		root = d.node(0, entries...)
		end = start
	}
	return d.finish(root, len(records))
}

func mail(subject string, size int) string {
	s := "From: alice@example.com\r\nSubject: " + subject + "\r\n\r\n"
	if size > len(s) {
		s += strings.Repeat("0123456789abcdef\r\n", size/18+1)[:size-len(s)]
	}
	return s
}

func messagesFile(texts ...string) []byte {
	d := newBuilder("messages")
	var records []uint32
	for i, text := range texts {
		records = append(records, d.record(0, i, 1, 0x80, 4, d.chain(text), 8, "Note", 0x11, len(text)))
	}
	return d.index(records...)
}

func foldersFile() []byte {
	d := newBuilder("folders")
	top := []byte{0xff, 0xff, 0xff, 0xff}
	return d.index(
		d.record(0, 0, 1, top, 2, "Outlook Express"),
		d.record(0, 1, 1, 0, 2, "Inbox", 3, "INBOX.DBX"),
		d.record(0, 2, 1, 1, 2, "Caf\xe9", 3, "Cafe.dbx"),
	)
}

func sampleStore() fstest.MapFS {
	return fstest.MapFS{
		"Folders.dbx": {Data: foldersFile()},
		"Inbox.dbx":   {Data: messagesFile(mail("Lunch", 0))},
		"Cafe.dbx":    {Data: messagesFile(mail("Menu", 1500), mail("Bill", 0))},
		"Old.dbx":     {Data: messagesFile(mail("Kept", 0))},
		"Offline.dbx": {Data: newBuilder("offline").finish(0, 0)},
		"notes.txt":   {Data: bytes.Repeat([]byte("x"), 10)},
	}
}
