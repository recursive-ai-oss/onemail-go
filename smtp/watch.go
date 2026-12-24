package smtp

import (
	"fmt"
	"io"
	"strings"

	"recursiveai.org/go/onemail/eml"
)

// binaryWatch passes on a message read from a reader and fails when a part of
// it turns out to be binary. MAIL has declared the body by then (RFC 3030
// section 3), and carrying such a part on would rewrite its line breaks, so the
// message cannot be completed. The end of the content is not reported before
// all of it has been examined.
type binaryWatch struct {
	r     io.Reader
	pipe  *io.PipeWriter
	found chan struct{} // closed when a binary part has been seen
	done  chan struct{} // closed when the examination is over
}

func watchBinary(r io.Reader) *binaryWatch {
	pr, pw := io.Pipe()
	w := &binaryWatch{r: r, pipe: pw, found: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		// The parts are counted and not kept, so any number of them is read.
		events := eml.NewReader(pr, eml.WithLimits(eml.Limits{MaxEntities: -1, MaxTotalBytes: -1}))
		for {
			e, err := events.Next()
			if err != nil {
				break
			}
			if e.Kind == eml.EventEntityStart &&
				strings.EqualFold(strings.TrimSpace(events.Header().Get("Content-Transfer-Encoding")), "binary") {
				close(w.found)
				break
			}
		}
		// Nothing more is looked at, and writing must not block.
		io.Copy(io.Discard, pr)
	}()
	return w
}

func (w *binaryWatch) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if n > 0 {
		if _, werr := w.pipe.Write(p[:n]); werr != nil {
			return 0, werr
		}
	}
	if err == io.EOF {
		w.Close()
	}
	select {
	case <-w.found:
		return 0, fmt.Errorf("%w: a part of a message from a reader is binary; it is sent unaltered only when the message's own header says Content-Transfer-Encoding: binary", ErrDowngradeRefused)
	default:
	}
	return n, err
}

// Close ends the examination and waits for it.
func (w *binaryWatch) Close() error {
	w.pipe.Close()
	<-w.done
	return nil
}
