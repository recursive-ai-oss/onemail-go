package contact

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// Asking for every group in turn must not search the card each time.
func TestGroupWorkStaysLinear(t *testing.T) {
	const n = 10000
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\nVERSION:4.0\r\n")
	for i := range n {
		fmt.Fprintf(&b, "g%d.NOTE:x\r\n", i)
	}
	b.WriteString("END:VCARD\r\n")
	f, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	card := f.Cards()[0]
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for _, g := range card.Groups() {
		if got := len(card.Group(g)); got != 1 {
			t.Fatalf("group %s has %d properties", g, got)
		}
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 32<<20 {
		t.Errorf("%d bytes allocated for %d groups", used, n)
	}
}

func TestGroupSeesChanges(t *testing.T) {
	f, err := Parse([]byte("BEGIN:VCARD\r\nVERSION:4.0\r\na.NOTE:x\r\nEND:VCARD\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	card := f.Cards()[0]
	count := func(name string, want int) {
		t.Helper()
		if got := len(card.Group(name)); got != want {
			t.Errorf("group %s has %d properties, want %d", name, got, want)
		}
	}
	count("A", 1)
	if err := card.Group("a")[0].SetGroup("b"); err != nil {
		t.Fatal(err)
	}
	count("a", 0)
	count("b", 1)
	p, err := card.Set("TITLE", "y")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetGroup("b"); err != nil {
		t.Fatal(err)
	}
	count("b", 2)
	card.RemoveProperties("TITLE")
	count("b", 1)
}
