package msg_test

import (
	"io"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

// Each value of a multi-valued property takes a stream of its own, so a long
// list of short values would make a file a hundred times its size.
func TestDefaultMaxValues(t *testing.T) {
	for n, ok := range map[int]bool{1 << 14: true, 1<<14 + 1: false} {
		values := make([]string, n)
		for i := range values {
			values[i] = "a"
		}
		m := mapi.NewMessage()
		m.Props.Add(mapi.Strings(mapi.ID(0x6600), values...))
		if _, err := msg.Write(io.Discard, m); (err == nil) != ok {
			t.Errorf("%d values: %v", n, err)
		}
	}
}
