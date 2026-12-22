package smtp

import (
	"bytes"
	"io"
	"math/rand/v2"
	"testing"
)

// pieces hands out data in reads of random sizes.
type pieces struct {
	data []byte
	r    *rand.Rand
}

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.data) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.data[:min(len(p.data), 1+p.r.IntN(9))])
	p.data = p.data[n:]
	return n, nil
}

func TestLineEndsAcrossReads(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		data := make([]byte, r.IntN(60))
		for i := range data {
			data[i] = "ab.\r\r\n\n"[r.IntN(7)]
		}
		var want []byte
		for i := 0; i < len(data); i++ {
			switch data[i] {
			case '\r':
				if i+1 < len(data) && data[i+1] == '\n' {
					i++
				}
				want = append(want, "\r\n"...)
			case '\n':
				want = append(want, "\r\n"...)
			default:
				want = append(want, data[i])
			}
		}
		got, err := io.ReadAll(&crlfReader{r: &pieces{data, r}})
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%q: %q, %v; want %q", data, got, err, want)
		}
		if normalized(data) != bytes.Equal(data, want) {
			t.Fatalf("normalized(%q) = %v", data, normalized(data))
		}
	}
}
