package eml_test

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Each level holds the level below twice, so a few entities stand for more
// than could ever be written.
func TestSharedEntitiesDoubling(t *testing.T) {
	e, err := eml.NewPart("application/octet-stream", item.Bytes([]byte("x")))
	if err != nil {
		t.Fatal(err)
	}
	for range 40 {
		if e, err = eml.NewMultipart("mixed", e, e); err != nil {
			t.Fatal(err)
		}
	}
	m := eml.NewMessage(e)
	var b bytes.Buffer
	if _, err := e.WriteTo(&b); !errors.Is(err, item.ErrLimit) || b.Len() != 0 {
		t.Error("WriteTo:", b.Len(), err)
	}
	if _, err := m.Attachments(); !errors.Is(err, item.ErrLimit) {
		t.Error("Attachments:", err)
	}
	if _, err := m.TextBody(); !errors.Is(err, item.ErrLimit) {
		t.Error("TextBody:", err)
	}
	if d := m.Defects(); len(d) != 0 {
		t.Error("Defects:", d)
	}
	if _, ok := eml.FindMHTML(e); ok {
		t.Error("FindMHTML found one")
	}
	if _, ok := eml.FindReport(e); ok {
		t.Error("FindReport found one")
	}
}

// One entity attached thousands of times is written as often as it was added.
func TestSharedEntityManyTimes(t *testing.T) {
	part, err := eml.NewPart("application/octet-stream", item.Bytes([]byte("x")))
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]*eml.Entity, 20_000)
	for i := range parts {
		parts[i] = part
	}
	e, err := eml.NewMultipart("mixed", parts...)
	if err != nil {
		t.Fatal(err)
	}
	list, err := eml.NewMessage(e).Attachments()
	if err != nil || len(list) != len(parts) {
		t.Fatal(len(list), err)
	}
	var b bytes.Buffer
	if _, err := e.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
}

func TestEntityInsideItself(t *testing.T) {
	e, _ := eml.NewMultipart("mixed")
	inner, _ := eml.NewMultipart("mixed", e)
	if err := e.AddPart(e); err == nil {
		t.Error("an entity took itself")
	}
	if err := e.AddPart(inner); err == nil {
		t.Error("an entity took one that holds it")
	}
}
