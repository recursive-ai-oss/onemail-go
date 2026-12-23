package smtp_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"recursiveai.org/go/onemail/dkim"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/sasl"
	"recursiveai.org/go/onemail/smtp"
)

var ctx = context.Background()

// server is a loopback SMTP server for one session. It records what it was
// sent and answers each command by its verb.
type server struct {
	ext     []string          // EHLO lines after the first
	replies map[string]string // by verb or by whole line, instead of the usual reply
	log     bytes.Buffer      // command lines
	data    bytes.Buffer      // content, as received
	done    chan struct{}
}

func (s *server) start(t testing.TB) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.done = make(chan struct{})
	t.Cleanup(func() { l.Close(); <-s.done })
	go func() {
		defer close(s.done)
		nc, err := l.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		nc.SetDeadline(time.Now().Add(10 * time.Second))
		s.serve(nc)
	}()
	return l.Addr().String()
}

func (s *server) serve(nc net.Conn) {
	r := bufio.NewReader(nc)
	say := func(text string) { io.WriteString(nc, text+"\r\n") }
	say("220 test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSuffix(line, "\r\n")
		s.log.WriteString(line + "\n")
		verb, rest, _ := strings.Cut(line, " ")
		reply, ok := s.replies[line]
		if !ok {
			reply, ok = s.replies[verb]
		}
		switch {
		case verb == "BDAT":
			size, _, _ := strings.Cut(rest, " ")
			n, _ := strconv.Atoi(size)
			if _, err := io.CopyN(&s.data, r, int64(n)); err != nil {
				return
			}
			if !ok {
				reply = "250 ok"
			}
		case ok:
		case verb == "EHLO":
			lines := append([]string{"test"}, s.ext...)
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				reply += "250" + sep + l + "\r\n"
			}
			reply = strings.TrimSuffix(reply, "\r\n")
		case verb == "DATA":
			say("354 go")
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				s.data.WriteString(l)
				if l == ".\r\n" {
					break
				}
			}
			reply = "250 2.0.0 queued"
		case verb == "QUIT":
			say("221 bye")
			return
		default:
			reply = "250 ok"
		}
		say(reply)
	}
}

func connect(t *testing.T, s *server, opts ...smtp.Option) *smtp.Client {
	t.Helper()
	c, err := smtp.Dial(ctx, s.start(t), append([]smtp.Option{smtp.WithSecurity(smtp.NoTLS)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func send(t *testing.T, c *smtp.Client, m *smtp.Message, opts ...smtp.SendOption) *smtp.Result {
	t.Helper()
	res, err := c.Send(ctx, m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	c.Quit(ctx)
	return res
}

const message = "From: a@example.test\r\nTo: b@example.test\r\nBcc: c@example.test\r\nSubject: x\r\n\r\nHi.\r\n.dot\r\n"

func parse(t testing.TB, data string) *eml.Message {
	t.Helper()
	m, err := eml.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBccNeverSent(t *testing.T) {
	want := "From: a@example.test\r\nTo: b@example.test\r\nSubject: x\r\n\r\nHi.\r\n..dot\r\n.\r\n"
	hidden := strings.Replace(message, "Bcc:", "bCC :\r\n\t", 1) + ""
	for name, m := range map[string]*smtp.Message{
		"tree":   smtp.FromMessage(parse(t, message)),
		"bytes":  smtp.FromBytes([]byte(hidden)),
		"reader": smtp.FromReader(iotest.OneByteReader(strings.NewReader(message)), -1),
	} {
		s := &server{}
		res := send(t, connect(t, s), m)
		if got := strings.Join(res.Accepted(), " "); got != "b@example.test c@example.test" || !res.Complete() {
			t.Errorf("%s: %q", name, got)
		}
		if s.data.String() != want {
			t.Errorf("%s: %q", name, s.data.String())
		}
	}
	// A field behind a bare CR, which goes out as CRLF, is found too.
	s := &server{}
	send(t, connect(t, s), smtp.FromBytes([]byte("From: a@example.test\rTo: b@example.test\rbcc: c@example.test\r\rHi.")))
	if got := s.data.String(); got != "From: a@example.test\r\nTo: b@example.test\r\n\r\nHi.\r\n.\r\n" {
		t.Errorf("%q", got)
	}
}

func TestLineEndings(t *testing.T) {
	const in = "From: a@example.test\r\nTo: b@example.test\r\n\r\nx\n.\nMAIL\ry\r"
	for _, chunked := range []bool{false, true} {
		for _, normalize := range []bool{true, false} {
			s := &server{}
			var opts []smtp.Option
			if chunked {
				s.ext = []string{"CHUNKING"}
				opts = append(opts, smtp.WithChunkSize(7))
			}
			if !normalize {
				opts = append(opts, smtp.WithoutLineEndingNormalization())
			}
			send(t, connect(t, s, opts...), smtp.FromBytes([]byte(in)))
			want := in
			if normalize {
				want = string(smtp.Normalize([]byte(in)))
			}
			if !chunked {
				if normalize {
					want = strings.Replace(want, "\r\n.\r\n", "\r\n..\r\n", 1) + ".\r\n"
				} else {
					want += "\r\n.\r\n" // a bare LF starts no line, so no period is doubled
				}
			}
			if got := s.data.String(); got != want {
				t.Errorf("chunked %v, normalize %v: %q, want %q", chunked, normalize, got, want)
			}
		}
	}
	if got := string(smtp.Normalize([]byte("a\nb\rc\r\n\n\r"))); got != "a\r\nb\r\nc\r\n\r\n\r\n" {
		t.Errorf("%q", got)
	}
}

func TestRequiredTLS(t *testing.T) {
	for name, c := range map[string]struct {
		ext     []string
		replies map[string]string
	}{
		"not offered": {},
		"refused":     {[]string{"STARTTLS"}, map[string]string{"STARTTLS": "454 no"}},
		"injected":    {[]string{"STARTTLS"}, map[string]string{"STARTTLS": "220 go\r\n250 injected"}},
		"no tls":      {[]string{"STARTTLS"}, map[string]string{"STARTTLS": "220 go"}},
	} {
		s := &server{ext: append(c.ext, "AUTH PLAIN"), replies: c.replies}
		_, err := smtp.Dial(ctx, s.start(t), smtp.WithReadTimeout(time.Second), smtp.WithConnectTimeout(time.Second),
			smtp.WithCredentials(sasl.Credentials{Username: "u", Password: "secret"}))
		if err == nil {
			t.Fatalf("%s: connected", name)
		}
		<-s.done
		if strings.Contains(s.log.String(), "AUTH") {
			t.Errorf("%s: %s", name, s.log.String())
		}
		if name == "not offered" && err.Error() != "smtp: server offers no encryption (use WithSecurity(smtp.StartTLSIfOffered) to allow that)" {
			t.Error(err)
		}
		if name == "injected" && !errors.Is(err, smtp.ErrViolation) || name == "not offered" && !errors.Is(err, smtp.ErrTLSRequired) ||
			name == "refused" && !errors.Is(err, smtp.ErrTLSRequired) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNoCleartextCredentials(t *testing.T) {
	s := &server{ext: []string{"AUTH PLAIN LOGIN"}}
	addr := s.start(t)
	_, err := smtp.Dial(ctx, addr, smtp.WithSecurity(smtp.NoTLS), smtp.WithCredentials(sasl.Credentials{Username: "u", Password: "p"}))
	if !errors.Is(err, smtp.ErrAuth) || !errors.Is(err, sasl.ErrNoMechanism) {
		t.Fatal(err)
	}
	s = &server{ext: []string{"AUTH PLAIN"}}
	_, err = smtp.Dial(ctx, s.start(t), smtp.WithSecurity(smtp.NoTLS), smtp.WithMechanisms(sasl.Plain("", "u", "p")))
	if !errors.Is(err, smtp.ErrInsecureAuth) {
		t.Fatal(err)
	}
	<-s.done
	if strings.Contains(s.log.String(), "AUTH") {
		t.Fatal(s.log.String())
	}
}

func TestAuthzIDNotDropped(t *testing.T) {
	s := &server{ext: []string{"AUTH LOGIN CRAM-MD5 XOAUTH2"}}
	_, err := smtp.Dial(ctx, s.start(t), smtp.WithSecurity(smtp.NoTLS), smtp.AllowInsecureAuth(),
		smtp.WithCredentials(sasl.Credentials{Username: "u", Password: "p", Token: "t", AuthzID: "other"}))
	if !errors.Is(err, smtp.ErrAuth) || !errors.Is(err, sasl.ErrNoMechanism) {
		t.Fatal(err)
	}
	<-s.done
	if strings.Contains(s.log.String(), "AUTH") {
		t.Fatal(s.log.String())
	}
}

func TestInjectionRefused(t *testing.T) {
	s := &server{ext: []string{"DSN"}}
	c := connect(t, s)
	for _, o := range []smtp.SendOption{
		smtp.WithSender("a@example.test>\r\nDATA"), smtp.WithRecipients("b@example.test\nDATA"),
		smtp.WithRecipients("b@example.test> NOTIFY=NEVER"), smtp.WithRecipients("a\x00b"),
		smtp.WithDSN(smtp.DSN{EnvelopeID: "a\r\nb"}), smtp.WithDSN(smtp.DSN{Return: "FULL\r\n"}), smtp.WithDSN(smtp.DSN{Notify: []string{"NEVER\r\n"}}),
	} {
		if _, err := c.Send(ctx, smtp.FromBytes([]byte(message)), o); !errors.Is(err, smtp.ErrArgument) {
			t.Error(err)
		}
	}
	if _, err := c.Conn().Command(ctx, "VRFY", "x\r\nDATA"); !errors.Is(err, smtp.ErrArgument) {
		t.Error(err)
	}
	if err := c.Quit(ctx); err != nil {
		t.Fatal(err)
	}
	<-s.done
	if got := s.log.String(); got != "EHLO localhost\nQUIT\n" {
		t.Errorf("%q", got)
	}
}

func TestNoRecipientsMeansNone(t *testing.T) {
	c := connect(t, &server{})
	if _, err := c.Send(ctx, smtp.FromBytes([]byte(message)), smtp.WithRecipients()); !errors.Is(err, smtp.ErrArgument) {
		t.Error(err)
	}
	c.Quit(ctx)
}

// A signature made over the normalised message holds for what arrives.
func TestSignatureSurvives(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := dkim.NewSigner("example.test", "s", key)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := signer.Sign(smtp.Normalize([]byte("From: a@example.test\nTo: b@example.test\nSubject: x\n\n.one\ntwo\r")))
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}
	send(t, connect(t, s), smtp.FromBytes(signed))
	<-s.done
	received := strings.TrimSuffix(strings.ReplaceAll(s.data.String(), "\r\n..", "\r\n."), ".\r\n")
	record := signer.KeyRecord().String()
	table := dkim.NewTable()
	table.Add("s._domainkey.example.test", record)
	results, err := dkim.Verify(ctx, []byte(received), dkim.WithResolver(table))
	if err != nil || len(results) != 1 || results[0].Status != dkim.StatusPass {
		t.Fatalf("%+v, %v", results, err)
	}
}

func TestDowngrade(t *testing.T) {
	const m = "From: a@example.test\r\nTo: b@example.test\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\nCaf\u00e9\r\n"
	s := &server{}
	res := send(t, connect(t, s), smtp.FromBytes([]byte(m)))
	if !res.Downgraded || !strings.Contains(s.data.String(), "quoted-printable\r\n") || !strings.Contains(s.data.String(), "Caf=C3=A9") {
		t.Errorf("%v %q", res.Downgraded, s.data.String())
	}
	for _, c := range []struct {
		m    *smtp.Message
		opts []smtp.SendOption
	}{
		{smtp.FromBytes([]byte(m)), []smtp.SendOption{smtp.WithoutDowngrade()}},
		{smtp.FromBytes([]byte("DKIM-Signature: v=1\r\n" + m)), nil},
		{smtp.FromMessage(parse(t, strings.Replace(m, "text/plain; charset=utf-8", "message/rfc822", 1))), nil},
	} {
		s := &server{}
		if _, err := connect(t, s).Send(ctx, c.m, c.opts...); !errors.Is(err, smtp.ErrDowngradeRefused) {
			t.Error(err)
		}
	}
	// From a reader the content is only seen while it is sent.
	s = &server{}
	c := connect(t, s)
	if _, err := c.Send(ctx, smtp.FromReader(strings.NewReader(m), -1)); !errors.Is(err, smtp.ErrDowngradeRefused) || c.Err() == nil {
		t.Error(err)
	}
	<-s.done
	if strings.Contains(s.data.String(), "Caf") {
		t.Errorf("%q", s.data.String())
	}
	// Re-encoding keeps every byte of a binary part.
	const bin = "From: a@example.test\r\nTo: b@example.test\r\nContent-Transfer-Encoding: binary\r\n\r\n\x00\n\r.\r\n"
	s = &server{}
	send(t, connect(t, s), smtp.FromBytes([]byte(bin)))
	if !strings.Contains(s.data.String(), "AAoNLg0K\r\n") {
		t.Errorf("%q", s.data.String())
	}
	// Binary content goes unaltered with BINARYMIME.
	s = &server{ext: []string{"CHUNKING", "BINARYMIME"}}
	send(t, connect(t, s), smtp.FromBytes([]byte(bin)))
	if s.data.String() != bin {
		t.Errorf("%q", s.data.String())
	}
}

func TestRejections(t *testing.T) {
	for _, ext := range [][]string{nil, {"PIPELINING"}} {
		s := &server{ext: ext, replies: map[string]string{"RCPT TO:<b@example.test>": "550 5.1.1 no"}}
		res := send(t, connect(t, s), smtp.FromBytes([]byte(message)), smtp.WithRequireAllRecipients())
		if res.Delivered() || res.Data != nil || res.Recipients[0].Reply.Enhanced != "5.1.1" || !errors.Is(res.Err(), smtp.ErrNotDelivered) {
			t.Errorf("%+v", res)
		}
		<-s.done
		if s.data.Len() != 0 || !strings.Contains(s.log.String(), "RSET") {
			t.Errorf("%q %q", s.log.String(), s.data.String())
		}
	}
	s := &server{ext: []string{"SIZE 10"}}
	var size *smtp.SizeError
	if _, err := connect(t, s).Send(ctx, smtp.FromBytes([]byte(message))); !errors.As(err, &size) || size.Limit != 10 {
		t.Error(err)
	}
}

func TestReplyLimits(t *testing.T) {
	for _, greeting := range []string{strings.Repeat("220-a\r\n", 20), "220 " + strings.Repeat("a", 500) + "\r\n"} {
		a, b := net.Pipe()
		go func() { io.WriteString(b, greeting); b.Close() }()
		c := smtp.NewConn(a, "", smtp.WithLimits(smtp.Limits{MaxReplyLines: 5, MaxLine: 100}))
		if _, err := c.ReadReply(ctx); !errors.Is(err, item.ErrLimit) {
			t.Error(err)
		}
		c.Close()
	}
}

// FuzzReply feeds a server's bytes to the reply and capability parsers.
func FuzzReply(f *testing.F) {
	f.Add([]byte("250-mail.example.test\r\n250-SIZE 10\r\n250-AUTH=LOGIN PLAIN\r\n250 8BITMIME\r\n"))
	f.Add([]byte("250-a\nnonsense\r\n251 2.1.0 b\r\n421\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, b := net.Pipe()
		go func() {
			go io.Copy(io.Discard, b)
			b.Write(data)
			b.Close()
		}()
		c := smtp.NewConn(a, "", smtp.WithLimits(smtp.Limits{MaxLine: 200, MaxResponse: 2000, MaxReplyLines: 20}))
		defer c.Close()
		for c.Err() == nil {
			if _, err := c.Ehlo(ctx, "x"); err != nil && !errors.Is(err, smtp.ErrCommand) {
				break
			}
			caps := c.Capabilities()
			for _, k := range caps.Keywords() {
				caps.Params(k)
			}
			caps.MaxSize()
		}
	})
}

// A server's list of mechanisms is read in time proportional to its length.
func TestManyMechanisms(t *testing.T) {
	var line strings.Builder
	line.WriteString("250 AUTH")
	for i := range 120000 {
		line.WriteString(" X" + strconv.Itoa(i))
	}
	a, b := net.Pipe()
	go func() {
		go io.Copy(io.Discard, b)
		io.WriteString(b, "250-test\r\n"+line.String()+"\r\n")
	}()
	c := smtp.NewConn(a, "")
	defer c.Close()
	start := time.Now()
	if _, err := c.Ehlo(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if n, took := len(c.Capabilities().Mechanisms()), time.Since(start); n != 120000 || took > 5*time.Second {
		t.Error(n, took)
	}
}

func TestConnReportsTimeouts(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := smtp.NewConn(a, "mail.example.com")
	if c.ReadTimeout() != smtp.DefaultReadTimeout || c.WriteTimeout() != smtp.DefaultWriteTimeout {
		t.Error("defaults:", c.ReadTimeout(), c.WriteTimeout())
	}
	c = smtp.NewConn(a, "mail.example.com", smtp.WithReadTimeout(-1), smtp.WithWriteTimeout(time.Second))
	if c.ReadTimeout() != 0 || c.WriteTimeout() != time.Second {
		t.Error("set:", c.ReadTimeout(), c.WriteTimeout())
	}
}
