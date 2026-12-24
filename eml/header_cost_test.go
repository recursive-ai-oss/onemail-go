package eml_test

import (
	"strconv"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/internal/scaling"
)

// A block built field by field costs in proportion to its fields, not to their
// square.
func TestBuildingALongHeader(t *testing.T) {
	scaling.Check(t, "adding fields", func(divisor int) {
		var h eml.Header
		for i := range 12_000 / divisor {
			if err := h.Add("X-N", strconv.Itoa(i)); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// Fields put in front together keep their order and leave copies alone.
func TestInsertAll(t *testing.T) {
	var a, b eml.Header
	for _, name := range []string{"A", "B"} {
		if err := a.Add(name, "1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.InsertAll(0, a.At(0), a.At(1)); err != nil {
		t.Fatal(err)
	}
	c := a
	if err := a.InsertAll(1, b.At(1), b.At(0)); err != nil {
		t.Fatal(err)
	}
	if err := a.InsertAll(0, eml.Field{}); err == nil || a.Len() != 4 {
		t.Fatal(err, a.Len())
	}
	if got := a.At(0).Name() + a.At(1).Name() + a.At(2).Name() + a.At(3).Name() + c.At(1).Name(); got != "ABABB" || c.Len() != 2 {
		t.Fatal(got, c.Len())
	}
}

// Appending to a header, or to a copy of it, leaves the other as it was.
func TestCopiedHeadersStayApart(t *testing.T) {
	var a eml.Header
	for _, name := range []string{"A", "B", "C"} {
		if err := a.Add(name, "1"); err != nil {
			t.Fatal(err)
		}
	}
	b := a
	if err := a.Add("In-A", "1"); err != nil {
		t.Fatal(err)
	}
	if err := b.Add("In-B", "1"); err != nil {
		t.Fatal(err)
	}
	if err := a.Add("In-A2", "1"); err != nil {
		t.Fatal(err)
	}
	c := a
	c.Remove(0)
	if err := a.Add("In-A3", "1"); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("In-C", "1"); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		h    *eml.Header
		want string
	}{{&a, "A B C In-A In-A2 In-A3 "}, {&b, "A B C In-B "}, {&c, "B C In-A In-A2 In-C "}} {
		got := ""
		for f := range x.h.All() {
			got += f.Name() + " "
		}
		if got != x.want {
			t.Errorf("got %q, want %q", got, x.want)
		}
	}
}
