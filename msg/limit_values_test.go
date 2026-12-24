package msg_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

// A property of as many values as the limit allows is whole; one value more is
// refused when written, and cut and reported when read.
func TestMaxValuesExact(t *testing.T) {
	m := mapi.NewMessage()
	m.Props.Add(mapi.Strings(mapi.ID(0x6600), "a", "b", "c"), mapi.NewMultiProperty(mapi.ID(0x6601), mapi.TypeInt32, []byte{1, 0, 0, 0}, []byte{2, 0, 0, 0}, []byte{3, 0, 0, 0}))
	for limit := 2; limit <= 3; limit++ {
		var out bytes.Buffer
		if _, err := msg.Write(&out, m); err != nil {
			t.Fatal(err)
		}
		f, err := msg.Parse(out.Bytes(), msg.WithLimits(msg.Limits{MaxValues: limit}))
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []mapi.ID{0x6600, 0x6601} {
			p, _ := f.Message().Props.Get(id)
			if p.Count() != limit {
				t.Errorf("read at %d: %d values", limit, p.Count())
			}
		}
		if reported := len(f.Defects())+len(f.Message().Defects()) > 0; reported != (limit < 3) {
			t.Errorf("read at %d: %v %v", limit, f.Defects(), f.Message().Defects())
		}

		out.Reset()
		// Writing refuses the message, and writes none of it short.
		_, err = msg.Write(&out, m, msg.WithWriteLimits(msg.WriteLimits{MaxValues: limit}))
		if (err != nil) != (limit < 3) {
			t.Errorf("write at %d: %v", limit, err)
		}
	}
}
