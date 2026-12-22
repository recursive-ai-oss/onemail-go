package eml

import (
	"bytes"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// shapes are inputs that exercise every turn of the scanner.
var shapes = []string{
	"a long line without a colon\r\nA: 1\r\n",
	"",
	"\r\n",
	"A: 1",
	"A: 1\r\n\r\nbody",
	"From x@y Mon May 14 2001\nA: 1\n two\n\nbody\n",
	"A: 1\r\nnot a header\r\n",
	" folded first\r\n",
	"Content-Type: multipart/mixed; boundary=b\r\n\r\npre\r\n--b\r\n\r\none\r\n--b \t\r\nA: 1\r\n--b\r\n--b\r\n\r\n--bx\r\n--b--\r\nepi\r\n--b\r\n",
	"Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: multipart/mixed; boundary=c\n\n--c\n\nx\n--b\nContent-Type: message/rfc822\n--b--",
	"Content-Type: multipart/digest; boundary=b\r\n\r\n--b\r\n\r\nSubject: s\r\n\r\nx\r\n--b\r\n--b--\r\n",
	"Content-Type: message/rfc822\r\n\r\nContent-Type: message/rfc822\r\n\r\n",
	"Content-Type: multipart/mixed; boundary=b\r\n--b\r\nContent-Type: message/rfc822\r\n--b\r\n\r\n\r\n\r\n--b--",
	"Content-Type: multipart/mixed; boundary=\"b \"\r\n\r\n--b\r\n\r\nx\r\n--b --\r\n",
	"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b",
}

// checkReading reads data every way and checks that the ways agree and that
// writing gives back what was read.
func checkReading(t *testing.T, data []byte, opts ...Option) {
	t.Helper()
	m, err := Parse(data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	want := data
	if m.Truncated() {
		want = data[:newConfig(opts).limits.MaxTotalBytes]
	}
	var tree bytes.Buffer
	if _, err := m.WriteTo(&tree); err != nil || !bytes.Equal(tree.Bytes(), want) {
		t.Fatalf("tree wrote %q, %v; want %q", tree.Bytes(), err, want)
	}
	at, err := ParseReaderAt(bytes.NewReader(data), int64(len(data)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	tree.Reset()
	if _, err := at.WriteTo(&tree); err != nil || !bytes.Equal(tree.Bytes(), want) {
		t.Fatalf("ParseReaderAt wrote %q, %v; want %q", tree.Bytes(), err, want)
	}

	var first []string
	for _, step := range []int{len(data) + 1, 1, 7} {
		r := NewReader(&stepReader{data, step}, opts...)
		var events []string
		var out []byte
		for {
			ev, err := r.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if ev.Start != ev.End && ev.Start != int64(len(out)) {
				t.Fatalf("%v starts at %d, expected %d", ev.Kind, ev.Start, len(out))
			}
			out = append(out, ev.Bytes()...)
			// Chunks of text may be cut anywhere.
			switch ev.Kind {
			case EventBody, EventPreamble, EventEpilogue:
			case EventDefect:
				events = append(events, ev.Defect.String())
			default:
				events = append(events, ev.Kind.String()+" "+string(ev.Bytes()))
			}
		}
		if !bytes.Equal(out, want) {
			t.Fatalf("events of step %d cover %q, want %q", step, out, want)
		}
		// A defect in text is reported after the piece that holds it, so its
		// place among the events depends on the pieces.
		if first == nil {
			first = sortedCopy(events)
		} else if got := sortedCopy(events); strings.Join(got, "|") != strings.Join(first, "|") {
			t.Fatalf("step %d: events %q, want %q", step, got, first)
		}
	}

	// An attached message reads as the bytes it covers.
	for e := range m.Root.All() {
		if inner := e.Embedded(); inner != nil {
			start, end := inner.Range()
			if got, err := contentBytes(e.Content()); err != nil || !bytes.Equal(got, data[start:end]) {
				t.Fatalf("embedded content %q, %v; want %q", got, err, data[start:end])
			}
		}
	}

	// The view must hold up on anything.
	m.Subject()
	m.Defects()
	m.TextBody()
	m.HTMLBody()
	m.To()
	m.ConversationIndex()
	attachments, _ := m.Attachments()
	for _, a := range attachments {
		if a.Content != nil {
			a.Content.Size()
		}
	}
}

type stepReader struct {
	data []byte
	step int
}

func (r *stepReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.step)], r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestReadingAgrees(t *testing.T) {
	for _, s := range shapes {
		checkReading(t, []byte(s))
		for _, l := range []Limits{{MaxEntities: 2}, {MaxDepth: 1}, {MaxTotalBytes: 30},
			{MaxHeadersPerEntity: 1}, {MaxHeaderFieldBytes: 8}, {MaxHeaderBlockBytes: 20}, {MaxDefects: 1}} {
			checkReading(t, []byte(s), WithLimits(l))
		}
		// Every cut of a message is a message.
		for i := range s {
			checkReading(t, []byte(s[:i]))
		}
	}
}

func TestContent(t *testing.T) {
	const text = "Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Transfer-Encoding: base64\r\n\r\naGVs\r\nbG8=\r\n" +
		"--b\r\n\r\nworld\r\n--b--\r\n"
	r := NewReader(&stepReader{[]byte(text), 3})
	var bodies []string
	for {
		ev, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == EventEntityStart && ev.Entity == KindLeaf {
			b, err := io.ReadAll(r.Content())
			if err != nil {
				t.Fatal(err)
			}
			bodies = append(bodies, string(b))
		}
	}
	if got := strings.Join(bodies, ","); got != "hello,world" {
		t.Errorf("bodies %q", got)
	}
}

// Delimiter lines that only nearly match, many open boundaries and deep nesting
// must stay cheap and must not use up the goroutine stack.
func TestHostileShapes(t *testing.T) {
	var deep strings.Builder
	for i := 0; i < 50_000; i++ {
		deep.WriteString("Content-Type: message/rfc822\r\n\r\n")
	}
	for name, c := range map[string]struct {
		data string
		opts []Option
	}{
		"depth without limits": {deep.String(), []Option{WithLimits(Limits{MaxDepth: -1, MaxEntities: -1})}},
		"depth":                {deep.String(), nil},
		"padding": {"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
			strings.Repeat("--b"+strings.Repeat(" ", 4000)+"x\r\n", 500), nil},
		"like lines": {"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
			strings.Repeat("--bb\r\n", 200_000), nil},
	} {
		m, err := Parse([]byte(c.data), c.opts...)
		if err != nil {
			t.Fatal(name, err)
		}
		var out bytes.Buffer
		if _, err := m.WriteTo(&out); err != nil || out.String() != c.data {
			t.Errorf("%s: wrote %d bytes, %v", name, out.Len(), err)
		}
		m.Defects()
		m.TextBody()
		m.Attachments()
	}
}

// bigBody yields a message with a body of n bytes without holding it.
type bigBody struct{ n int64 }

const bigHead = "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\n"

func (g bigBody) ReadAt(p []byte, off int64) (int, error) {
	for i := range p {
		switch at := off + int64(i); {
		case at >= g.n+int64(len(bigHead)):
			return i, io.EOF
		case at < int64(len(bigHead)):
			p[i] = bigHead[at]
		case at%78 == 77:
			p[i] = '\n'
		default:
			p[i] = 'a'
		}
	}
	return len(p), nil
}

// The memory that Reader and ParseReaderAt use does not grow with a body.
func TestMemory(t *testing.T) {
	const size = 64 << 20
	g := bigBody{size}
	allocated := func(f func()) uint64 {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		f()
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	total := int64(len(bigHead)) + size
	for name, read := range map[string]func(){
		"Reader": func() {
			r := NewReader(io.NewSectionReader(g, 0, total))
			for {
				if _, err := r.Next(); err == io.EOF {
					return
				} else if err != nil {
					t.Fatal(err)
				}
			}
		},
		"ParseReaderAt": func() {
			m, err := ParseReaderAt(g, total)
			if err != nil {
				t.Fatal(err)
			}
			if n, err := m.WriteTo(io.Discard); err != nil || n != total {
				t.Fatal(n, err)
			}
		},
	} {
		if got := allocated(read); got > 1<<20 {
			t.Errorf("%s allocated %d bytes for a body of %d", name, got, size)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range shapes {
		f.Add([]byte(s), uint8(0))
	}
	f.Fuzz(func(t *testing.T, data []byte, limits uint8) {
		if len(data) > 1<<14 {
			return
		}
		l := Limits{}
		if limits&1 != 0 {
			l.MaxEntities = 3
		}
		if limits&2 != 0 {
			l.MaxDepth = 1
		}
		if limits&4 != 0 {
			l.MaxHeaderFieldBytes = 16
		}
		if limits&8 != 0 {
			l.MaxTotalBytes = 100
		}
		if limits&16 != 0 {
			l.MaxHeadersPerEntity = 2
		}
		if limits&32 != 0 {
			l.MaxHeaderBlockBytes = 40
		}
		checkReading(t, data, WithLimits(l))
	})
}

func FuzzReader(f *testing.F) {
	for _, s := range shapes {
		f.Add([]byte(s), uint8(1))
	}
	f.Fuzz(func(t *testing.T, data []byte, step uint8) {
		r := NewReader(&stepReader{data, int(step) + 1})
		var covered int
		for {
			ev, err := r.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			covered += len(ev.Bytes())
			if ev.Kind == EventEntityStart && ev.Entity == KindLeaf && step%2 == 0 {
				if _, err := io.Copy(io.Discard, r.Content()); err != nil {
					t.Fatal(err)
				}
				covered = -1 << 40
			}
		}
		if covered >= 0 && covered != len(data) {
			t.Fatalf("covered %d of %d", covered, len(data))
		}
	})
}

func FuzzScanHeaderBlock(f *testing.F) {
	for _, s := range shapes {
		f.Add([]byte(s), 0)
	}
	f.Fuzz(func(t *testing.T, data []byte, max int) {
		if b, ok := ScanHeaderBlock(data, max); ok && (b.Fields < 1 || b.Length > b.BodyOffset || b.BodyOffset > len(data)) {
			t.Fatalf("%+v of %d bytes", b, len(data))
		}
	})
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}
