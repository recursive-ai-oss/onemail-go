package bench_test

// Each protocol row talks to a small server on the loopback interface that
// gives every client the same answers, and records what it was sent.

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
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	imap1 "github.com/emersion/go-imap"
	client1 "github.com/emersion/go-imap/client"
	imap2 "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	gosmtp "github.com/emersion/go-smtp"
	gopop3 "github.com/knadh/go-pop3"
	gomail "github.com/wneessen/go-mail"
	"recursiveai.org/go/onemail"
	"recursiveai.org/go/onemail/imap"
	"recursiveai.org/go/onemail/pop3"
	"recursiveai.org/go/onemail/smtp"
)

// serve accepts connections for as long as the process runs.
func serve(tlsConfig *tls.Config, session func(r *bufio.Reader, w *bufio.Writer)) (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	if tlsConfig != nil {
		l = tls.NewListener(l, tlsConfig)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				session(bufio.NewReader(c), bufio.NewWriter(c))
			}()
		}
	}()
	return l.Addr().String(), nil
}

func say(w *bufio.Writer, s string) {
	w.WriteString(s)
	w.Flush()
}

func certificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"localhost"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

// --- IMAP

func imapServer(messages [][]byte, tlsConfig *tls.Config) (string, error) {
	var all bytes.Buffer
	for i, m := range messages {
		fmt.Fprintf(&all, "* %d FETCH (UID %d FLAGS (\\Seen) BODY[] {%d}\r\n", i+1, i+1, len(m))
		all.Write(m)
		all.WriteString(")\r\n")
	}
	fetch := all.Bytes()
	const caps = "IMAP4rev1"
	return serve(tlsConfig, func(r *bufio.Reader, w *bufio.Writer) {
		say(w, "* OK [CAPABILITY "+caps+"] ready\r\n")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			// A literal in a command is sent after a continuation.
			for strings.HasSuffix(line, "}\r\n") {
				open := strings.LastIndexByte(line, '{')
				size := strings.TrimSuffix(line[open+1:], "}\r\n")
				n, err := strconv.Atoi(strings.TrimSuffix(size, "+"))
				if err != nil {
					return
				}
				if !strings.HasSuffix(size, "+") {
					say(w, "+ go\r\n")
				}
				lit := make([]byte, n)
				if _, err := io.ReadFull(r, lit); err != nil {
					return
				}
				rest, err := r.ReadString('\n')
				if err != nil {
					return
				}
				line = line[:open] + string(lit) + rest
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				return
			}
			tag, cmd := f[0], strings.ToUpper(f[1])
			if cmd == "UID" && len(f) > 2 {
				cmd = strings.ToUpper(f[2])
			}
			switch cmd {
			case "CAPABILITY":
				say(w, "* CAPABILITY "+caps+"\r\n"+tag+" OK done\r\n")
			case "SELECT":
				n := strconv.Itoa(len(messages))
				say(w, "* "+n+" EXISTS\r\n* 0 RECENT\r\n* FLAGS (\\Seen)\r\n* OK [UIDVALIDITY 1] ok\r\n* OK [UIDNEXT "+
					strconv.Itoa(len(messages)+1)+"] ok\r\n"+tag+" OK [READ-WRITE] done\r\n")
			case "FETCH":
				w.Write(fetch)
				say(w, tag+" OK done\r\n")
			case "LOGOUT":
				say(w, "* BYE bye\r\n"+tag+" OK done\r\n")
				return
			default:
				say(w, tag+" OK done\r\n")
			}
		}
	})
}

// held collects message content: bytes when checking, sizes when timing.
type held struct {
	keep     bool
	messages [][]byte
	n        int
}

func (h *held) take(r io.Reader) error {
	h.n++
	if h.keep {
		b, err := io.ReadAll(r)
		h.messages = append(h.messages, b)
		return err
	}
	_, err := io.Copy(io.Discard, r)
	return err
}

func (h *held) add(b []byte) {
	h.n++
	if h.keep {
		h.messages = append(h.messages, b)
	}
}

func imapOurs(addr string, tlsConfig *tls.Config, h *held) error {
	ctx := context.Background()
	opts := []imap.Option{imap.AllowInsecureAuth(), imap.WithSecurity(imap.NoTLS)}
	if tlsConfig != nil {
		opts = []imap.Option{imap.WithSecurity(imap.TLS), imap.WithTLSConfig(tlsConfig)}
	}
	c, err := imap.Dial(ctx, addr, opts...)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(ctx, "user", "secret"); err != nil {
		return err
	}
	if _, err := c.Select(ctx, "INBOX"); err != nil {
		return err
	}
	for m, err := range c.Fetch(ctx, imap.SeqAll(), imap.FetchFlags(), imap.FetchUID(), imap.FetchSource()) {
		if err != nil {
			return err
		}
		b, ok := m.Source()
		if !ok {
			return errors.New("no source")
		}
		h.add(b)
	}
	return c.Logout(ctx)
}

func imapGo2(addr string, tlsConfig *tls.Config, h *held) error {
	var c *imapclient.Client
	var err error
	if tlsConfig != nil {
		c, err = imapclient.DialTLS(addr, &imapclient.Options{TLSConfig: tlsConfig})
	} else {
		c, err = imapclient.DialInsecure(addr, nil)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login("user", "secret").Wait(); err != nil {
		return err
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		return err
	}
	var set imap2.SeqSet
	set.AddRange(1, 0)
	cmd := c.Fetch(set, &imap2.FetchOptions{Flags: true, UID: true, BodySection: []*imap2.FetchItemBodySection{{}}})
	for {
		msg := cmd.Next()
		if msg == nil {
			break
		}
		// The streaming interface: the body is not held by the library.
		for {
			item := msg.Next()
			if item == nil {
				break
			}
			if body, ok := item.(imapclient.FetchItemDataBodySection); ok {
				if err := h.take(body.Literal); err != nil {
					return err
				}
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return err
	}
	return c.Logout().Wait()
}

// imapGo2Held keeps each body in memory, as the other two clients here do.
func imapGo2Held(addr string, tlsConfig *tls.Config, h *held) error {
	var c *imapclient.Client
	var err error
	if tlsConfig != nil {
		c, err = imapclient.DialTLS(addr, &imapclient.Options{TLSConfig: tlsConfig})
	} else {
		c, err = imapclient.DialInsecure(addr, nil)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login("user", "secret").Wait(); err != nil {
		return err
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		return err
	}
	var set imap2.SeqSet
	set.AddRange(1, 0)
	cmd := c.Fetch(set, &imap2.FetchOptions{Flags: true, UID: true, BodySection: []*imap2.FetchItemBodySection{{}}})
	for {
		msg := cmd.Next()
		if msg == nil {
			break
		}
		// The streaming interface: the body is not held by the library.
		for {
			item := msg.Next()
			if item == nil {
				break
			}
			if body, ok := item.(imapclient.FetchItemDataBodySection); ok {
				data := make([]byte, body.Literal.Size())
				if _, err := io.ReadFull(body.Literal, data); err != nil {
					return err
				}
				h.add(data)
			}
		}
	}
	if err := cmd.Close(); err != nil {
		return err
	}
	return c.Logout().Wait()
}

func imapGo1(addr string, tlsConfig *tls.Config, h *held) error {
	var c *client1.Client
	var err error
	if tlsConfig != nil {
		c, err = client1.DialTLS(addr, tlsConfig)
	} else {
		c, err = client1.Dial(addr)
	}
	if err != nil {
		return err
	}
	defer c.Terminate()
	if err := c.Login("user", "secret"); err != nil {
		return err
	}
	if _, err := c.Select("INBOX", false); err != nil {
		return err
	}
	set := new(imap1.SeqSet)
	set.AddRange(1, 0)
	section := &imap1.BodySectionName{Peek: true}
	messages, done := make(chan *imap1.Message, 16), make(chan error, 1)
	go func() {
		done <- c.Fetch(set, []imap1.FetchItem{imap1.FetchFlags, imap1.FetchUid, section.FetchItem()}, messages)
	}()
	for m := range messages {
		body := m.GetBody(section)
		if body == nil {
			return errors.New("no body")
		}
		if err := h.take(body); err != nil {
			return err
		}
	}
	if err := <-done; err != nil {
		return err
	}
	return c.Logout()
}

// session makes a contender that runs a whole protocol session and checks the
// messages it came away with.
func session(name string, want [][]byte, run func(*held) error) contender {
	return contender{
		name: name,
		check: func() error {
			h := &held{keep: true}
			if err := run(h); err != nil {
				return err
			}
			return same(h.messages, want)
		},
		run: func() error {
			h := &held{}
			if err := run(h); err != nil {
				return err
			}
			if h.n != len(want) {
				return fmt.Errorf("%d messages", h.n)
			}
			return nil
		},
	}
}

func mailboxMessages(n int) (list [][]byte, size int64) {
	for _, s := range corpusSpecs(n) {
		m := render(s)
		list = append(list, m)
		size += int64(len(m))
	}
	return list, size
}

func init() {
	register("IMAPFetch", func() ([]row, error) {
		want, size := mailboxMessages(100)
		cert, err := certificate()
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return nil, err
		}
		roots.AddCert(leaf)
		var rows []row
		for _, v := range []struct {
			name           string
			server, client *tls.Config
		}{
			{"plain", nil, nil},
			{"tls", &tls.Config{Certificates: []tls.Certificate{cert}}, &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}},
		} {
			addr, err := imapServer(want, v.server)
			if err != nil {
				return nil, err
			}
			r := row{name: v.name, bytes: size}
			for _, l := range []struct {
				name string
				run  func(string, *tls.Config, *held) error
			}{{ours, imapOurs}, {"go-imap-v2", imapGo2Held}, {"go-imap-v2-discard", imapGo2}, {"go-imap-v1", imapGo1}} {
				r.contenders = append(r.contenders, session(l.name, want, func(h *held) error { return l.run(addr, v.client, h) }))
			}
			rows = append(rows, r)
		}
		return rows, nil
	})
}

// --- POP3

func pop3Server(messages [][]byte) (string, error) {
	answers := make([][]byte, len(messages))
	var total int
	for i, m := range messages {
		var b bytes.Buffer
		fmt.Fprintf(&b, "+OK %d octets\r\n", len(m))
		for line := range bytes.Lines(m) {
			if line[0] == '.' {
				b.WriteByte('.')
			}
			b.Write(line)
		}
		b.WriteString(".\r\n")
		answers[i] = b.Bytes()
		total += len(m)
	}
	return serve(nil, func(r *bufio.Reader, w *bufio.Writer) {
		say(w, "+OK ready\r\n")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd, arg, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
			switch strings.ToUpper(cmd) {
			case "CAPA":
				say(w, "+OK\r\nUSER\r\nPIPELINING\r\nUIDL\r\n.\r\n")
			case "STAT":
				say(w, fmt.Sprintf("+OK %d %d\r\n", len(messages), total))
			case "RETR":
				n, err := strconv.Atoi(arg)
				if err != nil || n < 1 || n > len(answers) {
					say(w, "-ERR no such message\r\n")
					continue
				}
				w.Write(answers[n-1])
				w.Flush()
			case "QUIT":
				say(w, "+OK bye\r\n")
				return
			case "USER", "PASS", "NOOP":
				say(w, "+OK\r\n")
			default:
				say(w, "-ERR unknown\r\n")
			}
		}
	})
}

func pop3Ours(addr string, h *held) error {
	ctx := context.Background()
	c, err := pop3.Dial(ctx, addr, pop3.WithSecurity(pop3.NoTLS), pop3.AllowInsecureAuth())
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(ctx, "user", "secret"); err != nil {
		return err
	}
	n, _, err := c.Stat(ctx)
	if err != nil {
		return err
	}
	for i := 1; i <= n; i++ {
		if h.keep {
			var b bytes.Buffer
			if _, err := c.Retrieve(ctx, i, &b); err != nil {
				return err
			}
			h.add(b.Bytes())
			continue
		}
		if _, err := c.Retrieve(ctx, i, io.Discard); err != nil {
			return err
		}
		h.n++
	}
	return c.Quit(ctx)
}

func pop3Go(addr string, h *held) error {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	c, err := gopop3.New(gopop3.Opt{Host: host, Port: port}).NewConn()
	if err != nil {
		return err
	}
	if err := c.Auth("user", "secret"); err != nil {
		return err
	}
	n, _, err := c.Stat()
	if err != nil {
		return err
	}
	for i := 1; i <= n; i++ {
		b, err := c.RetrRaw(i)
		if err != nil {
			return err
		}
		h.add(b.Bytes())
	}
	return c.Quit()
}

func init() {
	register("POP3Retrieve", func() ([]row, error) {
		want, size := mailboxMessages(100)
		addr, err := pop3Server(want)
		if err != nil {
			return nil, err
		}
		r := row{name: "100-messages", bytes: size}
		for _, l := range []struct {
			name string
			run  func(string, *held) error
		}{{ours, pop3Ours}, {"go-pop3", pop3Go}} {
			c := session(l.name, want, func(h *held) error { return l.run(addr, h) })
			// The last line break is the only thing that may differ.
			c.check = func() error {
				h := &held{keep: true}
				if err := l.run(addr, h); err != nil {
					return err
				}
				got, exp := make([][]byte, len(h.messages)), make([][]byte, len(want))
				for i := range got {
					got[i] = lf(h.messages[i])
				}
				for i := range exp {
					exp[i] = lf(want[i])
				}
				return same(got, exp)
			}
			r.contenders = append(r.contenders, c)
		}
		return []row{r}, nil
	})
}

// --- SMTP

type delivery struct {
	from string
	to   []string
	data []byte
}

type sink2 struct {
	mu   sync.Mutex
	last delivery
}

func (s *sink2) take() delivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.last
	s.last = delivery{}
	return d
}

// smtpServer accepts one kind of session and keeps the last message it got.
func smtpServer(s *sink2) (string, error) {
	return serve(nil, func(r *bufio.Reader, w *bufio.Writer) {
		say(w, "220 localhost ESMTP\r\n")
		var d delivery
		var data bytes.Buffer
		path := func(line string) string {
			a, b := strings.IndexByte(line, '<'), strings.IndexByte(line, '>')
			if a < 0 || b < a {
				return ""
			}
			return line[a+1 : b]
		}
		for {
			line, err := r.ReadString('\n')
			if err != nil || len(line) < 4 {
				return
			}
			switch strings.ToUpper(line[:4]) {
			case "EHLO":
				say(w, "250-localhost\r\n250-PIPELINING\r\n250-8BITMIME\r\n250 SIZE 100000000\r\n")
			case "MAIL":
				d = delivery{from: path(line)}
				say(w, "250 OK\r\n")
			case "RCPT":
				d.to = append(d.to, path(line))
				say(w, "250 OK\r\n")
			case "DATA":
				say(w, "354 go\r\n")
				data.Reset()
				start := true
				for {
					part, err := r.ReadSlice('\n')
					if err != nil && err != bufio.ErrBufferFull {
						return
					}
					if start && part[0] == '.' {
						if string(part) == ".\r\n" {
							break
						}
						part = part[1:]
					}
					data.Write(part)
					start = err == nil
				}
				d.data = bytes.Clone(data.Bytes())
				s.mu.Lock()
				s.last = d
				s.mu.Unlock()
				say(w, "250 OK\r\n")
			case "QUIT":
				say(w, "221 bye\r\n")
				return
			default:
				say(w, "250 OK\r\n")
			}
		}
	})
}

var envelope = delivery{from: "jose@example.org", to: []string{"ada@example.com", "grace@example.org"}}

func smtpOurs(addr string, data []byte) error {
	_, err := smtp.SendMail(context.Background(), addr, smtp.FromBytes(data), smtp.WithSecurity(smtp.NoTLS),
		smtp.WithSendOptions(smtp.WithSender(envelope.from), smtp.WithRecipients(envelope.to...)))
	return err
}

func smtpGo(addr string, data []byte) error {
	c, err := gosmtp.Dial(addr)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SendMail(envelope.from, envelope.to, bytes.NewReader(data)); err != nil {
		return err
	}
	return c.Quit()
}

// The build-and-send row starts from the content rather than the bytes.
func buildSendSpec(s spec) spec {
	s.From = person{"José Álvarez", envelope.from}
	s.To = []person{{"Ada Byron", envelope.to[0]}, {"Grace Hopwood", envelope.to[1]}}
	return s
}

func buildSendOurs(addr string, s spec) error {
	m, err := draft(s)
	if err != nil {
		return err
	}
	_, err = onemail.Send(context.Background(), addr, m, smtp.WithSecurity(smtp.NoTLS))
	return err
}

func buildSendGoMail(addr string, s spec) error {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return err
	}
	m, err := goMailMsg(s)
	if err != nil {
		return err
	}
	c, err := gomail.NewClient(host, gomail.WithPort(port), gomail.WithTLSPolicy(gomail.NoTLS))
	if err != nil {
		return err
	}
	return c.DialAndSend(m)
}

func init() {
	register("SMTPSend", func() ([]row, error) {
		s := &sink2{}
		addr, err := smtpServer(s)
		if err != nil {
			return nil, err
		}
		var rows []row
		for _, v := range []struct {
			name string
			s    spec
		}{{"small", newSpec(1, 1800, false)}, {"attachments", newSpec(2, 3000, true, 1<<19, 1<<18, 1<<17)}} {
			sp := buildSendSpec(v.s)
			data := render(sp)
			r := row{name: v.name, bytes: int64(len(data))}
			for _, l := range []struct {
				name string
				send func(string, []byte) error
			}{{ours, smtpOurs}, {"go-smtp", smtpGo}} {
				r.contenders = append(r.contenders, contender{
					name: l.name,
					check: func() error {
						s.take()
						if err := l.send(addr, data); err != nil {
							return err
						}
						return same(s.take(), delivery{envelope.from, envelope.to, data})
					},
					run: func() error { return l.send(addr, data) },
				})
			}
			rows = append(rows, r)

			b := row{name: "build-send-" + v.name, bytes: int64(len(data))}
			for _, l := range []struct {
				name string
				send func(string, spec) error
			}{{ours, buildSendOurs}, {"go-mail", buildSendGoMail}} {
				b.contenders = append(b.contenders, contender{
					name: l.name,
					check: func() error {
						s.take()
						if err := l.send(addr, sp); err != nil {
							return err
						}
						got := s.take()
						if err := same(delivery{from: got.from, to: got.to}, envelope); err != nil {
							return err
						}
						m, err := parseEnmime(got.data, true)
						if err != nil {
							return err
						}
						return same(normal(m), wantMIME(sp))
					},
					run: func() error { return l.send(addr, sp) },
				})
			}
			rows = append(rows, b)
		}
		return rows, nil
	})
}
