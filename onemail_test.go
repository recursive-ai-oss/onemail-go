package onemail

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/sniff"
	"recursiveai.org/go/onemail/tnef"
)

func TestOpenFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		// Windows has no colon in file names: a Maildir there has ";" instead.
		if runtime.GOOS == "windows" {
			name = strings.ReplaceAll(name, ":2,", ";2,")
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func(name string) (item.Format, string, error) {
		s, err := OpenFile(name)
		if err != nil {
			return "", "", err
		}
		defer s.Close()
		var subjects []string
		for m, err := range s.Items() {
			if err != nil {
				return "", "", err
			}
			subject, _ := m.Subject()
			subjects = append(subjects, subject)
		}
		return s.Format(), strings.Join(subjects, ","), nil
	}
	write("box/cur/1.M1.host:2,S", "Subject: kept\n\nx\n")
	write("box/new/.keep", "")
	for _, c := range []struct {
		path     string
		format   item.Format
		subjects string
	}{
		// The content outranks the name, which counts when the content says nothing.
		{write("a.pst", "Subject: mail\n\nx\n"), item.FormatEML, "mail"},
		{write("b.eml", "\nno header block\n"), item.FormatEML, ""},
		{filepath.Join(dir, "box"), sniff.MaildirFolder, "kept"},
	} {
		format, subjects, err := read(c.path)
		if err != nil || format != c.format || subjects != c.subjects {
			t.Errorf("%s: %q %q %v", c.path, format, subjects, err)
		}
	}
	for _, p := range []string{write("notes.txt", "just notes\n"), write("c.ics", "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"), dir} {
		if _, _, err := read(p); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// An item of a PST is converted and answered as the Outlook item it is.
func TestPSTItem(t *testing.T) {
	source, err := OpenFile("pst/testdata/outlook-ansi.pst")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	for m, err := range source.Items() {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := m.(*pst.Message); !ok {
			t.Fatalf("%T", m)
		}
		var out bytes.Buffer
		if _, err := Convert(&out, m, item.FormatEML); err != nil || out.Len() == 0 {
			t.Fatal(err)
		}
		res, err := Reply(m)
		if err != nil || res.Message.Root.Header.Get("Thread-Index") == "" {
			t.Fatal("a reply to an Outlook item has no conversation index", err)
		}
		return
	}
	t.Fatal("no message")
}

func TestRefusals(t *testing.T) {
	m, err := Parse([]byte("Subject: s\n\nx\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []item.Format{item.FormatPST, item.FormatICS, ""} {
		if _, err := Convert(io.Discard, m, to); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("%q: %v", to, err)
		}
	}
	if it, err := Parse([]byte("From a@b Mon Mar  4 09:00:00 2024\nSubject: s\n\nx\n")); it != nil || !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("%v %v", it, err)
	}
	if it, err := Parse([]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1junk")); it != nil || err == nil {
		t.Errorf("%v %v", it, err)
	}
}

func TestTNEFShownByWhatItHolds(t *testing.T) {
	inner := mapi.NewMessage()
	inner.Props.Set(mapi.String(mapi.PidTagBody, "from the stream"))
	var stream bytes.Buffer
	if _, err := tnef.Write(&stream, inner); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		data     []byte
		attached int
	}{{append(stream.Bytes(), "\r\n"...), 0}, {stream.Bytes()[:20], 1}} {
		it, err := Parse([]byte("Content-Type: application/ms-tnef\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			base64.StdEncoding.EncodeToString(c.data) + "\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		attached, err := it.Attachments()
		if err != nil || len(attached) != c.attached {
			t.Fatalf("%d attachments, %v", len(attached), err)
		}
		body, err := it.TextBody()
		if err != nil || (body != nil) != (c.attached == 0) {
			t.Fatalf("body %v, %v", body, err)
		}
	}
}
