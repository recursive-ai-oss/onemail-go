package imap_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/item"
)

const preauth = "* PREAUTH [CAPABILITY IMAP4rev1 IDLE] ready"

func connect(t *testing.T, greeting string, replies map[string]string, opts ...imap.Option) (*imap.Client, *fakeServer) {
	t.Helper()
	s := newFakeServer(greeting, replies)
	t.Cleanup(s.close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	// The scripted server has no TLS.
	opts = append([]imap.Option{imap.WithSecurity(imap.StartTLSIfOffered)}, opts...)
	c, err := imap.Dial(ctx, s.address, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, s
}

func TestPreauthWithRequiredStartTLSFails(t *testing.T) {
	s := newFakeServer("* PREAUTH [CAPABILITY IMAP4rev1 STARTTLS] ready", nil)
	defer s.close()
	c, err := imap.Dial(context.Background(), s.address, imap.WithSecurity(imap.StartTLS))
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, imap.ErrTLSRequired) {
		t.Fatal(err)
	}
	s.close()
	if got := s.commands(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

// By default a session is encrypted or does not happen, with or without a
// password, and the error names the option that allows the other.
func TestEncryptionRequiredByDefault(t *testing.T) {
	for greeting, want := range map[string]string{
		"* OK [CAPABILITY IMAP4rev1] ready": "imap: server offers no encryption " +
			"(use WithSecurity(imap.StartTLSIfOffered) to allow that)",
		"* PREAUTH [CAPABILITY IMAP4rev1 STARTTLS] ready": "imap: the server greeted with PREAUTH " +
			"on an unencrypted connection (use WithSecurity(imap.StartTLSIfOffered) to allow that)",
	} {
		s := newFakeServer(greeting, nil)
		c, err := imap.Dial(context.Background(), s.address)
		if err == nil {
			c.Close()
		}
		if !errors.Is(err, imap.ErrTLSRequired) || err.Error() != want {
			t.Error(err)
		}
		s.close()
		if got := s.commands(); len(got) != 0 {
			t.Errorf("sent %q", got)
		}
	}
}

// Bytes that follow the OK of STARTTLS arrived in clear. They must not be read
// as if they had come over TLS: the connection ends and nothing more is sent.
func TestDataBeforeHandshakeEndsConnection(t *testing.T) {
	s := newFakeServer("* OK [CAPABILITY IMAP4rev1 STARTTLS] ready", nil)
	// The injected lines travel in the same packet as the OK.
	s.replies = map[string]string{"STARTTLS": ""}
	s.injectAfterOK = "* CAPABILITY IMAP4rev1 AUTH=PLAIN\r\n"
	defer s.close()
	c, err := imap.Dial(context.Background(), s.address, imap.WithSecurity(imap.StartTLS))
	if err == nil {
		c.Close()
	}
	if !errors.Is(err, imap.ErrViolation) {
		t.Fatal(err)
	}
	s.close()
	if got := s.commands(); !slices.Equal(got, []string{"STARTTLS"}) {
		t.Errorf("sent %q", got)
	}
}

func TestMissingCapabilitySendsNothing(t *testing.T) {
	c, s := connect(t, "* PREAUTH [CAPABILITY IMAP4rev1] ready", nil)
	ctx := context.Background()
	_, sortErr := c.Sort(ctx, []imap.SortKey{{Key: imap.SortDate}}, imap.All())
	_, idErr := c.ID(ctx, nil)
	for _, err := range []error{sortErr, idErr, c.Unselect(ctx)} {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Error(err)
		}
	}
	if got := s.commands(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

// A section may come as a literal, one too large to buffer included, as a
// literal8 or as a quoted string. NIL is not an empty download.
func TestDownload(t *testing.T) {
	big := strings.Repeat("x", 5000)
	for name, c := range map[string]struct{ reply, want string }{
		"literal":  {"* 1 FETCH (UID 7 BODY[] {5000}\r\n" + big + ")\r\n", big},
		"literal8": {"* 1 FETCH (BODY[] ~{3}\r\nabc UID 7)\r\n", "abc"},
		"quoted":   {"* 1 FETCH (UID 7 BODY[] \"abc\")\r\n", "abc"},
		"empty":    {"* 1 FETCH (UID 7 BODY[] \"\")\r\n", ""},
		"nil":      {"* 1 FETCH (UID 7 BODY[] NIL)\r\n", "error"},
		"nothing":  {"", "error"},
	} {
		client, _ := connect(t, preauth, map[string]string{"UID FETCH": c.reply}, imap.WithLimits(imap.Limits{MaxBufferedLiteral: 100}))
		var b strings.Builder
		n, err := client.Download(context.Background(), 7, "", &b)
		if c.want == "error" {
			if !errors.Is(err, imap.ErrNoContent) {
				t.Errorf("%s: %v", name, err)
			}
		} else if err != nil || b.String() != c.want || n != int64(len(c.want)) {
			t.Errorf("%s: %d %v", name, n, err)
		}
	}
}

func TestFetchStoppedEarlyStaysUsable(t *testing.T) {
	c, _ := connect(t, preauth, map[string]string{
		"FETCH": "* 1 FETCH (UID 1)\r\n* 2 FETCH (BODY[] {3}\r\nabc)\r\n",
	})
	ctx := context.Background()
	for m, err := range c.Fetch(ctx, imap.SeqAll(), imap.FetchUID()) {
		if err != nil || m.UID != 1 {
			t.Fatal(m, err)
		}
		if err := c.Noop(ctx); !errors.Is(err, imap.ErrBusy) {
			t.Error(err)
		}
		break
	}
	if err := c.Noop(ctx); err != nil {
		t.Fatal(err)
	}
}

// Idle ends with its context or a dropped connection, and leaves nothing
// running.
func TestIdle(t *testing.T) {
	before := runtime.NumGoroutine()
	for _, drop := range []bool{false, true} {
		reply := "* 4 EXISTS\r\n"
		if drop {
			reply += "DROP"
		}
		s := newFakeServer(preauth, map[string]string{"IDLE": reply})
		c, err := imap.Dial(context.Background(), s.address, imap.WithSecurity(imap.NoTLS))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		var events []imap.EventKind
		var failed error
		for e, err := range c.Idle(ctx) {
			if err != nil {
				failed = err
				break
			}
			events = append(events, e.Kind)
			if !drop {
				cancel()
			}
		}
		cancel()
		if len(events) == 0 || events[0] != imap.EventExists {
			t.Error(drop, events)
		}
		if drop {
			if !errors.Is(failed, imap.ErrClosed) {
				t.Error(failed)
			}
		} else if err := c.Noop(context.Background()); failed != nil || err != nil {
			t.Error(failed, err)
		}
		c.Close()
		s.close()
	}
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i == 100 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Each response is within the limits, but not all of them together.
func TestManyResponsesAreBounded(t *testing.T) {
	line := "* LIST () \"/\" \"" + strings.Repeat("x", 100) + "\"\r\n"
	c, _ := connect(t, preauth, map[string]string{"LIST": strings.Repeat(line, 100)}, imap.WithLimits(imap.Limits{MaxResponse: 1000}))
	if _, err := c.List(context.Background(), "", "*"); !errors.Is(err, item.ErrLimit) {
		t.Fatal(err)
	}
}

func TestRawLinesWithoutGreeting(t *testing.T) {
	s := newFakeServer("not IMAP yet", nil)
	defer s.close()
	ctx := context.Background()
	c, err := imap.DialConn(ctx, s.address, imap.WithoutGreeting())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if line, bare, err := c.ReadLine(ctx); err != nil || bare || string(line) != "not IMAP yet" {
		t.Fatal(string(line), bare, err)
	}
	if err := c.WriteLine(ctx, "a\r\nb"); !errors.Is(err, imap.ErrArgument) {
		t.Error(err)
	}
	if err := c.WriteLine(ctx, "x NOOP"); err != nil {
		t.Fatal(err)
	}
	if line, _, err := c.ReadLine(ctx); err != nil || string(line) != "x OK done" {
		t.Fatal(string(line), err)
	}
}
