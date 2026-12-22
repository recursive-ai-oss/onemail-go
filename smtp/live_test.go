package smtp_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onemail/internal/livetest"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

// The tests here run against a real submission server; package livetest
// describes the variables that name it.

var liveModes = []struct {
	name, env string
	security  smtp.Security
}{{"starttls", "SMTP", smtp.StartTLS}, {"implicit-tls", "SMTPS", smtp.TLS}}

func liveOptions(t *testing.T, env string, security smtp.Security, opts ...smtp.Option) (string, []smtp.Option) {
	address, dial := livetest.Server(t, env)
	return address, append([]smtp.Option{smtp.WithSecurity(security), smtp.WithDialer(dial), smtp.WithTLSConfig(livetest.TLS(t))}, opts...)
}

func credentials() smtp.Option {
	return smtp.WithCredentials(sasl.Credentials{Username: livetest.User(), Password: livetest.Password()})
}

func liveClient(t *testing.T, env string, security smtp.Security, opts ...smtp.Option) *smtp.Client {
	t.Helper()
	address, all := liveOptions(t, env, security, append([]smtp.Option{credentials()}, opts...)...)
	c, err := smtp.Connect(livetest.Context(t), address, all...)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestLiveRefusesPlaintext(t *testing.T) {
	var sent bytes.Buffer
	address, opts := liveOptions(t, "SMTP", smtp.NoTLS, credentials(), smtp.WithTrace(func(out bool, data []byte) {
		if out {
			sent.Write(data)
		}
	}))
	if c, err := smtp.Connect(livetest.Context(t), address, opts...); err == nil {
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
					c, err := smtp.Connect(ctx, address, opts...)
					if err != nil {
						t.Fatalf("connect: %v", err)
					}
					defer c.Close()
					state, ok := c.Conn().TLSState()
					if !ok {
						t.Fatal("not encrypted")
					}
					m := livetest.Mechanism(t, name, c.Capabilities().Auth(), state, address)
					if _, err := c.Conn().Auth(ctx, m); err != nil {
						livetest.Refused(t, err)
					}
					if _, err := c.Noop(ctx); err != nil {
						t.Errorf("after auth: %v", err)
					}
				})
			}
			t.Run("selected", func(t *testing.T) {
				if c := liveClient(t, mode.env, mode.security); !c.Authenticated() {
					t.Error("not authenticated")
				}
			})
		})
	}
}

// liveSend sends data and checks what arrived.
func liveSend(t *testing.T, c *smtp.Client, id string, data []byte, opts ...smtp.SendOption) *smtp.Result {
	t.Helper()
	r, err := c.Send(livetest.Context(t), smtp.FromBytes(data), opts...)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if !r.Delivered() {
		t.Fatalf("not delivered: %+v", r)
	}
	livetest.SameMessage(t, livetest.Delivered(t, id), data)
	return r
}

func offered(t *testing.T, c *smtp.Client, extension string) {
	t.Helper()
	if !c.Capabilities().Has(extension) {
		t.Skipf("not offered: %s", extension)
	}
}

func TestLiveSend(t *testing.T) {
	for _, mode := range liveModes {
		t.Run(mode.name, func(t *testing.T) {
			t.Run("DATA", func(t *testing.T) {
				id := livetest.ID()
				c := liveClient(t, mode.env, mode.security, smtp.WithoutChunking())
				if r := liveSend(t, c, id, livetest.Message(id)); r.Chunking {
					t.Error("chunked")
				}
			})
			t.Run("without-PIPELINING", func(t *testing.T) {
				id := livetest.ID()
				c := liveClient(t, mode.env, mode.security, smtp.WithoutPipelining())
				liveSend(t, c, id, livetest.Message(id))
			})
			t.Run("CHUNKING", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security, smtp.WithChunkSize(100))
				offered(t, c, "CHUNKING")
				id := livetest.ID()
				if r := liveSend(t, c, id, livetest.Message(id)); !r.Chunking {
					t.Error("not chunked")
				}
			})
			t.Run("PIPELINING", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security)
				offered(t, c, "PIPELINING")
				// A second recipient the server may refuse: the replies must
				// still pair with their commands, and the session stay usable.
				for range 3 {
					id := livetest.ID()
					r := liveSend(t, c, id, livetest.Message(id), smtp.WithRecipients("nobody-here@localhost.invalid", livetest.Address()))
					if !slices.Contains(r.Accepted(), livetest.Address()) || len(r.Recipients) != 2 {
						t.Errorf("recipients: %+v", r.Recipients)
					}
				}
			})
			t.Run("BINARYMIME", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security)
				offered(t, c, "BINARYMIME")
				id := livetest.ID()
				data := []byte("From: <" + livetest.Address() + ">\r\nTo: <" + livetest.Address() + ">\r\nSubject: " + id +
					"\r\nMessage-ID: <" + id + "@example.test>\r\nDate: Tue, 22 Dec 2026 10:00:00 +0000\r\nMIME-Version: 1.0\r\n" +
					"Content-Type: application/octet-stream\r\nContent-Transfer-Encoding: binary\r\n\r\n\x01\x02 bare\nLF bare\rCR\r\n.\r\n\xff\xfe end")
				if r := liveSend(t, c, id, data); !r.Chunking {
					t.Error("not chunked")
				}
			})
			t.Run("SMTPUTF8", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security)
				offered(t, c, "SMTPUTF8")
				id := livetest.ID()
				data := bytes.Replace(livetest.Message(id), []byte("Subject: "+id), []byte("Subject: "+id+" Gr\u00fc\u00dfe \u2713"), 1)
				if r := liveSend(t, c, id, data); !r.SMTPUTF8 {
					t.Error("SMTPUTF8 not used")
				}
			})
			t.Run("DSN", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security)
				offered(t, c, "DSN")
				id := livetest.ID()
				liveSend(t, c, id, livetest.Message(id), smtp.WithDSN(smtp.DSN{Return: "HDRS", EnvelopeID: "env+" + id, Notify: []string{"FAILURE", "DELAY"}}))
			})
			t.Run("SIZE", func(t *testing.T) {
				c := liveClient(t, mode.env, mode.security)
				offered(t, c, "SIZE")
				limit, ok := c.Capabilities().MaxSize()
				if !ok || limit <= 0 || limit > 200<<20 {
					t.Skipf("not offered: a size limit worth testing (%d)", limit)
				}
				data := append(livetest.Message(livetest.ID()), bytes.Repeat([]byte(strings.Repeat("y", 98)+"\r\n"), int(limit/100)+1)...)
				if _, err := c.Send(livetest.Context(t), smtp.FromBytes(data)); err == nil {
					t.Error("a message over the limit was accepted")
				}
				if _, err := c.Noop(livetest.Context(t)); err != nil {
					t.Errorf("after the refusal: %v", err)
				}
			})
		})
	}
}
