package mbox_test

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mbox"
)

func file(s string, opts ...mbox.Option) *mbox.File {
	return mbox.NewFile(strings.NewReader(s), int64(len(s)), opts...)
}

func raws(t testing.TB, f *mbox.File) []string {
	t.Helper()
	var out []string
	for m, err := range f.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		raw, err := m.Raw()
		if err != nil {
			t.Fatal(err)
		}
		if n, err := m.Size(); err != nil || n != int64(len(raw)) {
			t.Fatalf("Size %d, %v; Raw %d", n, err, len(raw))
		}
		r, err := m.Open()
		if err != nil {
			t.Fatal(err)
		}
		if err := iotest.TestReader(r, raw); err != nil && len(raw) < 4096 {
			t.Fatal(err)
		}
		out = append(out, string(raw))
	}
	return out
}

// Messages made of the lines that matter come back byte for byte from every
// variant that can hold them, with any read window.
func TestRoundTrip(t *testing.T) {
	lines := []string{"From a@b Mon Jan  1 00:00:00 2024", ">From x", ">>>From y", "From", ">", "", "Fro",
		"Subject: s", "Content-Length: 3", "text", ">>>>", ">From"}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, v := range []mbox.Variant{mbox.VariantMboxrd, mbox.VariantMboxcl2} {
		for range 300 {
			var msgs []string
			for range 1 + rng.IntN(3) {
				var b strings.Builder
				b.WriteString("X: y\n")
				if v == mbox.VariantMboxcl2 {
					b.WriteString("\n")
				}
				for range rng.IntN(8) {
					line := lines[rng.IntN(len(lines))]
					if v == mbox.VariantMboxcl2 && strings.HasPrefix(line, "Content") {
						continue
					}
					b.WriteString(line + []string{"\n", "\r\n"}[rng.IntN(2)])
				}
				msgs = append(msgs, b.String())
			}
			var out bytes.Buffer
			w := mbox.NewWriter(&out, mbox.WithVariant(v))
			for _, m := range msgs {
				if err := w.WriteMessage(iotest.OneByteReader(strings.NewReader(m)), "", time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			got := raws(t, file(out.String(), mbox.WithVariant(v), mbox.WithBufferSize(64+rng.IntN(64))))
			if v == mbox.VariantMboxcl2 {
				// The writer adds the length to the header.
				for i, m := range got {
					a := strings.Index(m, "Content-Length: ")
					if a < 0 {
						t.Fatalf("%q", m)
					}
					got[i] = m[:a] + m[a+strings.IndexByte(m[a:], '\n')+1:]
				}
			}
			if !slices.Equal(got, msgs) {
				t.Fatalf("%v: wrote %q\nread %q\nfile %q", v, msgs, got, out.String())
			}
			// Copying the records reproduces the file.
			src := file(out.String())
			var copied bytes.Buffer
			c := mbox.NewWriter(&copied)
			if err := c.WritePreamble(src); err != nil {
				t.Fatal(err)
			}
			for m, err := range src.Messages() {
				if err == nil {
					err = c.CopyMessage(m)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if copied.String() != out.String() {
				t.Fatalf("copied %q\nfrom %q", copied.String(), out.String())
			}
		}
	}
}

// generated is an mbox of n small messages that is not held in memory.
type generated struct{ n int64 }

const record = "From a@example.com Mon Jan  1 00:00:00 2024\nSubject: s\nStatus: R\n\nbody\n\n"

func (g generated) ReadAt(p []byte, off int64) (int, error) {
	size := g.n * int64(len(record))
	n := 0
	for n < len(p) && off < size {
		c := copy(p[n:], record[off%int64(len(record)):])
		n, off = n+c, off+int64(c)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestListingUsesConstantMemory(t *testing.T) {
	g := generated{200_000}
	f := mbox.NewFile(g, g.n*int64(len(record)))
	var before, during runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	n := 0
	for m, err := range f.Messages() {
		if err != nil || m.Flags != item.FlagSeen {
			t.Fatal(m, err)
		}
		if n++; n == 190_000 {
			runtime.GC()
			runtime.ReadMemStats(&during)
		}
	}
	if n != 200_000 || int64(during.HeapAlloc)-int64(before.HeapAlloc) > 1<<20 {
		t.Errorf("%d messages, heap grew %d", n, int64(during.HeapAlloc)-int64(before.HeapAlloc))
	}
}

func TestLimits(t *testing.T) {
	// Lines far longer than any limit are one message.
	long := "From a@b Mon Jan  1 00:00:00 2024\nX: " + strings.Repeat("x", 1<<20) + "\nFrom " + strings.Repeat("y", 1<<20)
	f := file(long, mbox.WithBufferSize(64))
	if got := raws(t, f); len(got) != 1 {
		t.Errorf("%d messages", len(got))
	}
	// Defects are capped.
	f = file("From a@b Mon Jan  1 00:00:00 2024\n"+strings.Repeat("From x\n", 100), mbox.WithLimits(mbox.Limits{MaxDefects: 3}))
	raws(t, f)
	if d := f.Defects(); len(d) != 4 || d[3].Code != item.DefectLimitExceeded {
		t.Errorf("%v", d)
	}
	var out bytes.Buffer
	w := mbox.NewWriter(&out, mbox.WithVariant(mbox.VariantMboxcl))
	err := w.WriteMessage(strings.NewReader("X: "+strings.Repeat("x", 1<<20)+"\n\nb\n"), "", time.Time{})
	if !errors.Is(err, item.ErrLimit) || out.Len() != 0 {
		t.Errorf("%v, %d bytes written", err, out.Len())
	}
}

func TestSenderCannotStartALine(t *testing.T) {
	var out bytes.Buffer
	err := mbox.NewWriter(&out).WriteMessage(strings.NewReader("x"), "a\nFrom b", time.Time{})
	if !errors.Is(err, mbox.ErrSender) || out.Len() != 0 {
		t.Errorf("%v %q", err, out.String())
	}
}

func TestItem(t *testing.T) {
	f := file("junk\n" + record)
	for m, err := range f.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		it, err := m.Item()
		if err != nil {
			t.Fatal(err)
		}
		if s, _ := it.Subject(); s != "s" {
			t.Errorf("subject %q", s)
		}
		if p := it.Provenance(); p.Format != item.FormatMbox || p.Index != 0 || p.Offset != m.MessageOffset {
			t.Errorf("%+v", p)
		}
		if d, ok := it.Date(item.DateDelivery); !ok || d.Time.Year() != 2024 {
			t.Errorf("%v", d)
		}
	}
}

func FuzzFile(f *testing.F) {
	f.Add([]byte(record+record), uint8(0), false, 64)
	f.Add([]byte("x\nFrom a@b Mon Jan  1 00:00:00 2024\r\nContent-Length: 4\r\n\r\n>From\r\n\r\n"), uint8(3), true, 70)
	f.Fuzz(func(t *testing.T, data []byte, v uint8, anyFrom bool, buffer int) {
		opts := []mbox.Option{mbox.WithVariant(mbox.Variant(v % 5)), mbox.WithBufferSize(buffer % 200)}
		if anyFrom {
			opts = append(opts, mbox.WithAnyFromLine())
		}
		file := mbox.NewFile(bytes.NewReader(data), int64(len(data)), opts...)
		var copied bytes.Buffer
		w := mbox.NewWriter(&copied)
		if err := w.WritePreamble(file); err != nil {
			t.Fatal(err)
		}
		var next int64 = -1
		for m, err := range file.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			if next >= 0 && m.Offset != next || m.MessageOffset+m.MessageLength > m.Offset+m.RecordLength {
				t.Fatalf("records do not tile: %+v, expected offset %d", m, next)
			}
			next = m.Offset + m.RecordLength
			if _, err := m.Raw(); err != nil {
				t.Fatal(err)
			}
			if err := w.CopyMessage(m); err != nil {
				t.Fatal(err)
			}
		}
		if next >= 0 && next != int64(len(data)) {
			t.Fatalf("last record ends at %d of %d", next, len(data))
		}
		if !bytes.Equal(copied.Bytes(), data) {
			t.Fatalf("copy: %q of %q", copied.Bytes(), data)
		}
		if _, err := mbox.DetectVariant(bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		mbox.Detect(data)
	})
}
