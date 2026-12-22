package tnef

import (
	"bytes"
	"testing"
)

func seeds(f *testing.F) {
	full := write(f, rich(8))
	f.Add(full)
	f.Add(full[:len(full)/2])
	f.Add(stream(NewAttribute(LevelMessage, AttOwner, []byte{2, 0, 'a', 0, 2, 0, 'b', 0})))
}

// The attribute layer writes back what it read.
func FuzzDocument(f *testing.F) {
	seeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ParseDocument(data)
		if err != nil {
			return
		}
		var b bytes.Buffer
		if _, err := d.WriteTo(&b); err != nil || !bytes.Equal(b.Bytes(), data) {
			t.Fatal("not written back", err)
		}
	})
}

// Any message that was read can be written and read again.
func FuzzMessage(f *testing.F) {
	seeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Parse(data)
		if err != nil {
			return
		}
		file.Message().Defects()
		lazy, err := NewFile(bytes.NewReader(data), int64(len(data)), WithLimits(Limits{MaxEagerBytes: 1}))
		if err != nil {
			t.Fatal(err)
		}
		var a, b bytes.Buffer
		if _, err := Write(&a, file.Message()); err != nil {
			t.Fatal(err)
		}
		if _, err := Write(&b, lazy.Message()); err != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
			t.Fatal("memory and ReaderAt differ", err)
		}
		if _, err := Parse(a.Bytes()); err != nil {
			t.Fatal(err)
		}
	})
}
