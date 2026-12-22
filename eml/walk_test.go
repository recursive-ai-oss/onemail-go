package eml_test

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

const nested = "Subject: =?utf-8?q?caf=C3=A9?=\r\n\tand more \r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\n\r\none\r\n--b\r\nContent-Type: message/rfc822\r\n\r\nSubject: two\r\n\r\nbody\r\n--b--\r\n"

func ExampleEntity_Walk() {
	m, _ := eml.Parse([]byte(nested))
	for at, e := range m.Root.Walk() {
		mediaType, _ := e.ContentType()
		fmt.Printf("%s%s\n", strings.Repeat("  ", at.Depth), mediaType)
	}
	// Output:
	// multipart/mixed
	//   text/plain
	//   message/rfc822
	//     text/plain
}

func ExampleField_Unfolded() {
	m, _ := eml.Parse([]byte(nested))
	f, _ := m.Root.Header.Lookup("Subject")
	fmt.Printf("%q\n%q\n%d\n", f.Unfolded(), f.Text(), f.ValueOffset())
	// Output:
	// "=?utf-8?q?caf=C3=A9?=\tand more"
	// "café\tand more"
	// 8
}

func TestWalk(t *testing.T) {
	m, _ := eml.Parse([]byte(nested))
	var all []*eml.Entity
	for e := range m.Root.All() {
		all = append(all, e)
	}
	i := 0
	for at, e := range m.Root.Walk() {
		if e != all[i] {
			t.Fatal("not the order of All")
		}
		if at.Parent != nil && at.Parent.Embedded() != e && at.Parent.Parts()[at.Index] != e {
			t.Errorf("entity %d is not where it says", i)
		}
		i++
	}
	part, err := eml.NewPart("text/plain", item.Bytes([]byte("three")))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Root.AddPart(part); err != nil || m.Root.Parts()[2] != part {
		t.Error("not added at the end", err)
	}
}

func TestAddressString(t *testing.T) {
	for _, a := range []eml.Address{
		{Addr: "a@example.org"},
		{Name: "Ann Example", Addr: "a@example.org"},
		{Name: `Example, Ann "A." \ (x)`, Addr: "a@example.org"},
		{Name: "Zoë =?utf-8?q?x?=", Addr: "a@example.org"},
		{Name: "Team: one", Group: true, Members: []item.Address{{Name: "B", Addr: "b@example.org"}, {Addr: "c@example.org"}}},
		{Name: "Empty", Group: true},
	} {
		got, _ := eml.ParseAddresses([]byte(a.String()))
		if len(got) != 1 || fmt.Sprintf("%#v", got[0].Name) != fmt.Sprintf("%#v", a.Name) || got[0].Addr != a.Addr ||
			len(got[0].Members) != len(a.Members) {
			t.Errorf("%q read back as %+v", a.String(), got)
		}
	}
	injected := item.Address{Name: "a\r\nBcc: x@example.org", Addr: "a@example.org\r\n"}
	if s := injected.String(); strings.ContainsAny(s, "\r\n") {
		t.Errorf("%q", s)
	}
}
