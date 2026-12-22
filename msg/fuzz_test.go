package msg_test

import (
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onearchive/cfb"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
)

var small = msg.WithLimits(msg.Limits{MaxProperties: 1000, MaxValues: 1000, MaxDepth: 8})

// exercise reads all of a file and writes it again, which must read back.
func exercise(t *testing.T, f *msg.File) {
	f.Defects()
	var out bytes.Buffer
	if _, err := msg.Write(&out, f.Message()); err != nil {
		return
	}
	g, err := msg.Parse(out.Bytes())
	if err != nil {
		t.Fatalf("what was written does not read: %v", err)
	}
	g.Defects()
	if _, err := msg.Streams(f.Message()); err != nil {
		return
	}
}

func FuzzParse(f *testing.F) {
	f.Add(write(f, sample()))
	f.Add(write(f, nested(3), msg.WithStrings(msg.StringsANSI)))
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, opts := range [][]msg.Option{{small}, {small, msg.WithRecovery(1 << 20)}} {
			if file, err := msg.Parse(b, opts...); err == nil {
				exercise(t, file)
			}
		}
	})
}

// FuzzStreams puts fuzzed streams in a sound container, so that the message
// layer is reached.
func FuzzStreams(f *testing.F) {
	var props, value, guids, entries, names []byte
	file := write(f, sample())
	c, err := cfb.OpenBytes(file)
	if err != nil {
		f.Fatal(err)
	}
	for path, to := range map[string]*[]byte{"__properties_version1.0": &props, "__substg1.0_60041003": &value,
		"__nameid_version1.0/__substg1.0_00020102": &guids, "__nameid_version1.0/__substg1.0_00030102": &entries,
		"__nameid_version1.0/__substg1.0_00040102": &names} {
		r, err := c.Root().OpenStream(path)
		if err != nil {
			f.Fatal(err)
		}
		if *to, err = io.ReadAll(r); err != nil {
			f.Fatal(err)
		}
	}
	f.Add(props, value, guids, entries, names, uint32(0x60041003))
	f.Fuzz(func(t *testing.T, props, value, guids, entries, names []byte, tag uint32) {
		var b bytes.Buffer
		w := cfb.NewWriter(&b)
		root := w.Root()
		name := func(v uint32) string {
			const digits = "0123456789ABCDEF"
			s := []byte("__substg1.0_00000000")
			for i := range 8 {
				s[len(s)-1-i] = digits[v>>(4*i)&15]
			}
			return string(s)
		}
		put := func(s *cfb.StorageWriter, name string, data []byte) {
			if err := s.Add(name, data); err != nil {
				t.Fatal(err)
			}
		}
		put(root, "__properties_version1.0", props)
		put(root, name(tag), value)
		put(root, name(tag)+"-00000000", value)
		mapping, _ := root.CreateStorage("__nameid_version1.0", cfb.Metadata{})
		put(mapping, "__substg1.0_00020102", guids)
		put(mapping, "__substg1.0_00030102", entries)
		put(mapping, "__substg1.0_00040102", names)
		attachment, _ := root.CreateStorage("__attach_version1.0_#00000000", cfb.Metadata{})
		put(attachment, "__properties_version1.0", props)
		embedded, _ := attachment.CreateStorage(name(uint32(mapi.PidTagAttachDataBinary)<<16|uint32(mapi.TypeObject)), cfb.Metadata{})
		put(embedded, "__properties_version1.0", props)
		put(embedded, name(tag), value)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		file, err := msg.Parse(b.Bytes(), small)
		if err != nil {
			t.Fatal(err)
		}
		exercise(t, file)
	})
}
