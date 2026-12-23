package compose_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// An original a limit cut says so in the result, however it is forwarded.
func TestCutOriginalReported(t *testing.T) {
	for _, cut := range []bool{false, true} {
		for name, opts := range map[string][]compose.Option{"inline": nil, "attached": {compose.AsAttachment()}} {
			m := mapi.NewMessage()
			m.Props.Set(mapi.String(mapi.PidTagMessageClass, "IPM.Note"))
			if cut {
				m.AddDefect(item.Defect{Family: "pst", Code: "limit-reached", Offset: -1})
			}
			r, err := compose.Forward(m, opts...)
			if err != nil {
				t.Fatal(err)
			}
			said := slices.ContainsFunc(r.Defects, func(d item.Defect) bool { return d.Code == compose.DefectOriginalIncomplete })
			if said != cut {
				t.Error(name, cut, r.Defects)
			}
		}
	}
}
