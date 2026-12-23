package pop3_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/sasl"
)

var ctx = context.Background()

// server is a loopback POP3 server for one session. It answers each command
// line with the next reply listed for it, else for its verb, else +OK.
type server struct {
	greeting string
	replies  map[string][]string
	tls      *tls.Config // STLS is answered and the handshake run
	log      []string    // command lines, read after wait
	done     chan struct{}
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
	greeting := s.greeting
	if greeting == "" {
		greeting = "+OK ready <1.2@example.test>"
	}
	io.WriteString(nc, greeting+"\r\n")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSuffix(line, "\r\n")
		s.log = append(s.log, line)
		verb, _, _ := strings.Cut(line, " ")
		key := line
		if _, ok := s.replies[key]; !ok {
			key = verb
		}
		reply := "+OK"
		if verb == "CAPA" {
			reply = "-ERR"
		}
		if q := s.replies[key]; len(q) > 0 {
			reply = q[0]
			if len(q) > 1 {
				s.replies[key] = q[1:]
			}
		}
		io.WriteString(nc, reply+"\r\n")
		if verb == "STLS" && s.tls != nil && strings.HasPrefix(reply, "+OK") {
			tc := tls.Server(nc, s.tls)
			if tc.Handshake() != nil {
				return
			}
			nc, r = tc, bufio.NewReader(tc)
		}
	}
}

// sent waits for the session to end and returns what the server was sent.
func (s *server) sent() string {
	<-s.done
	return strings.Join(s.log, "\n")
}

func capa(lines ...string) []string {
	return []string{"+OK\r\n" + strings.Join(append(lines, "."), "\r\n")}
}

func certificate(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mail.example.test"},
		DNSNames: []string{"mail.example.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
		&tls.Config{RootCAs: roots, ServerName: "mail.example.test"}
}

func connect(t *testing.T, s *server, opts ...pop3.Option) (*pop3.Client, error) {
	t.Helper()
	// The scripted server has no TLS unless a test asks for it.
	opts = append([]pop3.Option{pop3.WithSecurity(pop3.StartTLSIfOffered)}, opts...)
	c, err := pop3.Dial(ctx, s.start(t), opts...)
	if err == nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, err
}

var cred = sasl.Credentials{Username: "alice", Password: "hunter2"}

// By default a session is encrypted or does not happen, also without a
// password, and the error names the option that allows the other.
func TestEncryptionRequiredByDefault(t *testing.T) {
	s := &server{replies: map[string][]string{"CAPA": capa("USER")}}
	_, err := pop3.Dial(ctx, s.start(t))
	want := "pop3: server offers no encryption (use WithSecurity(pop3.StartTLSIfOffered) to allow that)"
	if !errors.Is(err, pop3.ErrTLSRequired) || err.Error() != want {
		t.Fatal(err)
	}
	if got := s.sent(); got != "CAPA" {
		t.Errorf("sent %q", got)
	}
}

func TestRequiredEncryption(t *testing.T) {
	serverTLS, clientTLS := certificate(t)
	_, otherTLS := certificate(t) // trusts another root
	for name, tc := range map[string]struct {
		capa, stls string
		trust      *tls.Config
		want       error
	}{
		"not offered":       {"USER", "+OK", clientTLS, pop3.ErrTLSRequired},
		"refused":           {"STLS", "-ERR no", clientTLS, pop3.ErrTLSRequired},
		"bad certificate":   {"STLS", "+OK", otherTLS, pop3.ErrTLS},
		"data before TLS":   {"STLS", "+OK\r\n+OK injected", clientTLS, pop3.ErrViolation},
		"unknown response":  {"STLS", "ready", clientTLS, pop3.ErrViolation},
		"continuation line": {"STLS", "+ go", clientTLS, pop3.ErrViolation},
	} {
		s := &server{tls: serverTLS, replies: map[string][]string{"CAPA": capa(tc.capa), "STLS": {tc.stls}}}
		_, err := connect(t, s, pop3.WithSecurity(pop3.StartTLS), pop3.WithTLSConfig(tc.trust), pop3.WithCredentials(cred),
			pop3.AllowInsecureAuth())
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if sent := s.sent(); strings.Contains(sent, "USER") || strings.Contains(sent, "AUTH") || strings.Contains(sent, "hunter2") {
			t.Errorf("%s: sent %q", name, sent)
		}
	}
}

func TestSTLS(t *testing.T) {
	serverTLS, clientTLS := certificate(t)
	s := &server{tls: serverTLS, replies: map[string][]string{
		"CAPA": {capa("STLS", "SASL PLAIN")[0], capa("USER")[0]}}}
	c, err := connect(t, s, pop3.WithTLSConfig(clientTLS), pop3.WithCredentials(cred))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Conn().Secure() || !c.Authenticated() || c.Capabilities().Has("STLS") {
		t.Error(c.Conn().Secure(), c.Authenticated(), c.Capabilities().Keywords())
	}
	if err := c.Quit(ctx); err != nil {
		t.Fatal(err)
	}
	// What CAPA announced in the clear is forgotten: no AUTH PLAIN.
	if got, want := s.sent(), "CAPA\nSTLS\nCAPA\nUSER alice\nPASS hunter2\nCAPA\nQUIT"; got != want {
		t.Errorf("sent %q", got)
	}
}

func TestNoSecretsInClear(t *testing.T) {
	s := &server{replies: map[string][]string{"CAPA": capa("SASL PLAIN", "USER")}}
	var trace bytes.Buffer
	c, err := connect(t, s, pop3.WithTrace(pop3.TextTrace(&trace, 0)))
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"Login":        c.Login(ctx, "alice", "hunter2"),
		"APOP":         c.APOP(ctx, "alice", "hunter2"),
		"Authenticate": c.Authenticate(ctx, sasl.Plain("", "alice", "hunter2")),
		"Conn.Login":   second(c.Conn().Login(ctx, "alice", "hunter2")),
		"Conn.APOP":    second(c.Conn().APOP(ctx, "alice", "hunter2")),
	} {
		if !errors.Is(err, pop3.ErrInsecureAuth) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := connect(t, &server{}, pop3.WithCredentials(cred)); !errors.Is(err, pop3.ErrInsecureAuth) || !errors.Is(err, pop3.ErrAuth) {
		t.Error(err)
	}
	c.Close()
	if got := s.sent(); got != "CAPA" {
		t.Errorf("sent %q", got)
	}
}

// Neither a mechanism nor USER and PASS signs a caller in as himself when he
// asked to act as someone else.
func TestAuthzIDNotDropped(t *testing.T) {
	for _, offered := range [][]string{capa("USER"), capa("USER", "SASL LOGIN CRAM-MD5 XOAUTH2")} {
		s := &server{replies: map[string][]string{"CAPA": offered}}
		_, err := connect(t, s, pop3.AllowInsecureAuth(),
			pop3.WithCredentials(sasl.Credentials{Username: "u", Password: "p", Token: "t", AuthzID: "other"}))
		if !errors.Is(err, pop3.ErrAuth) || !errors.Is(err, sasl.ErrNoMechanism) {
			t.Error(err)
		}
		if got := s.sent(); strings.Contains(got, "USER") || strings.Contains(got, "AUTH") {
			t.Error(got)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestSecretsNotTraced(t *testing.T) {
	var trace bytes.Buffer
	s := &server{}
	c, err := connect(t, s, pop3.AllowInsecureAuth(), pop3.WithTrace(pop3.TextTrace(&trace, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(c.Login(ctx, "alice", "hunter2"), c.APOP(ctx, "alice", "hunter2")); err != nil {
		t.Fatal(err)
	}
	if got := trace.String(); strings.Contains(got, "hunter2") || !strings.Contains(got, "C: APOP alice ****") {
		t.Error(got)
	}
}

func TestArgumentsCannotStartCommands(t *testing.T) {
	s := &server{}
	c, err := connect(t, s, pop3.AllowInsecureAuth())
	if err != nil {
		t.Fatal(err)
	}
	const bad = "x\r\nDELE 1"
	conn := c.Conn()
	_, lang := c.SetLanguage(ctx, bad)
	for name, err := range map[string]error{
		"login user":     c.Login(ctx, bad, "p"),
		"login password": c.Login(ctx, "u", bad),
		"apop user":      c.APOP(ctx, bad, "p"),
		"apop password":  c.APOP(ctx, "u", bad),
		"apop space":     c.APOP(ctx, "u v", "p"),
		"command verb":   second(conn.Command(ctx, bad, "")),
		"command args":   second(conn.Command(ctx, "LIST", "1\nDELE 1")),
		"send":           conn.Send(ctx, "NOOP", "\x00"),
		"multiline":      third(conn.Multiline(ctx, "RETR", bad)),
		"language":       lang,
		"number":         c.Delete(ctx, 1, 0),
	} {
		if !errors.Is(err, pop3.ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := c.Authenticate(ctx, sasl.CRAMMD5(bad, "p")); !errors.Is(err, sasl.ErrCredentials) {
		t.Error(err)
	}
	c.Close()
	if got := s.sent(); got != "CAPA" {
		t.Errorf("sent %q", got)
	}
}

func third[A, B any](_ A, _ B, err error) error { return err }

// A line holding a period ends a body only after CR LF, so that the content of
// a message cannot pass for the replies that follow it.
func TestBodyEndsOnlyAtCRLF(t *testing.T) {
	s := &server{replies: map[string][]string{"RETR": {"+OK\r\n..a\r\nb\n.\r\n-ERR forged\r\n\n.\n...c\r\n."}}}
	c, err := connect(t, s)
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	n, err := c.Retrieve(ctx, 1, &got)
	if want := ".a\r\nb\n.\r\n-ERR forged\r\n\n.\n...c\r\n"; err != nil || got.String() != want || n != int64(len(want)) {
		t.Errorf("%d %q %v", n, got.String(), err)
	}
	if err := c.Noop(ctx); err != nil {
		t.Error(err)
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, io.ErrShortWrite }

func TestSessionSurvives(t *testing.T) {
	s := &server{replies: map[string][]string{
		"CAPA":   capa("PIPELINING"),
		"RETR":   {"+OK\r\nSubject: m\r\n\r\nbody\r\n."},
		"RETR 2": {"-ERR [SYS/TEMP] later"},
		"DELE 2": {"-ERR gone"},
	}}
	c, err := connect(t, s, pop3.WithPipelineWindow(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Retrieve(ctx, 1, failing{}); !errors.Is(err, io.ErrShortWrite) {
		t.Error(err)
	}
	body, err := c.Open(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Noop(ctx); !errors.Is(err, pop3.ErrArgument) {
		t.Error("with a body unread:", err)
	}
	body.Close()
	var messages, refused int
	for m, err := range c.Messages(ctx, []int{1, 2, 3, 4, 5}) {
		if err := c.Noop(ctx); !errors.Is(err, pop3.ErrArgument) {
			t.Error("inside the loop:", err)
		}
		var r *pop3.ResponseError
		switch {
		case errors.As(err, &r) && r.Response.Code == "SYS/TEMP":
			refused++
		case err != nil || subject(m) != "m":
			t.Fatal(err)
		default:
			messages++
		}
		if messages == 2 {
			break // with requests still in flight
		}
	}
	if messages != 2 || refused != 1 {
		t.Error(messages, refused)
	}
	if err := c.Delete(ctx, 1, 2, 3, 4, 5); !errors.Is(err, pop3.ErrCommand) {
		t.Error(err)
	}
	if err := c.Noop(ctx); err != nil {
		t.Error(err)
	}
}

func TestQuitUnanswered(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		r := bufio.NewReader(b)
		io.WriteString(b, "+OK\r\n")
		r.ReadString('\n')
		io.WriteString(b, "-ERR\r\n")
		r.ReadString('\n')
		b.Close()
	}()
	c, err := pop3.NewClient(ctx, a, "", pop3.WithSecurity(pop3.NoTLS))
	if err != nil {
		t.Fatal(err)
	}
	// The deletions may not have happened, so this is no success.
	if err := c.Quit(ctx); !errors.Is(err, pop3.ErrClosed) {
		t.Error(err)
	}
}

func TestLimits(t *testing.T) {
	long := strings.Repeat("x", 100)
	for name, tc := range map[string]struct {
		limits pop3.Limits
		reply  string
		call   func(*pop3.Client) error
	}{
		"status line": {pop3.Limits{MaxLine: 50}, "+OK " + long, func(c *pop3.Client) error { return c.Noop(ctx) }},
		"body line": {pop3.Limits{MaxLine: 50}, "+OK\r\n" + long + "\r\n.",
			func(c *pop3.Client) error { return second(c.Retrieve(ctx, 1, io.Discard)) }},
		"message": {pop3.Limits{MaxResponse: 50}, "+OK\r\n" + long + "\r\n.",
			func(c *pop3.Client) error { return second(c.Message(ctx, 1)) }},
		"listing size": {pop3.Limits{MaxResponse: 50}, "+OK\r\n" + strings.Repeat("1 100000000\r\n", 10) + ".",
			func(c *pop3.Client) error { return second(c.List(ctx)) }},
		"entries": {pop3.Limits{MaxEntries: 5}, "+OK\r\n" + strings.Repeat("1 a\r\n", 10) + ".",
			func(c *pop3.Client) error { return second(c.UIDL(ctx)) }},
		"reply lines": {pop3.Limits{MaxReplyLines: 5}, "+OK\r\n" + strings.Repeat("en x\r\n", 10) + ".",
			func(c *pop3.Client) error { return second(c.Languages(ctx)) }},
	} {
		s := &server{replies: map[string][]string{"CAPA": {"-ERR"}, "NOOP": {tc.reply}, "RETR": {tc.reply},
			"LIST": {tc.reply}, "UIDL": {tc.reply}, "LANG": {tc.reply}}}
		c, err := connect(t, s, pop3.WithLimits(tc.limits))
		if err != nil {
			t.Fatal(name, err)
		}
		if err := tc.call(c); !errors.Is(err, item.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUTF8AndLanguages(t *testing.T) {
	s := &server{replies: map[string][]string{
		"CAPA":    capa("UTF8 USER", "LANG", "STLS"),
		"LANG":    {"+OK\r\nen English\r\nfr Fran\u00e7ais\r\n."},
		"LANG fr": {"+OK fr D'accord"},
	}}
	c, err := connect(t, s, pop3.WithUTF8(), pop3.WithSecurity(pop3.NoTLS))
	if err != nil {
		t.Fatal(err)
	}
	languages, err := c.Languages(ctx)
	if err != nil || len(languages) != 2 || languages[1] != (pop3.Language{Tag: "fr", Description: "Fran\u00e7ais"}) {
		t.Error(languages, err)
	}
	if tag, err := c.SetLanguage(ctx, "fr"); tag != "fr" || err != nil {
		t.Error(tag, err)
	}
	// RFC 6856 section 2.1.
	if _, err := c.Conn().StartTLS(ctx); !errors.Is(err, pop3.ErrArgument) {
		t.Error(err)
	}
	c.Close()
	if got, want := s.sent(), "CAPA\nUTF8\nLANG\nLANG fr"; got != want {
		t.Errorf("sent %q", got)
	}
}

func TestAPOPTimestamp(t *testing.T) {
	for greeting, want := range map[string]string{
		"+OK ready <1.2@host>": "<1.2@host>",
		"+OK ready":            "",
		"+OK <no-at-sign>":     "",
		"+OK <a b@host>":       "",
		"+OK <\x80@host>":      "",
	} {
		a, b := net.Pipe()
		go func() { io.WriteString(b, greeting+"\r\n"); b.Close() }()
		c := pop3.NewConn(a, "")
		if _, err := c.Greeting(ctx); err != nil || c.APOPTimestamp() != want {
			t.Errorf("%q: %q %v", greeting, c.APOPTimestamp(), err)
		}
		c.Close()
	}
}

// FuzzResponse feeds a server's bytes to every reader of responses.
func FuzzResponse(f *testing.F) {
	f.Add([]byte("+OK ready <1@x>\r\n+OK\r\nSASL PLAIN\r\n.\r\n+OK 2 3\r\n+OK\r\n1 2\r\n.\r\n+OK\r\n1 a\r\n.\r\n+OK\r\n..\r\n.\r\n"))
	f.Add([]byte("-ERR [IN-USE] no\n+ abc\r\nwhat\r\n+OK\r\nbare\n.\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, b := net.Pipe()
		go func() {
			go io.Copy(io.Discard, b)
			b.Write(data)
			b.Close()
		}()
		c := pop3.NewConn(a, "", pop3.WithLimits(pop3.Limits{MaxLine: 200, MaxResponse: 2000, MaxReplyLines: 20, MaxEntries: 20}))
		defer c.Close()
		c.Greeting(ctx)
		for c.Err() == nil {
			if caps, err := c.Capa(ctx); err == nil {
				caps.Keywords()
				caps.Mechanisms()
			}
			c.Stat(ctx)
			c.List(ctx)
			c.UIDL(ctx)
			c.Languages(ctx)
			if _, body, err := c.Multiline(ctx, "RETR", "1"); err == nil && body != nil {
				n, err := io.Copy(io.Discard, body)
				if err == nil && (!body.Complete() || n != body.BytesRead() || n > int64(len(data))) {
					t.Fatal(n, body.BytesRead(), body.Complete())
				}
			}
		}
	})
}

func subject(m *eml.Message) string {
	s, _ := m.Subject()
	return s
}
