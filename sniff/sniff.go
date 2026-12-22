// Package sniff says what format some bytes or a directory tree hold.
//
// The content decides; [ByName] is for what content cannot tell, such as a
// message with no header block. A format is recognised by how it begins, so a
// cut or damaged file is still named, and a recognised file may yet be refused
// by its reader.
package sniff

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onemail/dbx"
	"recursiveai.org/go/onemail/emlx"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/maildir"
	"recursiveai.org/go/onemail/mbox"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/tnef"
)

// Unknown is the format of what is not recognised.
const Unknown item.Format = ""

// The formats recognised beyond those that [item.Format] names.
const (
	// A compound file that is not an Outlook message.
	CompoundFile item.Format = "compound-file"
	// The JSON and XML forms of iCalendar and vCard.
	JCal  item.Format = "jcal"
	JCard item.Format = "jcard"
	XCal  item.Format = "xcal"
	XCard item.Format = "xcard"
	// Directories.
	DBXStore        item.Format = "dbx-store"
	MaildirFolder   item.Format = "maildir-folder"
	MaildirRoot     item.Format = "maildir-root"
	AppleMailBundle item.Format = "apple-mail-bundle"
)

const (
	headSize = 64 << 10
	// How far into a compound file a message's property stream name is sought.
	compoundScan = 16 << 20
)

// Bytes says what a file holding data is.
func Bytes(data []byte) item.Format {
	// A bytes.Reader has no errors to give.
	f, _ := detect(data[:min(len(data), headSize)], bytes.NewReader(data), int64(len(data)))
	return f
}

// ReaderAt says what the file of size bytes read through r is. The error is
// that of reading r.
func ReaderAt(r io.ReaderAt, size int64) (item.Format, error) {
	head := make([]byte, max(0, min(size, headSize)))
	if n, err := r.ReadAt(head, 0); n < len(head) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return Unknown, err
	}
	return detect(head, r, size)
}

// detect says what a file is from its first bytes, reading further through r
// for the formats that need it.
func detect(head []byte, r io.ReaderAt, size int64) (item.Format, error) {
	switch {
	case bytes.HasPrefix(head, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return compound(r, size)
	case bytes.HasPrefix(head, []byte("!BDN")):
		// MS-PST 2.2.2.6: the client magic is "SM" for a PST, "SO" for an OST.
		if len(head) >= 10 && string(head[8:10]) == "SO" {
			return item.FormatOST, nil
		}
		return item.FormatPST, nil
	case tnef.Detect(head):
		return item.FormatTNEF, nil
	case bytes.HasPrefix(head, []byte("PK")) && olm.Detect(r, size):
		return item.FormatOLM, nil
	case dbx.Detect(head) != dbx.KindUnknown:
		return item.FormatDBX, nil
	}
	if f := text(head); f != Unknown {
		return f, nil
	}
	switch {
	case mbox.Sniff(head):
		return item.FormatMbox, nil
	case emlx.Sniff(head, size):
		return item.FormatEMLX, nil
	case headerField(head):
		return item.FormatEML, nil
	}
	return Unknown, nil
}

// compound tells an Outlook message (MS-OXMSG) from other compound files by the
// name of its property stream.
func compound(r io.ReaderAt, size int64) (item.Format, error) {
	var name []byte
	for _, u := range utf16.Encode([]rune("__properties_version1.0")) {
		name = append(name, byte(u), byte(u>>8))
	}
	buf := make([]byte, headSize+len(name))
	for off := int64(0); off < min(size, compoundScan); off += headSize {
		n, err := r.ReadAt(buf, off)
		if bytes.Contains(buf[:n], name) {
			return item.FormatMSG, nil
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Unknown, err
		}
	}
	return CompoundFile, nil
}

// text recognises the calendar and card formats.
func text(head []byte) item.Format {
	b := bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xEF\xBB\xBF")), " \t\r\n")
	begins := func(s string) bool { return len(b) >= len(s) && strings.EqualFold(string(b[:len(s)]), s) }
	switch {
	case begins("BEGIN:VCALENDAR"):
		return item.FormatICS
	case begins("BEGIN:VCARD"):
		return item.FormatVCard
	case len(b) > 0 && b[0] == '[':
		// RFC 7095 and 7265: an array that starts with the component's name,
		// or an array of such arrays.
		for len(b) > 0 && b[0] == '[' {
			b = bytes.TrimLeft(b[1:], " \t\r\n")
		}
		switch {
		case begins(`"vcalendar"`):
			return JCal
		case begins(`"vcard"`):
			return JCard
		}
	case len(b) > 0 && b[0] == '<':
		d := xml.NewDecoder(bytes.NewReader(b))
		d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
		for range 64 {
			t, err := d.RawToken()
			if err != nil {
				break
			}
			if e, ok := t.(xml.StartElement); ok {
				switch e.Name.Local {
				case "icalendar":
					return XCal
				case "vcards":
					return XCard
				}
				break
			}
		}
	}
	return Unknown
}

// headerField reports a first line that is a header field: a name of printable
// ASCII, blanks as RFC 5322 section 4.5 allows, and a colon.
func headerField(head []byte) bool {
	i := 0
	for i < len(head) && head[i] > ' ' && head[i] < 0x7F && head[i] != ':' {
		i++
	}
	if i == 0 {
		return false
	}
	for i < len(head) && (head[i] == ' ' || head[i] == '\t') {
		i++
	}
	return i < len(head) && head[i] == ':'
}

// FS says what the directory at the root of fsys is: a Maildir folder or root,
// an Apple Mail bundle, an Outlook Express store, or Unknown.
func FS(fsys fs.FS) (item.Format, error) {
	kind, err := maildir.Detect(fsys)
	if err != nil {
		return Unknown, err
	}
	switch kind {
	case maildir.KindFolder:
		return MaildirFolder, nil
	case maildir.KindRoot:
		return MaildirRoot, nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return Unknown, err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.EqualFold(path.Ext(e.Name()), ".dbx") {
			continue
		}
		head, err := readHead(fsys, e.Name())
		if err != nil {
			return Unknown, err
		}
		if dbx.Detect(head) != dbx.KindUnknown {
			return DBXStore, nil
		}
	}
	_, err = emlx.NewBundle(fsys)
	switch {
	case err == nil:
		return AppleMailBundle, nil
	case errors.Is(err, emlx.ErrFormat):
		return Unknown, nil
	}
	return Unknown, err
}

func readHead(fsys fs.FS, name string) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, headSize))
}

var extensions = map[string]item.Format{
	".eml": item.FormatEML, ".msg": item.FormatMSG, ".oft": item.FormatOFT, ".pst": item.FormatPST,
	".ost": item.FormatOST, ".mbox": item.FormatMbox, ".mbx": item.FormatMbox, ".emlx": item.FormatEMLX,
	".olm": item.FormatOLM, ".dbx": item.FormatDBX, ".tnef": item.FormatTNEF, ".ics": item.FormatICS,
	".vcf": item.FormatVCard, ".mht": item.FormatMHTML, ".mhtml": item.FormatMHTML,
}

// ByName says what a file's name claims it is, by its extension in any case, or
// by the name winmail.dat.
func ByName(name string) item.Format {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if strings.EqualFold(name, "winmail.dat") {
		return item.FormatTNEF
	}
	return extensions[strings.ToLower(path.Ext(name))]
}
