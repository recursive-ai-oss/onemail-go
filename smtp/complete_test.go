package smtp_test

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

	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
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
	c := smtp.NewConn(nc, "localhost", smtp.AllowInsecureAuth())
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	_, err = c.Authenticate(ctx, m)
	state = c.Err()
	return state, sent(), err
}

// A success that comes before the exchange is complete signs nobody in, and
// the connection is closed: the server takes the client for authenticated.
func TestEarlySuccess(t *testing.T) {
	for name, c := range map[string]struct {
		m       sasl.Mechanism
		replies []string
	}{
		"credentials not sent":  {sasl.XOAuth2("u", long), []string{"235 ok"}},
		"LOGIN without prompts": {sasl.Login("u", "p"), []string{"235 ok"}},
		"CRAM-MD5 at once":      {sasl.CRAMMD5("u", "p"), []string{"235 ok"}},
		"SPNEGO incomplete":     {sasl.GSSSPNEGO(context1{false}, "smtp", "h"), []string{"235 ok"}},
		"GSSAPI without a name": {sasl.GSSAPI(context1{true}, "smtp", "h", "other"), []string{"235 ok"}},
		"cancel answered yes":   {sasl.CRAMMD5("u", "p"), []string{"334 !!!", "235 ok"}},
	} {
		state, _, err := authenticate(t, c.m, c.replies...)
		if !errors.Is(err, sasl.ErrExchange) || state == nil {
			t.Errorf("%s: %v, connection: %v", name, err, state)
		}
	}
	// A cancellation the server takes leaves the session usable.
	state, _, err := authenticate(t, sasl.CRAMMD5("u", "p"), "334 !!!", "501 cancelled")
	if !errors.Is(err, sasl.ErrExchange) || state != nil {
		t.Error(err, state)
	}
}

// RFC 4954 section 4: an AUTH command is 512 octets at most with its CRLF. A
// longer initial response is left off and sent after an empty challenge.
func TestAuthLineLimit(t *testing.T) {
	// "AUTH EXTERNAL " is 14 octets; 372 octets encode to 496, 373 to 500.
	for _, n := range []int{372, 373} {
		name := strings.Repeat("a", n)
		arg := base64.StdEncoding.EncodeToString([]byte(name))
		replies, want := []string{"235 ok"}, []string{"AUTH EXTERNAL " + arg}
		if len(want[0])+2 > 512 {
			replies, want = []string{"334 ", "235 ok"}, []string{"AUTH EXTERNAL", arg}
		}
		_, sent, err := authenticate(t, sasl.External(name), replies...)
		if err != nil || !slices.Equal(sent, want) {
			t.Errorf("%d: %v, %d lines, the first of %d octets", n, err, len(sent), len(sent[0])+2)
		}
	}
}
