package krb5

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

func established(t *testing.T, k *kdc, subkey bool) (*Context, *acceptor) {
	t.Helper()
	g, err := k.client(t, "secret").NewSecurityContext(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	first, done, err := g.Step(nil)
	if err != nil || done {
		t.Fatal(done, err)
	}
	s := k.acceptor()
	s.subkey = subkey
	reply, done, err := g.Step(s.accept(t, first))
	if err != nil || !done || reply != nil {
		t.Fatal(reply, done, err)
	}
	return g, s
}

func TestMessages(t *testing.T) {
	for _, subkey := range []bool{false, true} {
		g, s := established(t, newKDC(t), subkey)
		for i, c := range []struct {
			sealed     bool
			extra, rrc int
		}{{false, 0, 0}, {false, 0, 12}, {false, 0, 1000}, {true, 0, 0}, {true, 7, 28}} {
			message := []byte("from the server, number " + strings.Repeat("+", i))
			got, err := g.Unwrap(s.wrap(message, c.sealed, c.extra, c.rrc))
			if err != nil || !bytes.Equal(got, message) {
				t.Fatalf("%+v: %q, %v", c, got, err)
			}
		}
		for range 2 {
			token, err := g.Wrap([]byte("from the client"))
			if err != nil || string(s.unwrap(t, token)) != "from the client" {
				t.Fatal(err)
			}
		}
		sealed, err := g.Seal([]byte("private"))
		if err != nil {
			t.Fatal(err)
		}
		if plain, err := s.key.Decrypt(usageInitiatorSeal, sealed[16:]); err != nil || string(plain[:7]) != "private" || !bytes.Equal(plain[7:], sealed[:16]) {
			t.Fatal(plain, err)
		}
		s.peer++
		mic, err := g.MIC([]byte("signed"))
		if err != nil {
			t.Fatal(err)
		}
		s.checkMIC(t, []byte("signed"), mic)
		if err := g.VerifyMIC([]byte("signed too"), s.mic([]byte("signed too"))); err != nil {
			t.Fatal(err)
		}

		// Altered, replayed, skipped and reflected tokens are refused, and
		// refusing them does not lose the place.
		next := s.seq
		good := s.wrap([]byte("next"), false, 0, 0)
		for i := range good {
			altered := bytes.Clone(good)
			altered[i] ^= 1
			// The rotation count (bytes 6 and 7) is not protected: a change by a
			// multiple of the length leaves the same token.
			switch got, err := g.Unwrap(altered); {
			case errors.Is(err, ErrMutual):
			case err == nil && (i == 6 || i == 7) && string(got) == "next":
				g.seqIn--
			default:
				t.Fatalf("byte %d altered: %q, %v", i, got, err)
			}
		}
		if _, err := g.Unwrap(good); err != nil {
			t.Fatal(err)
		}
		reflected, _ := g.Wrap([]byte("mine"))
		s.seq = next
		replayed := s.wrap([]byte("next"), false, 0, 0)
		s.seq = next + 5
		for name, token := range map[string][]byte{"replayed": replayed, "skipped": s.wrap([]byte("x"), false, 0, 0),
			"reflected": reflected, "short": good[:15], "empty": good[:16], "MIC": s.mic(nil)} {
			if _, err := g.Unwrap(token); !errors.Is(err, ErrMutual) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := g.VerifyMIC([]byte("other"), s.mic([]byte("signed"))); !errors.Is(err, ErrMutual) {
			t.Errorf("MIC of another message: %v", err)
		}
	}
}

func TestMutualAuthentication(t *testing.T) {
	k := newKDC(t)
	// A clock that stands still, as a coarse one does between two ticks.
	now := time.Now()
	client := k.client(t, "secret", WithClock(func() time.Time { return now }))
	start := func(spnego bool) (*Context, []byte) {
		at := target
		at.SPNEGO = spnego
		g, err := client.NewSecurityContext(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		first, _, err := g.Step(nil)
		if err != nil {
			t.Fatal(err)
		}
		if spnego {
			first = mechToken(t, first)
		}
		return g, first
	}
	_, earlier := start(false)
	old := k.acceptor().accept(t, earlier)

	// A server without the service's key cannot read the ticket; one that
	// guesses cannot seal the reply.
	impostor := k.acceptor()
	impostor.keys = map[string]account{}
	for name, a := range k.keys {
		a.key, _ = randomKey(a.key.Type)
		impostor.keys[name] = a
	}
	for name, answer := range map[string]func(first []byte) []byte{
		"nothing":  func([]byte) []byte { return nil },
		"replayed": func([]byte) []byte { return old },
		"our own":  func(first []byte) []byte { return first },
		"echo of another time": func(first []byte) []byte {
			s := k.acceptor()
			s.badEcho = true
			return s.accept(t, first)
		},
		"altered": func(first []byte) []byte {
			r := k.acceptor().accept(t, first)
			r[len(r)-1] ^= 1
			return r
		},
	} {
		g, first := start(false)
		if _, done, err := g.Step(answer(first)); done || !errors.Is(err, ErrMutual) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := g.Wrap(nil); err == nil {
			t.Errorf("%s: usable after failure", name)
		}
	}
	g, first := start(false)
	var kerr *KDCError
	if _, _, err := g.Step(impostor.accept(t, first)); !errors.As(err, &kerr) {
		t.Errorf("error token: %v", err)
	}

	for name, answer := range map[string]func(reply []byte) []byte{
		"no proof":        func([]byte) []byte { return negResp(0, oidKerberos, nil, nil) },
		"rejected":        func(r []byte) []byte { return negResp(2, nil, r, nil) },
		"other mechanism": func(r []byte) []byte { return negResp(0, oidSPNEGO, r, nil) },
		"bad MIC":         func(r []byte) []byte { return negResp(0, oidKerberos, r, make([]byte, 28)) },
		"not negotiation": func(r []byte) []byte { return r },
	} {
		g, first := start(true)
		if _, done, err := g.Step(answer(k.acceptor().accept(t, first))); done || !errors.Is(err, ErrMutual) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNegotiation(t *testing.T) {
	k := newKDC(t)
	client := k.client(t, "secret")
	for name, c := range map[string]struct {
		state int
		mic   bool
		more  bool // a second round follows
	}{
		"completed":          {state: 0},
		"completed with MIC": {state: 0, mic: true},
		"MIC requested":      {state: 3, more: true},
		"incomplete":         {state: 1, mic: true, more: true},
	} {
		m := sasl.GSSSPNEGO(client, "smtp", "mail.example.test")
		first, err := m.Start()
		if err != nil {
			t.Fatal(err)
		}
		s := k.acceptor()
		s.subkey = true
		reply := s.accept(t, mechToken(t, first))
		var mic []byte
		if c.mic {
			mic = s.mic(mechTypes())
		}
		if err := m.Done(); err == nil {
			t.Errorf("%s: done too early", name)
		}
		out, err := m.Next(negResp(c.state, oidMSKrb5, reply, mic))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.more {
			body, err := expect(out, tagContext|1)
			if err != nil {
				t.Fatal(err)
			}
			s.checkMIC(t, mechTypes(), parseRecord(body).octets(3))
			if err := m.Done(); err == nil {
				t.Errorf("%s: done before the server completed", name)
			}
			if out, err = m.Next(negResp(0, nil, nil, nil)); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if len(out) != 0 {
			t.Errorf("%s: reply %x", name, out)
		}
		if err := m.Done(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// gssServer is a loopback SMTP server for one GSSAPI sign-in.
func gssServer(t *testing.T, s *acceptor, result chan<- string) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	t.Cleanup(func() { l.Close(); <-finished })
	go func() {
		defer close(finished)
		nc, err := l.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		nc.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(nc)
		say := func(line string) { io.WriteString(nc, line+"\r\n") }
		read := func() string {
			line, _ := r.ReadString('\n')
			return strings.TrimRight(line, "\r\n")
		}
		decode := func(line string) []byte {
			b, err := base64.StdEncoding.DecodeString(line)
			if err != nil {
				t.Errorf("not base64: %q", line)
			}
			return b
		}
		challenge := func(b []byte) []byte {
			say("334 " + base64.StdEncoding.EncodeToString(b))
			return decode(read())
		}
		say("220 test")
		read()
		say("250-test")
		say("250 AUTH GSSAPI")
		initial, ok := strings.CutPrefix(read(), "AUTH GSSAPI")
		if !ok {
			return
		}
		var token []byte
		if initial == "" {
			token = challenge(nil)
		} else {
			token = decode(initial[1:])
		}
		if empty := challenge(s.accept(t, token)); len(empty) != 0 {
			t.Errorf("expected an empty response, got %x", empty)
		}
		// No security layer, and no size.
		choice := s.unwrap(t, challenge(s.wrap([]byte{1, 0, 0, 0}, false, 0, 0)))
		result <- s.client.String() + " " + string(choice)
		say("235 2.7.0 ok")
		for line := read(); line != ""; line = read() {
			if line == "QUIT" {
				say("221 bye")
				return
			}
			say("250 ok")
		}
	}()
	return l.Addr().String()
}

func TestSMTP(t *testing.T) {
	k := newKDC(t)
	k.add(t, "smtp/localhost@EXAMPLE.TEST", "", AES256SHA384)
	s := k.acceptor()
	s.subkey = true
	result := make(chan string, 1)
	_, port, _ := net.SplitHostPort(gssServer(t, s, result))
	c, err := smtp.Connect(ctx, "localhost:"+port, smtp.WithSecurity(smtp.NoTLS),
		smtp.WithCredentials(sasl.Credentials{GSS: k.client(t, "secret"), AuthzID: "bob"}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.Authenticated() {
		t.Error("not authenticated")
	}
	if got := <-result; got != "alice@EXAMPLE.TEST \x01\x00\x00\x00bob" {
		t.Errorf("server saw %q", got)
	}
	c.Quit(ctx)
}
