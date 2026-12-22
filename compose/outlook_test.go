package compose_test

import (
	"testing"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/mapi"
)

// An attached Outlook item is converted in full, not rebuilt from the shared
// view.
func TestForwardOutlookAttachment(t *testing.T) {
	inner := mapi.NewMessage()
	inner.Props.Add(mapi.String(mapi.PidTagMessageClass, "IPM.Note"), mapi.String(mapi.PidTagSubject, "Inside"),
		mapi.String(mapi.PidTagInternetMessageId, "<kept@example.com>"))
	a := mapi.NewAttachment()
	a.SetMessage(inner)
	outer := mapi.NewMessage()
	outer.Props.Add(mapi.String(mapi.PidTagSubject, "Outside"))
	outer.AddAttachment(a)

	r, err := compose.Forward(outer)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range r.Defects {
		if d.Code == compose.DefectParentSynthesized {
			t.Error("rebuilt from the shared view")
		}
	}
	var ids []string
	for e := range r.Message.Root.All() {
		if in := e.Embedded(); in != nil {
			ids = append(ids, in.Header.Get("Message-ID"))
		}
	}
	if len(ids) != 1 || ids[0] != "<kept@example.com>" {
		t.Errorf("embedded ids %q", ids)
	}
}
