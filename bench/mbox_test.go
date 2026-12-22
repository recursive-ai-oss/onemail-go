package bench_test

import (
	"bytes"
	"errors"
	"io"
	"time"

	gombox "github.com/emersion/go-mbox"
	"recursiveai.org/go/onemail/mbox"
)

// mboxOf writes the messages in the mboxrd convention with LF line endings, as
// Unix stores do, and returns what each message holds.
func mboxOf(specs []spec, quoted bool) (file []byte, messages [][]byte) {
	var b bytes.Buffer
	for i, s := range specs {
		m := render(s)
		// Some bodies have lines a store has to quote.
		if quoted && i%5 == 0 && len(s.Atts) == 0 && s.HTML == "" {
			m = append(m, "From the desk of the sender.\r\n>From an earlier message.\r\n"...)
		}
		m = bytes.ReplaceAll(m, []byte("\r\n"), []byte("\n"))
		messages = append(messages, lf(m))
		b.WriteString("From " + s.From.Addr + " " + s.Date.Format(time.ANSIC) + "\n")
		for line := range bytes.Lines(m) {
			if bytes.HasPrefix(bytes.TrimLeft(line, ">"), []byte("From ")) {
				b.WriteByte('>')
			}
			b.Write(line)
		}
		b.WriteString("\n")
	}
	return b.Bytes(), messages
}

// readMbox takes every message's bytes, and keeps them when checking.
func mboxOurs(data []byte, keep taker) (out []sumAtt, err error) {
	f := mbox.NewFile(bytes.NewReader(data), int64(len(data)))
	for m, err := range f.Messages() {
		if err != nil {
			return nil, err
		}
		r, err := m.Open()
		if err != nil {
			return nil, err
		}
		got, err := keep.read("", r)
		r.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, nil
}

func mboxGo(data []byte, keep taker) (out []sumAtt, err error) {
	r := gombox.NewReader(bytes.NewReader(data))
	for {
		m, err := r.NextMessage()
		if errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		got, err := keep.read("", m)
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
}

func init() {
	register("ReadMbox", func() ([]row, error) {
		var rows []row
		for _, v := range []struct {
			name   string
			quoted bool
		}{{"corpus", false}, {"quoted-lines", true}} {
			data, want := mboxOf(corpusSpecs(200), v.quoted)
			r := row{name: v.name, bytes: int64(len(data))}
			for _, c := range []struct {
				name string
				read func([]byte, taker) ([]sumAtt, error)
			}{{ours, mboxOurs}, {"go-mbox", mboxGo}} {
				r.contenders = append(r.contenders, contender{
					name: c.name,
					check: func() error {
						got, err := c.read(data, true)
						if err != nil {
							return err
						}
						messages := make([][]byte, len(got))
						for i := range got {
							messages[i] = lf(got[i].Data)
						}
						return same(messages, want)
					},
					run: func() error {
						_, err := c.read(data, false)
						return err
					},
				})
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}
