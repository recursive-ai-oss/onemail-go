package bench_test

// OLM and DBX have no Go reader to compare with. Their rows are timed here and
// the files can be handed to any other reader.

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"strings"
	"testing/fstest"

	"recursiveai.org/go/onearchive/zip"
	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/olm"
)

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// olmSpecs have plain ASCII attachment names, as the entry paths do.
func olmSpecs() []spec {
	s := corpusSpecs(150)
	for i := range s {
		s[i].Latin1 = false
		s[i].HTML = ""
	}
	return s
}

// olmFile writes an Outlook for Mac archive: a zip of one XML file for each
// message, with attachments beside them.
func olmFile(specs []spec) ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	add := func(name string, data []byte) error {
		f, err := w.Create(&zip.Header{Name: name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	const folder = "Local/com.microsoft.__Messages/Inbox/"
	for i, s := range specs {
		var list strings.Builder
		for j, a := range s.Atts {
			path := fmt.Sprintf("%scom.microsoft.__Attachments/a_%05d_%d", folder, i, j)
			if err := add(path, a.Data); err != nil {
				return nil, err
			}
			fmt.Fprintf(&list, `<messageAttachment OPFAttachmentName="%s" OPFAttachmentContentType="%s" OPFAttachmentURL="%s"/>`,
				escape(a.Name), a.Type, path)
		}
		record := `<?xml version="1.0" encoding="UTF-8"?><emails elementCount="1"><email>` +
			"<OPFMessageCopySubject>" + escape(s.Subject) + "</OPFMessageCopySubject>" +
			fmt.Sprintf(`<OPFMessageCopyFromAddresses><emailAddress OPFContactEmailAddressAddress="%s" OPFContactEmailAddressName="%s"/></OPFMessageCopyFromAddresses>`,
				s.From.Addr, escape(s.From.Name)) +
			"<OPFMessageCopyBody>" + escape(s.Text) + "</OPFMessageCopyBody>"
		if list.Len() > 0 {
			record += "<OPFMessageCopyAttachmentList>" + list.String() + "</OPFMessageCopyAttachmentList>"
		}
		record += "</email></emails>"
		if err := add(fmt.Sprintf("%smessage_%05d.xml", folder, i), []byte(record)); err != nil {
			return nil, err
		}
	}
	err := w.Close()
	return buf.Bytes(), err
}

func olmOurs(data []byte, keep taker) (out []storeMsg, err error) {
	a, err := olm.NewFile(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	defer a.Close()
	for it, err := range a.Messages() {
		if err != nil {
			return nil, err
		}
		got, err := itemSum(it, keep)
		if err != nil {
			return nil, err
		}
		sender := ""
		if len(got.From) > 0 {
			sender = got.From[0].Name
		}
		out = append(out, storeMsg{got.Subject, sender, got.Text, got.Atts})
	}
	return out, nil
}

// --- DBX: a small writer of Outlook Express stores, from the public format
// notes.

const (
	dbxHeader  = 0x24bc
	dbxNode    = 0x27c
	dbxSegment = 0x210
)

var dbxClasses = map[string]string{"messages": "\xc5\xfd\x74\x6f", "folders": "\xc6\xfd\x74\x6f"}

type dbxFile struct{ b []byte }

func newDBX(kind string) *dbxFile {
	b := make([]byte, dbxHeader)
	copy(b, "\xcf\xad\x12\xfe"+dbxClasses[kind])
	return &dbxFile{b}
}

func (d *dbxFile) at() uint32 { return uint32(len(d.b)) }

func (d *dbxFile) u32(v ...uint32) {
	for _, x := range v {
		d.b = binary.LittleEndian.AppendUint32(d.b, x)
	}
}

// chain writes text as consecutive segments and returns the first.
func (d *dbxFile) chain(text []byte) uint32 {
	first := d.at()
	for {
		n, next := min(len(text), 0x200), uint32(0)
		if len(text) > n {
			next = d.at() + dbxSegment
		}
		d.u32(d.at(), 0x200, uint32(n), next)
		d.b = append(d.b, text[:n]...)
		d.b = append(d.b, make([]byte, 0x200-n)...)
		if text = text[n:]; len(text) == 0 {
			return first
		}
	}
}

// record writes fields: integers are held in the entry, strings in the data
// area.
func (d *dbxFile) record(fields ...any) uint32 {
	var entries, data []byte
	for i := 0; i < len(fields); i += 2 {
		number := byte(fields[i].(int))
		switch v := fields[i+1].(type) {
		case int:
			entries = append(entries, number|0x80, byte(v), byte(v>>8), byte(v>>16))
		case uint32:
			entries = append(entries, number|0x80, byte(v), byte(v>>8), byte(v>>16))
		case string:
			entries = append(entries, number, byte(len(data)), byte(len(data)>>8), 0)
			data = append(append(data, v...), 0)
		}
	}
	at := d.at()
	d.u32(at, uint32(len(entries)+len(data)))
	d.b = append(d.b, 0, 0, byte(len(entries)/4), 1)
	d.b = append(append(d.b, entries...), data...)
	return at
}

// index finishes the file with the records in a chain of index nodes.
func (d *dbxFile) index(records []uint32) []byte {
	var root uint32
	for end := len(records); end > 0; {
		start := max(end-0x33, 0)
		at := d.at()
		d.u32(at, 0, 0, 0)
		d.b = append(d.b, 0, byte(end-start), 0, 0)
		d.u32(0)
		for i, r := range records[start:end] {
			child := uint32(0)
			if i == end-start-1 {
				child = root
			}
			d.u32(r, child, 0)
		}
		d.b = append(d.b, make([]byte, int(at)+dbxNode-len(d.b))...)
		root, end = at, start
	}
	binary.LittleEndian.PutUint32(d.b[0xc4:], uint32(len(records)))
	binary.LittleEndian.PutUint32(d.b[0xe4:], root)
	return d.b
}

func dbxSpecs() []spec { return corpusSpecs(150) }

func dbxStore(specs []spec) fstest.MapFS {
	folders := newDBX("folders")
	list := []uint32{
		folders.record(0, 0, 1, 0xffffff, 2, "Outlook Express"),
		folders.record(0, 1, 1, 0, 2, "Inbox", 3, "Inbox.dbx"),
	}
	messages := newDBX("messages")
	var records []uint32
	for i, s := range specs {
		text := render(s)
		records = append(records, messages.record(0, i, 1, 0x80, 4, messages.chain(text), 8, "Note", 0x11, len(text)))
	}
	return fstest.MapFS{
		"Folders.dbx": {Data: folders.index(list)},
		"Inbox.dbx":   {Data: messages.index(records)},
	}
}

func dbxOurs(fsys fstest.MapFS, keep taker) (out []mimeSum, err error) {
	s, err := dbx.NewStore(fsys)
	if err != nil {
		return nil, err
	}
	for _, folder := range s.Folders() {
		for m, err := range folder.Messages() {
			if err != nil {
				return nil, err
			}
			it, err := m.Item()
			if err != nil {
				return nil, err
			}
			got, err := itemSum(it, keep)
			if err != nil {
				return nil, err
			}
			out = append(out, normal(got))
		}
	}
	return out, nil
}

func init() {
	register("ReadOLM", func() ([]row, error) {
		specs := olmSpecs()
		data, err := olmFile(specs)
		if err != nil {
			return nil, err
		}
		return []row{{name: "enumerate-extract", bytes: int64(len(data)), contenders: []contender{{
			name: ours,
			check: func() error {
				got, err := olmOurs(data, true)
				if err != nil {
					return err
				}
				return checkStore(got, specs)
			},
			run: func() error {
				_, err := olmOurs(data, false)
				return err
			},
		}}}}, nil
	})

	register("ReadDBX", func() ([]row, error) {
		specs := dbxSpecs()
		store := dbxStore(specs)
		var size int64
		for _, f := range store {
			size += int64(len(f.Data))
		}
		return []row{{name: "enumerate-extract", bytes: size, contenders: []contender{{
			name: ours,
			check: func() error {
				got, err := dbxOurs(store, true)
				if err != nil {
					return err
				}
				want := make([]mimeSum, len(specs))
				for i, s := range specs {
					want[i] = wantMIME(s)
				}
				return same(got, want)
			},
			run: func() error {
				_, err := dbxOurs(store, false)
				return err
			},
		}}}}, nil
	})
}
