package item_test

import (
	"testing"

	"recursiveai.org/go/onemail/item"
)

func TestFlagsAndDefectStrings(t *testing.T) {
	f := item.FlagSeen | item.FlagRecent
	if got := f.String(); got != "seen|recent" || !f.Has(item.FlagSeen) || f.Has(item.FlagSeen|item.FlagDraft) {
		t.Errorf("flags %q", got)
	}
	d := item.Defect{Family: "dbx", Code: item.DefectLimitExceeded, Offset: -1, File: "Inbox.dbx"}
	if got := d.String(); got != "dbx: defect-limit-exceeded in Inbox.dbx" {
		t.Errorf("defect %q", got)
	}
}
