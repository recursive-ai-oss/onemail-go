package eml_test

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/eml"
)

// sink is a writer without ReadFrom, so that what writing allocates is counted.
type sink struct{ b bytes.Buffer }

func (s *sink) Write(p []byte) (int, error) { return s.b.Write(p) }

// A message of many short parts read from an io.ReaderAt is written without a
// copy buffer for each.
func TestWritingShortSpansAllocatesLittle(t *testing.T) {
	for _, part := range []string{"--b\n\n", "--b\r\nA: b\r\n\r\nx\r\n", "--b\r\n\r\n" + strings.Repeat("long ", 2000) + "\r\n"} {
		data := []byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n" + strings.Repeat(part, 90000/len(part)+1) + "--b--\r\n")
		m, err := eml.ParseReaderAt(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		out := &sink{}
		out.b.Grow(len(data))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = m.WriteTo(out)
		runtime.ReadMemStats(&after)
		if err != nil || !bytes.Equal(out.b.Bytes(), data) {
			t.Fatal("written differently", err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
			t.Errorf("%d bytes allocated to write %d", got, len(data))
		}
	}
}

func TestHeaderDeleteFunc(t *testing.T) {
	m, err := eml.Parse([]byte("A: 1\r\nB: 2\r\nC: 3\r\nB: 4\r\nD: 5\r\n\r\nbody"))
	if err != nil {
		t.Fatal(err)
	}
	names := func(h eml.Header) string {
		var n []string
		for f := range h.All() {
			n = append(n, f.Name())
		}
		return strings.Join(n, " ")
	}
	kept := m.Root.Header
	var seen []string
	m.Root.Header.DeleteFunc(func(f eml.Field) bool {
		seen = append(seen, f.Name())
		return f.Name() == "B"
	})
	if names(m.Root.Header) != "A C D" || names(kept) != "A B C B D" {
		t.Error(names(m.Root.Header), "/", names(kept))
	}
	if !slices.Equal(seen, []string{"A", "B", "C", "B", "D"}) {
		t.Error("asked for", seen)
	}
	var out bytes.Buffer
	if _, err := m.WriteTo(&out); err != nil || out.String() != "A: 1\r\nC: 3\r\nD: 5\r\n\r\nbody" {
		t.Errorf("%q %v", out.String(), err)
	}
	if n := testing.AllocsPerRun(10, func() { m.Root.Header.DeleteFunc(func(eml.Field) bool { return false }) }); n != 0 {
		t.Error("nothing to remove, yet", n, "allocations")
	}
}
