package msg_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

// A value of fixed width is in its own property entry (MS-OXMSG section
// 2.4.2.1): damage there changes that value and no other.
func TestDamagedFixedValue(t *testing.T) {
	m := mapi.NewMessage()
	m.Props.Add(mapi.Int32(mapi.ID(0x6600), 1), mapi.Int32(mapi.ID(0x6601), 2), mapi.Int64(mapi.ID(0x6602), 3), mapi.Int32(mapi.ID(0x6603), 4))
	var out bytes.Buffer
	if _, err := msg.Write(&out, m); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	// The entry: tag, flags, eight bytes of value.
	at := bytes.Index(data, []byte{0x03, 0x00, 0x01, 0x66})
	if at < 0 {
		t.Fatal("entry not found")
	}
	copy(data[at+8:at+16], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f, err := msg.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	o := f.Message()
	for id, want := range map[mapi.ID]int32{0x6600: 1, 0x6601: -1, 0x6603: 4} {
		if got, ok := o.Int32(id); !ok || got != want {
			t.Errorf("%#x: %d %v", id, got, ok)
		}
	}
	if p, ok := o.Props.Get(mapi.ID(0x6602)); !ok {
		t.Error("64-bit value lost")
	} else if v, ok := p.Int64(); !ok || v != 3 {
		t.Error("64-bit value", v)
	}
}
