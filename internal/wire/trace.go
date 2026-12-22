package wire

import (
	"io"
	"sync"
)

// TextTrace returns a TraceFunc that writes a session to w a line at a time,
// "C: " before what was sent and "S: " before what was received. A line is cut
// after maxLine bytes; zero or less means 1,000. A line is written once its
// line end has passed. Errors of w are ignored.
func TextTrace(w io.Writer, maxLine int) TraceFunc {
	if maxLine <= 0 {
		maxLine = 1000
	}
	var (
		mu    sync.Mutex
		lines [2][]byte
		cut   [2]bool
	)
	return func(sent bool, data []byte) {
		mu.Lock()
		defer mu.Unlock()
		side, prefix := 0, "S: "
		if sent {
			side, prefix = 1, "C: "
		}
		for _, b := range data {
			switch {
			case b == '\n':
				out := append([]byte(prefix), lines[side]...)
				if cut[side] {
					out = append(out, "..."...)
				}
				w.Write(append(out, '\n'))
				lines[side], cut[side] = lines[side][:0], false
			case b == '\r':
			case len(lines[side]) >= maxLine:
				cut[side] = true
			case b < 0x20 && b != '\t' || b == 0x7f:
				lines[side] = append(lines[side], '.') // keep terminals safe
			default:
				lines[side] = append(lines[side], b)
			}
		}
	}
}
