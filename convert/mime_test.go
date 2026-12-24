package convert_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

func fromMIME(t testing.TB, data []byte, opts ...convert.Option) (*mapi.Message, item.LossReport) {
	t.Helper()
	m, err := eml.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	out, report, err := convert.FromMIME(m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return out, report
}

func toMIME(t testing.TB, m *mapi.Message, opts ...convert.Option) ([]byte, item.LossReport) {
	t.Helper()
	out, report, err := convert.ToMIME(m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := out.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), report
}

const mail = `From: Alice <alice@example.com>
Sender: Sam <sam@example.com>
To: Team: Bob <bob@example.net>, carol@example.org;
Subject: RE: Figures
Date: Tue, 5 Mar 2024 12:30:45 +0200
Message-ID: <m2@example.com>
References: <m0@example.com> <m1@example.com>
Importance: High
X-Project: plan
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="m"

--m
Content-Type: multipart/alternative; boundary="a"

--a
Content-Type: text/plain; charset=utf-8

Words.
--a
Content-Type: text/html; charset=utf-8

<p>Words.</p>
--a--
--m
Content-Type: application/pdf
Content-Disposition: attachment; filename=a.pdf
Content-Transfer-Encoding: base64

YWJj
--m
Content-Type: message/rfc822

Subject: Inner

Inner body
--m--
`

func names(m *mapi.Message) []string {
	var out []string
	list, _ := m.AttachmentTable()
	for _, a := range list {
		if inner, _ := a.Message(); inner != nil {
			s, _ := inner.Subject()
			out = append(out, "message "+s)
			continue
		}
		r, err := a.Data().Open()
		if err != nil {
			continue
		}
		var b bytes.Buffer
		b.ReadFrom(r)
		r.Close()
		out = append(out, a.FileName()+" "+a.MIMEType()+" "+b.String())
	}
	return out
}

func TestMessageBothWays(t *testing.T) {
	m, _ := fromMIME(t, crlf(mail))
	sender, _ := m.Sender()
	if got := []any{m.Class(), m.From()[0].Addr, sender.Addr, len(m.To()), m.MessageID(), len(m.References())}; got[0] != "IPM.Note" ||
		got[1] != "alice@example.com" || got[2] != "sam@example.com" || got[3] != 2 || got[4] != "m2@example.com" || got[5] != 2 {
		t.Errorf("item: %v", got)
	}
	if p, _ := m.String(mapi.PidTagSubjectPrefix); p != "RE: " {
		t.Errorf("prefix %q", p)
	}
	want := []string{"a.pdf application/pdf abc", "message Inner"}
	if got := names(m); !slices.Equal(got, want) {
		t.Errorf("attachments %q", got)
	}

	first, _ := toMIME(t, m)
	second, _ := toMIME(t, m)
	if !bytes.Equal(first, second) {
		t.Error("the same item gives different bytes")
	}
	for _, opts := range [][]convert.Option{nil, {convert.WithoutTransportHeaders()}, {convert.WithTNEFMessage()}} {
		data, _ := toMIME(t, m, opts...)
		back, _ := fromMIME(t, data)
		for _, k := range []mapi.ID{mapi.PidTagSubject, mapi.PidTagBody, mapi.PidTagInternetMessageId, mapi.PidTagInternetReferences,
			mapi.PidTagSenderEmailAddress, mapi.PidTagSentRepresentingName} {
			a, _ := m.String(k)
			b, _ := back.String(k)
			if a != b {
				t.Errorf("%d options, %v: %q became %q\n%s", len(opts), k, a, b, data)
			}
		}
		h, _ := m.Binary(mapi.PidTagHtml)
		if got, _ := back.Binary(mapi.PidTagHtml); !bytes.Equal(h, got) {
			t.Errorf("html %q", got)
		}
		if got := names(back); !slices.Equal(got, want) {
			t.Errorf("%d options: attachments %q", len(opts), got)
		}
		if len(back.To()) != 2 {
			t.Errorf("to %v", back.To())
		}
	}
}

func TestClearSignedBothWays(t *testing.T) {
	signed := crlf(`Content-Type: multipart/signed; boundary="s"; protocol="application/pkcs7-signature"

--s
Content-Type: text/plain

Signed words.
--s
Content-Type: application/pkcs7-signature

xx
--s--
`)
	m, _ := fromMIME(t, append(crlf("Subject: s\nMIME-Version: 1.0\n"), signed...))
	list, _ := m.AttachmentTable()
	if m.Class() != "IPM.Note.SMIME.MultipartSigned" || len(list) != 1 {
		t.Fatalf("%s, %d attachments", m.Class(), len(list))
	}
	data, _ := toMIME(t, m)
	_, body, _ := bytes.Cut(signed, []byte("\r\n\r\n"))
	if !bytes.HasSuffix(data, body) || !bytes.Contains(data, []byte("Subject: s\r\n")) {
		t.Errorf("the signed bytes changed:\n%s", data)
	}
}

func TestDepthLimits(t *testing.T) {
	nested := crlf("Content-Type: message/rfc822\n\nContent-Type: message/rfc822\n\nSubject: deepest\n\nx\n")
	m, report := fromMIME(t, nested, convert.WithLimits(convert.Limits{MaxEmbeddedDepth: 1}))
	if !slices.ContainsFunc(report, func(l item.Loss) bool { return l.Code == "embedded-message-too-deep" }) {
		t.Error("not reported", report)
	}
	if data, _ := toMIME(t, m); bytes.Contains(data, []byte("deepest")) {
		t.Errorf("converted past the limit: %s", data)
	}

	// A message that holds itself ends at the limit.
	self := message(mapi.String(mapi.PidTagSubject, "loop"))
	a := mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 5))
	a.SetMessageLoader(func() (*mapi.Message, error) { return self, nil })
	self.AddAttachment(a)
	self.AddAttachment(a)
	data, _ := toMIME(t, self, convert.WithLimits(convert.Limits{MaxEmbeddedDepth: 30, MaxMessages: 50}))
	if n := bytes.Count(data, []byte("Subject: loop")); n > 50 {
		t.Errorf("%d messages written", n)
	}
}

// wellFormed checks what every written message keeps.
func wellFormed(t *testing.T, data []byte) {
	head, _, _ := bytes.Cut(data, []byte("\r\n\r\n"))
	for line := range bytes.SplitSeq(head, []byte("\r\n")) {
		if len(line) > 998 || bytes.IndexFunc(line, func(r rune) bool { return r != '\t' && (r < ' ' || r > '~') }) >= 0 {
			t.Fatalf("header line %q", line)
		}
	}
}

func FuzzFromMIME(f *testing.F) {
	f.Add(crlf(mail))
	f.Add(crlf("Content-Type: multipart/signed; boundary=s\n\n--s\n\nx\n--s--\n"))
	f.Add(crlf("X-MS-TNEF-Correlator: k\nContent-Type: application/ms-tnef\nContent-Transfer-Encoding: base64\n\neJ8+IgEAAQaQCAAEAAAAAAABAAEAAQ==\n"))
	f.Add([]byte("Subject: =?utf-8?q?=00=0D=0A?=\nTo: <@>\nReply-To: a\nX-\x00: \xff\n\n\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, _ := fromMIME(t, data)
		out, _ := toMIME(t, m)
		wellFormed(t, out)
		fromMIME(t, out)
	})
}

func FuzzToMIME(f *testing.F) {
	f.Add("To: a@b.example\r\nSubject: s\r\n folded\r\nbad line\r\n", "RE: s\x01", "a@b.example", "text/plain", []byte("<p>x</p>"), []byte{2, 0, 0, 0})
	f.Fuzz(func(t *testing.T, headers, s, address, kind string, html, blob []byte) {
		m := message(
			mapi.String(mapi.PidTagTransportMessageHeaders, headers),
			mapi.String(mapi.PidTagSubject, s),
			mapi.String(mapi.PidTagSentRepresentingName, s),
			mapi.String(mapi.PidTagSentRepresentingAddressType, "SMTP"),
			mapi.String(mapi.PidTagSentRepresentingEmailAddress, address),
			mapi.String(mapi.PidTagInternetMessageId, s),
			mapi.String(mapi.PidTagInReplyToId, address),
			mapi.Binary(mapi.PidTagHtml, html),
			mapi.Binary(mapi.PidTagReplyRecipientEntries, blob),
			mapi.Binary(mapi.PidTagRtfCompressed, blob),
			mapi.Binary(mapi.PidTagConversationIndex, blob),
			mapi.Strings(mapi.PidNameKeywords, s, kind),
			mapi.String(mapi.PropertyName{Set: mapi.PSInternetHeaders, Name: kind}, s),
		)
		m.AddRecipient(mapi.NewRecipient(mapi.Int32(mapi.PidTagRecipientType, 1), mapi.String(mapi.PidTagDisplayName, s),
			mapi.String(mapi.PidTagAddressType, kind), mapi.String(mapi.PidTagEmailAddress, address)))
		m.AddAttachment(mapi.NewAttachment(mapi.Int32(mapi.PidTagAttachMethod, 1), mapi.String(mapi.PidTagAttachLongFilename, s),
			mapi.String(mapi.PidTagAttachMimeTag, kind), mapi.String(mapi.PidTagAttachContentId, s),
			mapi.String(mapi.PidTagAttachContentLocation, address), mapi.Binary(mapi.PidTagAttachDataBinary, blob)))
		for _, opts := range [][]convert.Option{nil, {convert.WithTNEFMessage()}} {
			out, _ := toMIME(t, m, opts...)
			wellFormed(t, out)
			fromMIME(t, out)
		}
	})
}

// RFC 5322 section 2.1.1: no line is longer than 998 characters, the field name
// included. A received line that is longer is folded anew, not copied.
func TestLongReceivedHeaderLine(t *testing.T) {
	name := "X-" + strings.Repeat("n", 400)
	text := strings.Repeat("W", 600)
	id := strings.Repeat("i", 600) + "@a.example"
	var list []string
	for i := range 60 {
		list = append(list, fmt.Sprintf("user%02d@b.example", i))
	}
	m, _ := fromMIME(t, []byte(name+":"+text+"\r\n"+
		"List-"+strings.Repeat("l", 400)+":<"+id+">\r\n"+
		"To:"+strings.Join(list, ",")+"\r\n"+
		"Resent-To:"+strings.Join(list, ",")+"\r\n"+
		"Received:"+strings.Repeat("r", 1100)+"\r\n\r\nbody"))
	out, report := toMIME(t, m)
	wellFormed(t, out)
	back, err := eml.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	h := &back.Root.Header
	if f, _ := h.Lookup(name); f.Text() != text {
		t.Errorf("%d characters of text came back", len(f.Text()))
	}
	if f, _ := h.Lookup("List-" + strings.Repeat("l", 400)); f.Text() != "<"+id+">" {
		t.Errorf("long token: %q", f.Text())
	}
	for _, n := range []string{"To", "Resent-To"} {
		f, _ := h.Lookup(n)
		if got := f.Addresses(); len(got) != len(list) || got[59].Addr != list[59] {
			t.Errorf("%s: %d addresses", n, len(got))
		}
	}
	// Nothing can fold 1100 characters without white space.
	if _, ok := h.Lookup("Received"); ok {
		t.Error("Received was written")
	}
	if !slices.ContainsFunc(report, func(l item.Loss) bool { return l.Name == "Received" && l.Code == convert.CodeValueOutOfRange }) {
		t.Errorf("the loss is not reported: %v", report)
	}
}
