package mbox

import (
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

type pieces struct {
	r io.Reader
	n int
}

func (p pieces) Read(b []byte) (int, error) { return p.r.Read(b[:min(len(b), p.n)]) }

// Reading gives the same bytes whatever the sizes of the reads on either side,
// including ones that end inside a quoted line.
func TestUnquoteAnyReadSize(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	atoms := []string{">", ">", "From ", "Fro", "F", "\n", "\n", " x", "mail"}
	for round := range 300 {
		var b strings.Builder
		for range r.IntN(120) {
			b.WriteString(atoms[r.IntN(len(atoms))])
		}
		stored := b.String()
		for _, nested := range []bool{true, false} {
			var want []byte
			q := quoting{strip: true, nested: nested}
			for i := range len(stored) {
				want = q.transform(want, []byte(stored[i:i+1]))
			}
			want = q.flush(want)
			source, into := 1+r.IntN(90), 1+r.IntN(200)
			reader := &quotedReader{r: pieces{strings.NewReader(stored), source}, q: quoting{strip: true, nested: nested}}
			var got []byte
			buf := make([]byte, into)
			for {
				n, err := reader.Read(buf[:1+r.IntN(into)])
				got = append(got, buf[:n]...)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if string(got) != string(want) {
				t.Fatalf("round %d, nested %v: %q read as %q, want %q", round, nested, stored, got, want)
			}
		}
	}
}

// The search for a "From " line agrees with the general one, however many
// letters "F" come before it.
func TestIndexLineFrom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	atoms := []string{"F", "F", "F", "From ", "\n", "\nFrom", "rom ", "x"}
	for range 3000 {
		var b strings.Builder
		for range r.IntN(200) {
			b.WriteString(atoms[r.IntN(len(atoms))])
		}
		if got, want := indexLineFrom([]byte(b.String())), strings.Index(b.String(), "\nFrom "); got != want {
			t.Fatalf("%q: %d, want %d", b.String(), got, want)
		}
	}
}
