package mapi

import "testing"

// Many copies of one narrow string property must not make each lookup a search.
func TestGetDoesNotSearchDuplicates(t *testing.T) {
	var b Bag
	for range 100 {
		b.Add(NewProperty(PidTagSubject, TypeString8, []byte("a")))
	}
	if _, ok := b.Get(PidTagSubject); !ok {
		t.Fatal("not found")
	}
	// The index answers: hiding the positions shows that nothing walks them.
	if len(b.last) != 1 {
		t.Fatalf("%d typed entries", len(b.last))
	}
	b.byID[PidTagSubject] = b.byID[PidTagSubject][99:]
	if p, ok := b.Find(PidTagSubject, TypeUnicode); ok {
		t.Errorf("found %v", p.Type())
	}
	if p, ok := b.Find(PidTagSubject, TypeUnicode, TypeString8); !ok || p.Type() != TypeString8 {
		t.Error("the narrow one was not found")
	}
}
