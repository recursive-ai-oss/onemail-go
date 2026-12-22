package contentline_test

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/contentline"
)

func ExampleWriter() {
	w := contentline.NewWriter(os.Stdout, contentline.WithNewLine("\n"))
	summary, _ := contentline.NewProperty("SUMMARY", contentline.EscapeText("Lunch, then review"))
	_ = w.Begin("VEVENT")
	_ = w.WriteProperty(summary)
	_ = w.WriteRaw([]byte("X-STORED:kept  as is\n"))
	_ = w.End()
	if err := w.Close(); err != nil {
		fmt.Println(err)
	}
	// Output:
	// BEGIN:VEVENT
	// SUMMARY:Lunch\, then review
	// X-STORED:kept  as is
	// END:VEVENT
}

func TestWriterNesting(t *testing.T) {
	var b strings.Builder
	w := contentline.NewWriter(&b)
	if err := w.End(); !errors.Is(err, contentline.ErrInvalid) {
		t.Error("an end without a begin", err)
	}
	if err := w.Begin("A\r\nB"); err == nil {
		t.Error("a name with a line break")
	}
	_ = w.Begin("VCARD")
	if err := w.Close(); !errors.Is(err, contentline.ErrInvalid) {
		t.Error("left open", err)
	}
	if b.String() != "BEGIN:VCARD\r\n" {
		t.Errorf("%q", b.String())
	}
}
