package imap_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/sasl"
)

// script answers each line a client sends with the next reply, and after the
// last one reads on until the client closes.
func script(t *testing.T, greeting string, replies ...string) (net.Conn, func() []string) {
	a, b := net.Pipe()
	lines := []string{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer b.Close()
		if greeting != "" {
			io.WriteString(b, greeting+"\r\n")
		}
		for r := bufio.NewReader(b); ; {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			lines = append(lines, strings.TrimRight(line, "\r\n"))
			if len(replies) > 0 {
				fields := strings.Fields(line)
				reply := replies[0]
				if len(fields) > 0 {
					reply = strings.ReplaceAll(reply, "TAG", fields[0])
				}
				io.WriteString(b, reply+"\r\n")
				replies = replies[1:]
			}
		}
	}()
	return a, func() []string { a.Close(); <-done; return lines }
}

type context1 struct{ done bool }

func (c context1) NewContext(sasl.GSSTarget) (sasl.GSSContext, error) { return c, nil }
func (c context1) Step([]byte) ([]byte, bool, error)                  { return []byte("token"), c.done, nil }
func (context1) Wrap(p []byte) ([]byte, error)                        { return p, nil }
func (context1) Unwrap(p []byte) ([]byte, error)                      { return p, nil }

func TestEarlySuccess(t *testing.T) {
	for name, c := range map[string]struct {
		m       sasl.Mechanism
		replies []string
	}{
		"credentials not sent":  {sasl.Plain("", "u", "p"), []string{"TAG OK"}},
		"LOGIN without prompts": {sasl.Login("u", "p"), []string{"TAG OK"}},
		"SPNEGO incomplete":     {sasl.GSSSPNEGO(context1{false}, "imap", "h"), []string{"+ ", "a1 OK"}},
		"cancel answered yes":   {sasl.CRAMMD5("u", "p"), []string{"+ !!!", "a1 OK"}},
	} {
		nc, sent := script(t, "* OK [CAPABILITY IMAP4rev1] ready", c.replies...)
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		conn, err := imap.NewConn(ctx, nc, "localhost", imap.AllowInsecureAuth(), imap.WithSecurity(imap.NoTLS))
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Authenticate(ctx, c.m)
		if _, rerr := conn.Execute(ctx, imap.NewCommand("NOOP")); !errors.Is(err, sasl.ErrExchange) || rerr == nil {
			t.Errorf("%s: %v, then %v", name, err, rerr)
		}
		stop()
		sent()
	}
}
