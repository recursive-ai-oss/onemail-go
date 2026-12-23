package wire

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/item"
)

var ctx = context.Background()

// serve runs script on the one connection accepted by a loopback listener.
func serve(t *testing.T, script func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		nc, err := l.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		nc.SetDeadline(time.Now().Add(10 * time.Second))
		script(nc)
	}()
	t.Cleanup(func() { l.Close(); <-done })
	return l.Addr().String()
}

func dial(t *testing.T, address string, cfg Config) *Conn {
	t.Helper()
	c, err := Dial(ctx, address, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// drain keeps the connection open until the client closes it.
func drain(nc net.Conn) { io.Copy(io.Discard, nc) }

func certificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		DNSNames:              []string{"mail.example.test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func TestLinesAndLiterals(t *testing.T) {
	addr := serve(t, func(nc net.Conn) {
		for _, b := range []byte("one\r\ntwo\nraw\r\nABCDExxxLITERAL!tail\r\n") {
			nc.Write([]byte{b})
		}
		drain(nc)
	})
	c := dial(t, addr, Config{})
	line, bare, err := c.ReadLine(ctx)
	if string(line) != "one" || bare || err != nil {
		t.Fatalf("%q %v %v", line, bare, err)
	}
	line, bare, err = c.ReadLine(ctx)
	if string(line) != "two" || !bare || err != nil {
		t.Fatalf("%q %v %v", line, bare, err)
	}
	if line, err = c.ReadRawLine(ctx); string(line) != "raw\r\n" || err != nil {
		t.Fatalf("%q %v", line, err)
	}
	p := make([]byte, 5)
	for n := 0; n < len(p); {
		k, err := c.Read(ctx, p[n:])
		if err != nil {
			t.Fatal(err)
		}
		n += k
	}
	if string(p) != "ABCDE" {
		t.Fatalf("%q", p)
	}
	if err := c.Skip(ctx, 3); err != nil {
		t.Fatal(err)
	}
	lit, err := c.Literal(ctx, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(lit, p[:3]); err != nil || string(p[:3]) != "LIT" || lit.Remaining() != 5 {
		t.Fatalf("%q %v %d", p[:3], err, lit.Remaining())
	}
	if err := lit.Close(); err != nil {
		t.Fatal(err)
	}
	if line, _, err = c.ReadLine(ctx); string(line) != "tail" || err != nil {
		t.Fatalf("%q %v", line, err)
	}
}

func TestLineLimit(t *testing.T) {
	for _, tc := range []struct {
		send string
		ok   bool
	}{
		{strings.Repeat("a", 10) + "\r\n", true},
		{strings.Repeat("a", 11) + "\r\n", false},
		{strings.Repeat("a", 100000), false},
	} {
		addr := serve(t, func(nc net.Conn) { nc.Write([]byte(tc.send)); drain(nc) })
		c := dial(t, addr, Config{Limits: Limits{Line: 10}, ReadTimeout: 5 * time.Second})
		_, _, err := c.ReadLine(ctx)
		if tc.ok != (err == nil) || !tc.ok && !errors.Is(err, item.ErrLimit) {
			t.Errorf("%d bytes: %v", len(tc.send), err)
		}
		if !tc.ok && c.Err() == nil {
			t.Error("connection still usable")
		}
		c.Close()
	}
}

func TestLiteralLimit(t *testing.T) {
	addr := serve(t, drain)
	c := dial(t, addr, Config{})
	if _, err := c.Literal(ctx, 5_000_000_000); !errors.Is(err, item.ErrLimit) {
		t.Fatal(err)
	}
}

func TestDropped(t *testing.T) {
	addr := serve(t, func(nc net.Conn) { nc.Write([]byte("half")) })
	c := dial(t, addr, Config{})
	if _, _, err := c.ReadLine(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestReadTimeoutAndCancel(t *testing.T) {
	addr := serve(t, drain)
	c := dial(t, addr, Config{ReadTimeout: 50 * time.Millisecond})
	_, _, err := c.ReadLine(ctx)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	if again := c.WriteLine(ctx, "NOOP"); again != err {
		t.Fatal("the connection stayed usable:", again)
	}

	addr = serve(t, drain)
	c = dial(t, addr, Config{})
	cctx, cancel := context.WithCancel(ctx)
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, _, err := c.ReadLine(cctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestWriteTimeout(t *testing.T) {
	block := make(chan struct{})
	addr := serve(t, func(net.Conn) { <-block })
	defer close(block)
	c := dial(t, addr, Config{WriteTimeout: 100 * time.Millisecond})
	err := c.Write(ctx, make([]byte, 64<<20))
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestConnectTimeout(t *testing.T) {
	cfg := Config{
		ConnectTimeout: 20 * time.Millisecond,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	if _, err := Dial(ctx, "mail.example.test:25", cfg); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestStartTLS(t *testing.T) {
	cert, pool := certificate(t)
	server := func(ack string) string {
		return serve(t, func(nc net.Conn) {
			nc.Write([]byte(ack))
			tc := tls.Server(nc, &tls.Config{Certificates: []tls.Certificate{cert}})
			if tc.Handshake() != nil {
				return
			}
			tc.Write([]byte("inside\r\n"))
			drain(tc)
		})
	}
	good := Config{TLS: &tls.Config{RootCAs: pool, ServerName: "mail.example.test"}}
	start := func(t *testing.T, addr string, cfg Config) (*Conn, error) {
		c := dial(t, addr, cfg)
		if _, _, err := c.ReadLine(ctx); err != nil {
			t.Fatal(err)
		}
		return c, c.StartTLS(ctx)
	}

	t.Run("verified", func(t *testing.T) {
		c, err := start(t, server("220 go\r\n"), good)
		if err != nil || !c.Secure() {
			t.Fatal(err)
		}
		if line, _, err := c.ReadLine(ctx); string(line) != "inside" || err != nil {
			t.Fatalf("%q %v", line, err)
		}
	})
	t.Run("injected", func(t *testing.T) {
		c, err := start(t, server("220 go\r\n250 injected\r\n"), good)
		if !errors.Is(err, ErrViolation) || c.Secure() {
			t.Fatal(err)
		}
		if _, _, err := c.ReadLine(ctx); !errors.Is(err, ErrViolation) {
			t.Fatal("the injected line could be read:", err)
		}
	})
	t.Run("untrusted by default", func(t *testing.T) {
		c, err := start(t, server("220 go\r\n"), Config{})
		var te *TLSError
		if !errors.As(err, &te) || c.Secure() || c.Err() == nil {
			t.Fatal(err)
		}
	})
}

func TestTraceHidesSecrets(t *testing.T) {
	addr := serve(t, func(nc net.Conn) { nc.Write([]byte("334 go\r\n")); drain(nc) })
	var text bytes.Buffer
	c := dial(t, addr, Config{Trace: TextTrace(&text, 20)})
	c.ReadLine(ctx)
	c.WriteString(ctx, "AUTH PLAIN ")
	c.WriteSecret(ctx, []byte("hunter2"))
	c.WriteLine(ctx)
	c.WriteLine(ctx, strings.Repeat("x", 40))
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	want := "S: 334 go\nC: AUTH PLAIN *******\nC: " + strings.Repeat("x", 20) + "...\n"
	if text.String() != want {
		t.Fatalf("%q", text.String())
	}
}

func TestInjectionRefused(t *testing.T) {
	addr := serve(t, drain)
	c := dial(t, addr, Config{})
	for _, bad := range []string{"a\r\nDATA", "a\n", "a\x00"} {
		if err := c.WriteLine(ctx, "VRFY ", bad); !errors.Is(err, ErrArgument) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if c.Pending() != 0 || c.Err() != nil {
		t.Fatal("something was queued")
	}
}

func TestCompress(t *testing.T) {
	got := make(chan string, 1)
	addr := serve(t, func(nc net.Conn) {
		nc.Write([]byte("go\r\n"))
		zr := flate.NewReader(nc)
		p := make([]byte, 6)
		io.ReadFull(zr, p)
		got <- string(p)
		zw, _ := flate.NewWriter(nc, 6)
		zw.Write([]byte("250 ok\r\n"))
		zw.Flush()
		drain(nc)
	})
	c := dial(t, addr, Config{ReadTimeout: 5 * time.Second})
	c.ReadLine(ctx)
	if err := c.Compress(ctx); err != nil {
		t.Fatal(err)
	}
	c.WriteLine(ctx, "NOOP")
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if s := <-got; s != "NOOP\r\n" {
		t.Fatalf("%q", s)
	}
	if line, _, err := c.ReadLine(ctx); string(line) != "250 ok" || err != nil {
		t.Fatalf("%q %v", line, err)
	}
}

// FuzzReader feeds arbitrary server bytes to the line and literal readers.
func FuzzReader(f *testing.F) {
	f.Add([]byte("250 a\r\n{5}\r\nhello\n\r\n"), uint16(16))
	f.Add([]byte("\n\r"), uint16(0))
	f.Fuzz(func(t *testing.T, data []byte, limit uint16) {
		client, server := net.Pipe()
		go func() {
			server.Write(data)
			server.Close()
		}()
		c := New(client, "", Config{Limits: Limits{Line: int(limit), Literal: int64(limit)}})
		defer c.Close()
		total := 0
		for i := 0; c.Err() == nil; i++ {
			line, _, err := c.ReadLine(ctx)
			if err == nil && len(line) > c.Limits().Line {
				t.Fatal("line over the limit")
			}
			total += len(line)
			if i%2 == 1 {
				if l, err := c.Literal(ctx, int64(len(line))); err == nil {
					n, _ := io.Copy(io.Discard, l)
					total += int(n)
				}
			}
		}
		if total > len(data) {
			t.Fatal("read more than was sent")
		}
	})
}

type countingConn struct {
	net.Conn
	writes int
}

func (c *countingConn) Write(p []byte) (int, error) {
	c.writes++
	return c.Conn.Write(p)
}

// The compressor gives its output out in small pieces; a flush must put it on
// the network in one, or a server can act on part of a command.
func TestCompressFlushesInOneWrite(t *testing.T) {
	nc, err := net.Dial("tcp", serve(t, drain))
	if err != nil {
		t.Fatal(err)
	}
	counter := &countingConn{Conn: nc}
	c := New(counter, "", Config{})
	defer c.Close()
	if err := c.Compress(ctx); err != nil {
		t.Fatal(err)
	}
	var line strings.Builder
	for i := range 500 {
		line.WriteString(strconv.Itoa(i*7919) + " ")
	}
	if err := c.WriteLine(ctx, line.String()); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if counter.writes != 1 {
		t.Errorf("a flush took %d writes", counter.writes)
	}
}

// Long reads with short ones between them give the bytes in order, whether they
// come from the buffer or past it.
func TestReadAcrossBuffer(t *testing.T) {
	sent := make([]byte, 700<<10)
	for i := range sent {
		sent[i] = byte(i>>8 ^ i*7)
	}
	c := dial(t, serve(t, func(nc net.Conn) { nc.Write(sent); drain(nc) }), Config{})
	var got []byte
	for i, sizes := 0, []int{3, 5 << 10, 100, 20 << 10, 1, 200 << 10, 8 << 10}; len(got) < len(sent); i++ {
		p := make([]byte, min(sizes[i%len(sizes)], len(sent)-len(got)))
		n, err := c.Read(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p[:n]...)
	}
	if !bytes.Equal(got, sent) {
		t.Fatal("bytes differ")
	}
}
