package compose_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/olm"
	"recursiveai.org/go/onemail/tnef"
)

// forwarded writes the forward of an item and reads it back: the names of its
// attachments with their decoded bytes, and whether one was reported left out.
func forwarded(t *testing.T, it item.Item, opts ...compose.Option) (map[string]string, bool) {
	t.Helper()
	r, err := compose.Forward(it, opts...)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := r.Message.Root.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	m, err := eml.Parse(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	skipped := slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == compose.DefectAttachmentSkipped })
	return attached(t, m), skipped
}

// attached lists the attachments at every depth, a message by its subject.
func attached(t *testing.T, m item.Item) map[string]string {
	t.Helper()
	out := map[string]string{}
	list, err := m.Attachments()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Embedded != nil {
			inner, err := a.Embedded()
			if err != nil {
				t.Fatal(err)
			}
			subject, _ := inner.Subject()
			out["message "+subject] = ""
			for k, v := range attached(t, inner) {
				out[k] = v
			}
			continue
		}
		if a.Content == nil {
			out[a.FileName] = ""
			continue
		}
		r, err := a.Content.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[a.FileName] = string(data)
	}
	return out
}

func note(subject string) *mapi.Message {
	m := mapi.NewMessage()
	m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
	m.Props.Set(mapi.String(mapi.PidTagSubject, subject))
	m.Props.Set(mapi.String(mapi.PidTagBody, "body of "+subject))
	return m
}

func file(m *mapi.Message, name, data string) {
	m.AddAttachment(mapi.NewAttachment(
		mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachByValue)),
		mapi.String(mapi.PidTagAttachLongFilename, name),
		mapi.Binary(mapi.PidTagAttachDataBinary, []byte(data))))
}

func embed(outer, inner *mapi.Message, n int) {
	for range n {
		a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, int32(mapi.AttachEmbeddedMessage)))
		a.SetMessage(inner)
		outer.AddAttachment(a)
	}
}

// A stream that ends inside an attachment's data leaves only part of the file:
// it is not forwarded as if it were the file.
func TestForwardCutTNEF(t *testing.T) {
	m := note("s")
	file(m, "a.bin", "whole")
	file(m, "b.bin", strings.Repeat("z", 100_000))
	var b bytes.Buffer
	if _, err := tnef.Write(&b, m); err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(b.Bytes(), bytes.Repeat([]byte("z"), 100))
	f, err := tnef.Parse(b.Bytes()[:at+50_000])
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range [][]compose.Option{nil, {compose.AsAttachment()}} {
		got, skipped := forwarded(t, f.Message(), opts...)
		if _, sent := got["b.bin"]; sent || !skipped || got["a.bin"] != "whole" {
			t.Errorf("%d options: sent %d bytes of the cut file, reported %v", len(opts), len(got["b.bin"]), skipped)
		}
	}
}

func TestForwardPartialEMLX(t *testing.T) {
	m, err := eml.Parse([]byte("Subject: s\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\n\r\nhello\r\n--b\r\nContent-Type: application/pdf; name=a.pdf\r\nContent-Disposition: attachment\r\n" +
		"X-Apple-Content-Length: 1234\r\n\r\n\r\n--b\r\nContent-Type: text/csv; name=empty.csv\r\nContent-Disposition: attachment\r\n\r\n\r\n--b--\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, skipped := forwarded(t, m)
	if _, sent := got["a.pdf"]; sent || !skipped {
		t.Errorf("the part kept elsewhere: %v, reported %v", got, skipped)
	}
	if _, sent := got["empty.csv"]; !sent {
		t.Errorf("an empty file is a file: %v", got)
	}
	// Attached whole, the message goes byte for byte and what it lacks is said.
	if _, skipped := forwarded(t, m, compose.AsAttachment()); !skipped {
		t.Error("attached: nothing reported")
	}
	// Converted to an Outlook message, the empty part is not the file.
	out, report, err := convert.FromMIME(m)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := out.AttachmentTable()
	if len(list) != 1 || !slices.ContainsFunc(report, func(l item.Loss) bool { return l.Code == convert.CodeAttachmentWithoutData }) {
		t.Errorf("FromMIME: %d attachments, %v", len(list), report)
	}
}

func TestForwardKeepsAttachedMessages(t *testing.T) {
	inner := note("inner")
	file(inner, "deep.txt", "deep")
	middle := note("middle")
	file(middle, "mid.txt", "mid")
	embed(middle, inner, 1)
	outer := note("outer")
	embed(outer, middle, 1)
	var b bytes.Buffer
	if _, err := msg.Write(&b, outer); err != nil {
		t.Fatal(err)
	}
	f, err := msg.NewFile(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range [][]compose.Option{nil, {compose.AsAttachment()}} {
		got, skipped := forwarded(t, f.Message(), opts...)
		_, m := got["message middle"]
		_, i := got["message inner"]
		if !m || !i || got["mid.txt"] != "mid" || got["deep.txt"] != "deep" || skipped {
			t.Errorf("%d options: %q, reported %v", len(opts), got, skipped)
		}
	}
}

func olmRecord(t *testing.T, stored []byte, damage bool, opts ...olm.Option) item.Item {
	t.Helper()
	const dir = "Local/com.microsoft.__Messages/Inbox/"
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(name string, method uint16, data []byte) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	at := func(name, url string) string {
		return `<messageAttachment OPFAttachmentName="` + name + `" OPFAttachmentURL="` + url + `"/>`
	}
	put(dir+"message_00001.xml", zip.Deflate, []byte(`<?xml version="1.0"?><emails><email><OPFMessageCopySubject>archived</OPFMessageCopySubject>`+
		`<OPFMessageCopyAttachmentList>`+at("a.txt", dir+"com.microsoft.__Attachments/a.txt")+
		at("b.bin", dir+"com.microsoft.__Attachments/b.bin")+at("gone.txt", dir+"com.microsoft.__Attachments/gone.txt")+
		`</OPFMessageCopyAttachmentList></email></emails>`))
	put(dir+"com.microsoft.__Attachments/a.txt", zip.Store, []byte("first"))
	put(dir+"com.microsoft.__Attachments/b.bin", zip.Store, stored)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	if damage {
		// One stored byte changes, so the checksum no longer matches.
		data[bytes.Index(data, stored)] ^= 1
	}
	a, err := olm.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	for m, err := range a.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	t.Fatal("no record")
	return nil
}

func TestForwardArchiveEntries(t *testing.T) {
	stored := []byte(strings.Repeat("stored ", 100))
	for _, damage := range []bool{false, true} {
		for _, opts := range [][]compose.Option{nil, {compose.AsAttachment()}} {
			got, skipped := forwarded(t, olmRecord(t, stored, damage), opts...)
			_, sent := got["b.bin"]
			_, gone := got["gone.txt"]
			if got["a.txt"] != "first" || sent == damage || gone || !skipped {
				t.Errorf("damage %v, %d options: %v, reported %v", damage, len(opts), got, skipped)
			}
		}
	}
}

// Bytes that are all there but fail their checksum are carried, where the
// source can give them: the archive reports the damage.
func TestForwardFailedChecksum(t *testing.T) {
	stored := []byte(strings.Repeat("stored ", 100))
	got, _ := forwarded(t, olmRecord(t, stored, true, olm.WithRecovery()))
	if len(got["b.bin"]) != len(stored) {
		t.Errorf("%d bytes of %d sent", len(got["b.bin"]), len(stored))
	}
}

// zeros is content of n bytes that holds none of them.
type zeros int64

func (z zeros) Size() (int64, error) { return int64(z), nil }
func (z zeros) Open() (io.ReadCloser, error) {
	return io.NopCloser(io.LimitReader(zeroReader{}, int64(z))), nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// A forward checks its attachments without holding them.
func TestForwardDoesNotHoldAttachments(t *testing.T) {
	nobody := []eml.Address{{Addr: "a@example.com"}}
	d := eml.Draft{From: nobody, To: nobody, Text: "t"}
	for i := range 4 {
		d.Attachments = append(d.Attachments, eml.Attachment{FileName: fmt.Sprint(i, ".bin"), Content: zeros(32 << 20)})
	}
	m, err := d.Message()
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := compose.Forward(m, compose.WithLimits(compose.Limits{MaxCarriedBytes: 1 << 30}))
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if n := (after.TotalAlloc - before.TotalAlloc) >> 20; n > 16 {
		t.Errorf("composing allocated %d MiB for 128 MiB of attachments, %v", n, r.Defects)
	}
}

// A message built to repeat or contain itself is forwarded in bounded work.
func TestForwardRepeatedMessages(t *testing.T) {
	self := note("self")
	embed(self, self, 40)
	doubling := note("d")
	for range 30 {
		o := note("d")
		embed(o, doubling, 2)
		doubling = o
	}
	big := note("big")
	big.Props.Set(mapi.String(mapi.PidTagBody, strings.Repeat("b", 1<<20)))
	repeated := note("r")
	embed(repeated, big, 2000)
	for name, m := range map[string]*mapi.Message{"self": self, "doubling": doubling, "repeated": repeated} {
		for _, opts := range [][]compose.Option{nil, {compose.AsAttachment()}} {
			opts = append(opts, compose.WithLimits(compose.Limits{MaxCarriedBytes: 4 << 20}))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			r, err := compose.Forward(m, opts...)
			if err != nil {
				t.Fatal(name, err)
			}
			var b bytes.Buffer
			if _, err := r.Message.Root.WriteTo(&b); err != nil {
				t.Fatal(name, err)
			}
			runtime.ReadMemStats(&after)
			if n := (after.TotalAlloc - before.TotalAlloc) >> 20; n > 600 || b.Len() > 8<<20 || len(r.Defects) == 0 {
				t.Errorf("%s: %d MiB allocated, %d written, %v", name, n, b.Len(), r.Defects)
			}
		}
	}
}
