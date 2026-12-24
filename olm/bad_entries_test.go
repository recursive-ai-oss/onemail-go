package olm_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/olm"
)

// A record file over a limit loses its own records and no others.
func TestEntryOverLimitKeepsLaterOnes(t *testing.T) {
	big := emails(email("big", "<x>"+strings.Repeat("y", 4000)+"</x>"))
	data := archive(t,
		file{inbox + "1.xml", emails(email("first"))},
		file{inbox + "2.xml", big},
		file{inbox + "3.xml", emails(email("third"))},
		file{inbox + "4.xml", emails(email("fourth"))},
	)
	for _, l := range []olm.Limits{{MaxXMLBytes: 1000}, {MaxTotalBytes: 1000}, {MaxTextLength: 1000}, {MaxRecordBytes: 1000}} {
		a := open(t, data, olm.WithLimits(l))
		if got := subjects(items(t, a)); !slices.Equal(got, []string{"first", "third", "fourth"}) || len(a.Defects()) == 0 {
			t.Errorf("%+v: %q %v", l, got, a.Defects())
		}
	}
}

// An entry whose bytes do not match its checksum is read, and reported.
func TestWrongChecksum(t *testing.T) {
	records := emails(email("one", `<OPFMessageCopyAttachmentList><messageAttachment OPFAttachmentName="n.bin" OPFAttachmentURL="`+
		inbox+`a_0000"/></OPFMessageCopyAttachmentList>`), email("two"))
	attached := strings.Repeat("attached ", 100)
	data := archive(t, file{inbox + "1.xml", records}, file{inbox + "a_0000", attached}, file{inbox + "2.xml", emails(email("after"))})
	for _, content := range []string{records, attached} {
		sum := binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE([]byte(content)))
		wrong := binary.LittleEndian.AppendUint32(nil, ^crc32.ChecksumIEEE([]byte(content)))
		// In the data descriptor and in the directory.
		if n := bytes.Count(data, sum); n != 2 {
			t.Fatalf("checksum found %d times", n)
		}
		data = bytes.ReplaceAll(data, sum, wrong)
	}
	for name, opts := range map[string][]olm.Option{"plain": nil, "recovery": {olm.WithRecovery()}} {
		a := open(t, data, opts...)
		list := items(t, a)
		if got := subjects(list); !slices.Equal(got, []string{"one", "two", "after"}) {
			t.Fatalf("%s: %q %v", name, got, a.Defects())
		}
		if len(a.Defects()) == 0 {
			t.Errorf("%s: the record file is not reported", name)
		}
		atts, err := list[0].Attachments()
		if err != nil || len(atts) != 1 || atts[0].Content == nil {
			t.Fatal(name, atts, err)
		}
		r, err := atts[0].Content.Open()
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		reported := slices.ContainsFunc(a.Defects(), func(d item.Defect) bool { return strings.Contains(d.String(), "a_0000") })
		if string(got) != attached || !reported {
			t.Errorf("%s: %d bytes, %v, %v", name, len(got), err, a.Defects())
		}
	}
}
