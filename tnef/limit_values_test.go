package tnef_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/tnef"
)

// A property of as many values as the limit allows is whole; one value more is
// left out and reported.
func TestMaxValuesExact(t *testing.T) {
	m := mapi.NewMessage()
	m.Props.Add(mapi.Strings(mapi.ID(0x6600), "a", "b", "c"), mapi.NewMultiProperty(mapi.ID(0x6601), mapi.TypeInt32, []byte{1, 0, 0, 0}, []byte{2, 0, 0, 0}, []byte{3, 0, 0, 0}))
	for limit := 2; limit <= 3; limit++ {
		var out bytes.Buffer
		if _, err := tnef.Write(&out, m); err != nil {
			t.Fatal(err)
		}
		f, err := tnef.Parse(out.Bytes(), tnef.WithLimits(tnef.Limits{MaxValues: limit}))
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []mapi.ID{0x6600, 0x6601} {
			p, ok := f.Message().Props.Get(id)
			if ok != (limit == 3) || ok && p.Count() != 3 {
				t.Errorf("read at %d: %#x %v, %d values", limit, id, ok, p.Count())
			}
		}
		if reported := len(f.Defects())+len(f.Message().Defects()) > 0; reported != (limit < 3) {
			t.Errorf("read at %d: %v %v", limit, f.Defects(), f.Message().Defects())
		}
	}
}
