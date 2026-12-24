package smtp_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/smtp"
)

// A part declared binary keeps its line breaks, whatever form the message is
// given in: it goes unaltered with BINARYMIME, and otherwise is encoded byte
// for byte or the message is refused.
func TestBinaryPart(t *testing.T) {
	const content = "\x00a\nb\rc\r\n"
	const part = "--b\r\nContent-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\n\r\n" +
		content + "\r\n--b--\r\n"
	const head = "From: a@example.test\r\nTo: b@example.test\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n"
	const whole = head + "\r\n" + part
	const declared = head + "Content-Transfer-Encoding: binary\r\n\r\n" + part
	binary := []string{"CHUNKING", "BINARYMIME"}

	for name, c := range map[string]struct {
		m   *smtp.Message
		ext []string
		// want is in what arrives; empty when the message is refused.
		want string
	}{
		"bytes":                  {smtp.FromBytes([]byte(whole)), binary, content},
		"tree":                   {smtp.FromMessage(parse(t, whole)), binary, content},
		"bytes encoded":          {smtp.FromBytes([]byte(whole)), nil, "AGEKYg1jDQo="},
		"tree encoded":           {smtp.FromMessage(parse(t, whole)), []string{"BINARYMIME"}, "AGEKYg1jDQo="},
		"reader declared":        {smtp.FromReader(strings.NewReader(declared), -1), binary, content},
		"reader declared, plain": {smtp.FromReader(strings.NewReader(declared), -1), nil, ""},
		"reader":                 {smtp.FromReader(strings.NewReader(whole), -1), binary, ""},
		"reader, plain":          {smtp.FromReader(strings.NewReader(whole), int64(len(whole))), nil, ""},
		"reader, chunked":        {smtp.FromReader(strings.NewReader(whole), -1), []string{"CHUNKING"}, ""},
		"reader, far in": {smtp.FromReader(strings.NewReader(head+"\r\n--b\r\n\r\n"+
			strings.Repeat("text\r\n", 100_000)+part), -1), binary, ""},
	} {
		s := &server{ext: c.ext}
		client := connect(t, s)
		_, err := client.Send(ctx, c.m)
		if c.want != "" {
			client.Close()
			<-s.done
			if err != nil || !strings.Contains(s.data.String(), c.want) {
				t.Errorf("%s: %v, %q", name, err, s.data.String())
			}
			continue
		}
		if !errors.Is(err, smtp.ErrDowngradeRefused) {
			t.Errorf("%s: %v", name, err)
		}
		client.Close()
		<-s.done
		if strings.Contains(s.data.String(), "a\r\nb") {
			t.Errorf("%s: line breaks rewritten", name)
		}
	}
	// A multipart from a reader without binary parts is sent as ever.
	s := &server{}
	plain := head + "\r\n--b\r\n\r\nContent-Transfer-Encoding: binary\r\n--b--\r\n"
	send(t, connect(t, s), smtp.FromReader(strings.NewReader(plain), -1))
}
