package pop3_test

import (
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/internal/livetest"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/sasl"
)

// The tests here run against a real server; package livetest describes the
// variables that name it. The account's mail is filled over IMAP.

var liveModes = []struct {
	name, env string
	security  pop3.Security
}{{"stls", "POP3", pop3.StartTLS}, {"implicit-tls", "POP3S", pop3.TLS}}

func liveOptions(t *testing.T, env string, security pop3.Security, opts ...pop3.Option) (string, []pop3.Option) {
	address, dial := livetest.Server(t, env)
	return address, append([]pop3.Option{pop3.WithSecurity(security), pop3.WithDialer(dial), pop3.WithTLSConfig(livetest.TLS(t))}, opts...)
}

func credentials() pop3.Option {
	return pop3.WithCredentials(sasl.Credentials{Username: livetest.User(), Password: livetest.Password()})
}

func liveClient(t *testing.T, env string, security pop3.Security, opts ...pop3.Option) *pop3.Client {
	t.Helper()
	address, all := liveOptions(t, env, security, append([]pop3.Option{credentials()}, opts...)...)
	c, err := pop3.Connect(livetest.Context(t), address, all...)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestLiveRefusesPlaintext(t *testing.T) {
	var sent bytes.Buffer
	address, opts := liveOptions(t, "POP3", pop3.NoTLS, credentials(), pop3.WithTrace(func(out bool, data []byte) {
		if out {
			sent.Write(data)
		}
	}))
	if c, err := pop3.Connect(livetest.Context(t), address, opts...); err == nil {
		c.Close()
	}
	livetest.NoPassword(t, sent.String())
}

func TestLiveMechanisms(t *testing.T) {
	for _, mode := range liveModes {
		t.Run(mode.name, func(t *testing.T) {
			for _, name := range livetest.Mechanisms {
				t.Run(name, func(t *testing.T) {
					address, opts := liveOptions(t, mode.env, mode.security)
					ctx := livetest.Context(t)
					c, err := pop3.Connect(ctx, address, opts...)
					if err != nil {
						t.Fatalf("connect: %v", err)
					}
					defer c.Close()
					state, ok := c.Conn().TLSState()
					if !ok {
						t.Fatal("not encrypted")
					}
					m := livetest.Mechanism(t, name, c.Capabilities().SASL(), state, address)
					if err := c.Authenticate(ctx, m); err != nil {
						livetest.Refused(t, err)
					}
					if _, _, err := c.Stat(ctx); err != nil {
						t.Errorf("after auth: %v", err)
					}
				})
			}
			t.Run("selected", func(t *testing.T) {
				if c := liveClient(t, mode.env, mode.security); !c.Authenticated() {
					t.Error("not authenticated")
				}
			})
			t.Run("USER-PASS", func(t *testing.T) {
				address, opts := liveOptions(t, mode.env, mode.security)
				ctx := livetest.Context(t)
				c, err := pop3.Connect(ctx, address, opts...)
				if err != nil {
					t.Fatalf("connect: %v", err)
				}
				defer c.Close()
				if err := c.Login(ctx, livetest.User(), livetest.Password()); err != nil {
					t.Fatalf("login: %v", err)
				}
			})
		})
	}
}

// fill leaves exactly the given messages in the account.
func fill(t *testing.T, messages ...[]byte) {
	t.Helper()
	ctx := livetest.Context(t)
	c := livetest.IMAP(t)
	box, err := c.Select(ctx, "INBOX")
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if box.Exists > 0 {
		if _, err := c.Store(ctx, imap.SeqAll(), imap.AddFlags, []string{`\Deleted`}); err != nil {
			t.Fatalf("store: %v", err)
		}
		if _, err := c.Expunge(ctx); err != nil {
			t.Fatalf("expunge: %v", err)
		}
	}
	for _, m := range messages {
		if _, err := c.Append(ctx, "INBOX", imap.AppendMessage{Data: m}); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	if err := c.Logout(ctx); err != nil {
		t.Fatalf("logout: %v", err)
	}
}

func TestLiveMail(t *testing.T) {
	for _, mode := range liveModes {
		for _, pipelined := range []bool{true, false} {
			name := mode.name + "/pipelined"
			var extra []pop3.Option
			if !pipelined {
				name = mode.name + "/one-at-a-time"
				extra = append(extra, pop3.WithoutPipelining())
			}
			t.Run(name, func(t *testing.T) {
				livetest.Server(t, mode.env)
				first, second := livetest.Message(livetest.ID()), livetest.Message(livetest.ID())
				fill(t, first, second)
				ctx := livetest.Context(t)
				c := liveClient(t, mode.env, mode.security, extra...)
				count, size, err := c.Stat(ctx)
				if err != nil || count != 2 || size <= 0 {
					t.Fatalf("STAT: %d %d %v", count, size, err)
				}
				list, err := c.List(ctx)
				if err != nil || len(list) != 2 || list[0].Size+list[1].Size != size {
					t.Fatalf("LIST: %v %v", list, err)
				}
				uids, err := c.UIDL(ctx)
				if err != nil || len(uids) != 2 || uids[0].UID == uids[1].UID {
					t.Fatalf("UIDL: %v %v", uids, err)
				}
				for i, want := range [][]byte{first, second} {
					var got bytes.Buffer
					if _, err := c.Retrieve(ctx, i+1, &got); err != nil {
						t.Fatalf("RETR: %v", err)
					}
					livetest.SameMessage(t, got.Bytes(), want)
				}
				top, err := c.OpenTop(ctx, 1, 2)
				if err != nil {
					t.Fatalf("TOP: %v", err)
				}
				head, err := io.ReadAll(top)
				top.Close()
				end := bytes.Index(first, []byte("\r\n\r\n")) + 4
				if err != nil || !bytes.HasSuffix(head, append(first[:end:end], ".\r\n..\r\n"...)) {
					t.Errorf("TOP: %q %v", head, err)
				}
				messages := 0
				for _, err := range c.Messages(ctx, []int{1, 2}) {
					if err != nil {
						t.Fatalf("messages: %v", err)
					}
					messages++
				}
				if messages != 2 {
					t.Errorf("messages = %d", messages)
				}
				if err := c.Delete(ctx, 1); err != nil {
					t.Fatalf("DELE: %v", err)
				}
				if err := c.Reset(ctx); err != nil {
					t.Fatalf("RSET: %v", err)
				}
				if count, _, _ := c.Stat(ctx); count != 2 {
					t.Errorf("after RSET: %d", count)
				}
				if err := c.Delete(ctx, 1); err != nil {
					t.Fatalf("DELE: %v", err)
				}
				if err := c.Quit(ctx); err != nil {
					t.Fatalf("QUIT: %v", err)
				}
				left, err := liveClient(t, mode.env, mode.security).UIDL(ctx)
				if err != nil || len(left) != 1 || left[0].UID != uids[1].UID {
					t.Errorf("after DELE: %v %v, had %v", left, err, uids)
				}
			})
		}
	}
}
