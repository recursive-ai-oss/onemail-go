package msg_test

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

// A tag entered many times names one stream, so it is one property: the last
// entry's.
func TestRepeatedEntriesAreOneProperty(t *testing.T) {
	var b bytes.Buffer
	w := cfb.NewWriter(&b)
	entries := make([]byte, 32)
	for flags := range uint32(100) {
		entries = binary.LittleEndian.AppendUint32(entries, 0x6600_0102)
		entries = binary.LittleEndian.AppendUint32(entries, flags)
		entries = binary.LittleEndian.AppendUint64(entries, 3)
	}
	if err := w.Root().Add("__properties_version1.0", entries); err != nil {
		t.Fatal(err)
	}
	if err := w.Root().Add("__substg1.0_66000102", []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := msg.Parse(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var flags []mapi.PropertyFlags
	for p := range f.Message().Props.All() {
		if p.ID() == 0x6600 {
			flags = append(flags, p.Flags)
		}
	}
	if len(flags) != 1 || flags[0] != 99 {
		t.Errorf("flags of the property: %v", flags)
	}
	if !slices.ContainsFunc(f.Defects(), func(d item.Defect) bool { return d.Code == mapi.DefectAmbiguousDuplicateProperty }) {
		t.Errorf("defects: %v", f.Defects())
	}
}

// A report names a property often; a long name is cut there.
func TestLongNameIsCutInReports(t *testing.T) {
	name := mapi.PropertyName{Set: mapi.PSPublicStrings, Name: strings.Repeat("n", 100_000)}
	if s := name.String(); len(s) > 300 {
		t.Errorf("name of %d bytes", len(s))
	}
}
