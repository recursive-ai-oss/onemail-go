package pop3_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/pop3"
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

var long = strings.Repeat("t", 9000)

func authenticate(t *testing.T, m sasl.Mechanism, replies ...string) (state error, lines []string, err error) {
	nc, sent := script(t, "", replies...)
	c := pop3.NewConn(nc, "localhost", pop3.AllowInsecureAuth())
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	_, err = c.Authenticate(ctx, m)
	state = c.Err()
	return state, sent(), err
}

func TestEarlySuccess(t *testing.T) {
	for name, c := range map[string]struct {
		m       sasl.Mechanism
		replies []string
	}{
		"credentials not sent":  {sasl.XOAuth2("u", long), []string{"+OK"}},
		"LOGIN without prompts": {sasl.Login("u", "p"), []string{"+OK"}},
		"SPNEGO incomplete":     {sasl.GSSSPNEGO(context1{false}, "pop", "h"), []string{"+OK"}},
		"cancel answered yes":   {sasl.CRAMMD5("u", "p"), []string{"+ !!!", "+OK"}},
	} {
		state, _, err := authenticate(t, c.m, c.replies...)
		if !errors.Is(err, sasl.ErrExchange) || state == nil {
			t.Errorf("%s: %v, connection: %v", name, err, state)
		}
	}
}

// RFC 5034 section 4: an AUTH command is 255 octets at most with its CRLF. A
// longer initial response is left off and sent after an empty challenge.
func TestAuthLineLimit(t *testing.T) {
	// "AUTH EXTERNAL " is 14 octets; 177 octets encode to 236, 178 to 240.
	for _, n := range []int{177, 178} {
		name := strings.Repeat("a", n)
		arg := base64.StdEncoding.EncodeToString([]byte(name))
		replies, want := []string{"+OK"}, []string{"AUTH EXTERNAL " + arg}
		if len(want[0])+2 > 255 {
			replies, want = []string{"+ ", "+OK"}, []string{"AUTH EXTERNAL", arg}
		}
		_, sent, err := authenticate(t, sasl.External(name), replies...)
		if err != nil || !slices.Equal(sent, want) {
			t.Errorf("%d: %v, %d lines, the first of %d octets", n, err, len(sent), len(sent[0])+2)
		}
	}
}

// A listing with a line that cannot be read is an error, not a shorter
// listing.
func TestUnreadableListing(t *testing.T) {
	for _, line := range []string{"nonsense", "2", "two 20", "", "-2 20"} {
		for _, verb := range []string{"LIST", "UIDL"} {
			nc, sent := script(t, "", "+OK\r\n1 10\r\n"+line+"\r\n3 30\r\n.", "+OK")
			c := pop3.NewConn(nc, "localhost")
			var n int
			var err error
			if verb == "LIST" {
				var l []pop3.ListEntry
				l, err = c.List(context.Background())
				n = len(l)
			} else {
				var u []pop3.UIDEntry
				u, err = c.UIDL(context.Background())
				n = len(u)
			}
			if !errors.Is(err, pop3.ErrViolation) || n != 0 {
				t.Errorf("%s %q: %d entries, %v", verb, line, n, err)
			}
			sent()
		}
	}
}

// RFC 6856: after UTF8 names and passwords are UTF-8, and a command of the
// caller's is sent as it is given.
func TestRawUTF8Command(t *testing.T) {
	nc, sent := script(t, "", "+OK", "+OK")
	c := pop3.NewConn(nc, "localhost")
	if _, err := c.Command(context.Background(), "USER", "jörg"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), "XFOO", "日本"); err != nil {
		t.Fatal(err)
	}
	if got := sent(); !slices.Equal(got, []string{"USER j\xc3\xb6rg", "XFOO 日本"}) {
		t.Errorf("%q", got)
	}
}
