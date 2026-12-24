package convert_test

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf16"

	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/tnef"
)

// HTML held as UTF-16 keeps its last character, with or without a terminator.
func TestUTF16HTMLKeepsItsEnd(t *testing.T) {
	for _, html := range []string{"<p>end</p>", "text \u4e00", "text x"} {
		for _, terminator := range [][]byte{nil, {0, 0}} {
			var data []byte
			for _, u := range utf16.Encode([]rune(html)) {
				data = append(data, byte(u), byte(u>>8))
			}
			m := mapi.NewMessage()
			m.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Note"), mapi.Binary(mapi.PidTagHtml, append(data, terminator...)), mapi.Int32(mapi.PidTagInternetCodepage, 1200))
			var asMSG, asTNEF bytes.Buffer
			if _, err := msg.Write(&asMSG, m); err != nil {
				t.Fatal(err)
			}
			if _, err := tnef.Write(&asTNEF, m); err != nil {
				t.Fatal(err)
			}
			fromMSG, err := msg.Parse(asMSG.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			fromTNEF, err := tnef.Parse(asTNEF.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			for name, read := range map[string]*mapi.Message{"msg": fromMSG.Message(), "tnef": fromTNEF.Message()} {
				body, err := read.HTMLBody()
				if err != nil {
					t.Fatal(err)
				}
				if got, err := body.Text(); err != nil || got != html {
					t.Errorf("%s: %q %v, want %q", name, got, err, html)
				}
				out, _, err := convert.ToMIME(read)
				if err != nil {
					t.Fatal(err)
				}
				var raw bytes.Buffer
				if _, err := out.WriteTo(&raw); err != nil {
					t.Fatal(err)
				}
				parsed, err := eml.Parse(raw.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				bodies, err := parsed.HTMLBody()
				if err != nil || bodies == nil {
					t.Fatal(name, err)
				}
				if got, err := bodies.Text(); err != nil || strings.TrimRight(got, "\r\n") != html {
					t.Errorf("%s to MIME: %q %v, want %q", name, got, err, html)
				}
			}
		}
	}
}
