package mapi

import (
	"testing"

	"recursiveai.org/go/onemail/item"
)

func TestCodePageOfAMessageThatContainsItself(t *testing.T) {
	a := NewAttachment()
	m := NewMessage()
	m.AddAttachment(a)
	a.SetMessage(m)
	if _, err := a.Message(); err != nil {
		t.Fatal(err)
	}
	if page, _ := m.CodePage(); page != 1252 {
		t.Errorf("code page %d", page)
	}
	m.Defects()
}

func TestDefectCapAndTableDefects(t *testing.T) {
	var m *Message
	m = NewMessage(WithMaxDefects(2), WithAttachments(func() ([]*Attachment, error) {
		for range 5 {
			m.AddDefect(item.Defect{Family: Family, Code: DefectLowerLayerDefect})
		}
		return nil, nil
	}))
	got := m.Defects()
	if len(got) != 3 || got[0].Code != DefectLowerLayerDefect || got[2].Code != item.DefectLimitExceeded {
		t.Errorf("defects %v", got)
	}
}
