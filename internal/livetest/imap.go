package livetest

import (
	"bytes"
	"testing"
	"time"

	"recursiveai.org/go/onemail/imap"
)

// IMAP signs in to the server's IMAP service, over implicit TLS when
// ONEMAIL_TEST_IMAPS is set and with STARTTLS otherwise.
func IMAP(t testing.TB, opts ...imap.Option) *imap.Client {
	t.Helper()
	name, mode := "IMAPS", imap.WithImplicitTLS()
	if Env(name, "") == "" {
		name, mode = "IMAP", imap.WithStartTLS(imap.StartTLSRequired)
	}
	address, dial := Server(t, name)
	ctx := Context(t)
	c, err := imap.Dial(ctx, address, append([]imap.Option{mode, imap.WithDialer(dial), imap.WithTLSConfig(TLS(t))}, opts...)...)
	if err != nil {
		t.Fatalf("IMAP: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.Login(ctx, User(), Password()); err != nil {
		t.Fatalf("IMAP login: %v", err)
	}
	return c
}

// Delivered waits for the message with the token in its subject and returns
// its bytes as the server has them: over IMAP when the server has it, and from
// the sink directory when ONEMAIL_TEST_SINK is set.
func Delivered(t testing.TB, id string) []byte {
	t.Helper()
	if Env("SINK", "") != "" {
		return Sunk(t, id)
	}
	ctx := Context(t)
	c := IMAP(t)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		// Selecting again makes every server show what has arrived.
		box, err := c.Select(ctx, "INBOX")
		if err != nil {
			t.Fatalf("select: %v", err)
		}
		if box.Exists == 0 {
			continue
		}
		var uid uint32
		// Listing is used and not SEARCH, which some servers answer from an
		// index that is filled later.
		for m, err := range c.Fetch(ctx, imap.SeqAll(), imap.FetchUID(), imap.FetchHeaderFields("Message-ID")) {
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if fields, ok := m.Section("HEADER.FIELDS"); ok && bytes.Contains(fields, []byte(id)) {
				uid = m.UID
			}
		}
		if uid == 0 {
			continue
		}
		for m, err := range c.Fetch(ctx, imap.UIDs(uid), imap.FetchSource()) {
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if data, ok := m.Source(); ok {
				return data
			}
		}
		t.Fatal("the fetch returned no message")
	}
	t.Fatalf("message %s did not arrive", id)
	return nil
}
