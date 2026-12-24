package compose

import (
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
)

// A reply to a flowed message quotes its signature separator and its own
// quotation without joining any line to them.
func TestReplyToFlowedSignature(t *testing.T) {
	for _, delsp := range []string{"no", "yes"} {
		m, err := eml.Parse([]byte("From: ann@x.example\nContent-Type: text/plain; charset=utf-8; format=flowed; delsp=" + delsp +
			"\n\nbody\n> earlier\n> -- \n> Bo\n-- \nAnn\n"))
		if err != nil {
			t.Fatal(err)
		}
		res, err := Reply(m)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		if _, err := res.Message.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if want := ">body\r\n>>earlier\r\n>>-- \r\n>>Bo\r\n>-- \r\n>Ann\r\n"; !strings.Contains(out.String(), want) {
			t.Errorf("delsp %s: %q", delsp, out.String())
		}
	}
}
