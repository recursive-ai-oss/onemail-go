package compose

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
)

func FuzzParseConversationIndex(f *testing.F) {
	f.Add(NewConversationIndex(clock, [16]byte{1}))
	f.Add(append(NewConversationIndex(clock, [16]byte{}), 0xFF, 0xFF, 0xFF, 0xFF, 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		x, err := ParseConversationIndex(b)
		if err != nil {
			return
		}
		if len(x.Levels) != (len(b)-22)/5 || !bytes.Equal(NewConversationIndex(x.Start, x.ID), b[:22]) {
			t.Fatalf("%x read as %+v", b, x)
		}
		out, _, err := AppendConversationIndex(b, x.Start.Add(time.Hour), 1)
		if err != nil || !bytes.HasPrefix(out, b) {
			t.Fatal(err)
		}
	})
}

// Any original can be answered and forwarded, and what results can be written.
func FuzzCompose(f *testing.F) {
	f.Add([]byte(original))
	f.Add([]byte("From: =?utf-8?q?a=0D=0AX:?= <a@b>\r\nTo: \"a b\"@c, <@>\r\nSubject: Re[2]: x\r\nThread-Index: AQ==\r\nContent-Type: text/html\r\n\r\n<body a='>'><img src=cid:%41></body>"))
	f.Add([]byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: message/rfc822\r\n\r\nSubject: in\r\n\r\nx\r\n--b\r\nContent-Type: a/(\r\nContent-ID: <a b>\r\nContent-Disposition: attachment; filename*=utf-8''%0D%0A\r\n\r\ny\r\n--b--"))
	f.Add([]byte("Subject: " + strings.Repeat("W", 1000) + "\r\n\r\nx"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := eml.Parse(data)
		if err != nil {
			return
		}
		for _, run := range []struct {
			make func() (*Result, error)
		}{
			{func() (*Result, error) { return ReplyAll(m, WithAttachments()) }},
			{func() (*Result, error) { return Forward(m, WithUTF8Headers(), WithConversationIndex(IndexAlways)) }},
			{func() (*Result, error) { return Forward(m, AsAttachment()) }},
		} {
			res, err := run.make()
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := res.Message.WriteTo(&out); err != nil {
				t.Fatal(err)
			}
		}
	})
}
