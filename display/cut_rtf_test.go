package display_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/rtf"
)

// Rich text of more runs than are converted gives a body that says it is cut.
func TestCutRichTextSaysSo(t *testing.T) {
	doc := `{\rtf1 ` + strings.Repeat(`x\par `, 260_000) + `}`
	m := mapi.NewMessage()
	m.Props.Set(mapi.NewProperty(mapi.PidTagRtfCompressed, mapi.TypeBinary, rtf.Compress([]byte(doc))))
	b, err := display.BestBody(m)
	if err != nil {
		t.Fatal(err)
	}
	if b.Kind != display.HTMLBody || !b.Truncated {
		t.Errorf("kind %v, truncated %v", b.Kind, b.Truncated)
	}
}
