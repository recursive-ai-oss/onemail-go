package msg_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/msg"
)

func TestParseContainerParts(t *testing.T) {
	file := write(t, sample())
	h, defects, ok := msg.ParseHeader(file)
	r, err := cfb.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || defects != nil || h != r.Header() {
		t.Fatalf("%+v, %v, %v", h, defects, ok)
	}
	root, ok := msg.ParseDirectoryEntry(file[(int(h.FirstDirectorySector)+1)*h.SectorSize:])
	if !ok || root.Name != "Root Entry" || root.Type != cfb.TypeRoot || cfb.CLSID(root.ClassID) != r.Root().CLSID {
		t.Errorf("%+v, %v", root, ok)
	}
	file[30] = 31
	if h, defects, ok := msg.ParseHeader(file); !ok || h.SectorSize != 0 || len(defects) != 1 {
		t.Errorf("%+v, %v, %v", h, defects, ok)
	}
}

func FuzzParseContainerParts(f *testing.F) {
	f.Add(write(f, sample())[:640])
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _, ok := msg.ParseHeader(b)
		if ok && len(b) < 512 {
			t.Fatal("a short header")
		}
		if e, ok := msg.ParseDirectoryEntry(b); ok != (len(b) >= 128) || len([]rune(e.Name)) > 32 {
			t.Fatal("entry", ok, e.Name)
		}
	})
}

func ExampleParseDirectoryEntry() {
	var b [128]byte
	copy(b[:], "A\x00\x00\x00")
	b[64], b[66] = 4, byte(cfb.TypeStream)
	e, ok := msg.ParseDirectoryEntry(b[:])
	fmt.Println(e.Name, e.Type == cfb.TypeStream, ok)
	// Output: A true true
}

func ExampleParseHeader() {
	_, _, ok := msg.ParseHeader([]byte("not a compound file"))
	fmt.Println(ok)
	// Output: false
}
