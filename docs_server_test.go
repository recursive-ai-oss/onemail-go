package onemail_test

// Local stand-ins for the mail servers the examples of the guide talk to. Each
// offers STARTTLS with a certificate made for the run, so that the examples run
// with the clients' defaults.

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"net"
	"strings"
	"time"
)

// reply answers one line. upgrade starts TLS after the answer is sent.
type reply func(line string) (answer string, upgrade bool)

// serveTLS accepts one connection on the loopback interface. It returns the
// address, the client's TLS configuration and a function that stops the server.
func serveTLS(greeting string, answer reply) (string, *tls.Config, func()) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		log.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	server := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { conn.Close() }()
		conn.SetDeadline(time.Now().Add(time.Minute))
		in := bufio.NewReader(conn)
		io.WriteString(conn, greeting)
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			text, upgrade := answer(strings.TrimRight(line, "\r\n"))
			if _, err := io.WriteString(conn, text); err != nil {
				return
			}
			if upgrade {
				conn = tls.Server(conn, server)
				in = bufio.NewReader(conn)
			}
		}
	}()
	return l.Addr().String(), &tls.Config{RootCAs: roots}, func() {
		l.Close()
		<-done
	}
}

func smtpServer() (string, *tls.Config, func()) {
	secure, data := false, false
	return serveTLS("220 localhost ready\r\n", func(line string) (string, bool) {
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch {
		case data:
			if line != "." {
				return "", false
			}
			data = false
			return "250 2.0.0 queued\r\n", false
		case verb == "EHLO" && !secure:
			return "250-localhost\r\n250 STARTTLS\r\n", false
		case verb == "EHLO":
			return "250-localhost\r\n250 AUTH PLAIN\r\n", false
		case verb == "STARTTLS":
			secure = true
			return "220 go ahead\r\n", true
		case verb == "AUTH":
			return "235 2.7.0 signed in\r\n", false
		case verb == "DATA":
			data = true
			return "354 send it\r\n", false
		case verb == "QUIT":
			return "221 bye\r\n", false
		}
		return "250 OK\r\n", false
	})
}

func imapServer() (string, *tls.Config, func()) {
	secure := false
	return serveTLS("* OK ready\r\n", func(line string) (string, bool) {
		tag, command, _ := strings.Cut(line, " ")
		verb, _, _ := strings.Cut(strings.ToUpper(command), " ")
		ok := tag + " OK done\r\n"
		switch verb {
		case "CAPABILITY":
			if !secure {
				return "* CAPABILITY IMAP4rev1 STARTTLS LOGINDISABLED\r\n" + ok, false
			}
			return "* CAPABILITY IMAP4rev1 AUTH=PLAIN SASL-IR\r\n" + ok, false
		case "STARTTLS":
			secure = true
			return ok, true
		case "SELECT":
			return "* 1 EXISTS\r\n" + ok, false
		case "FETCH":
			return "* 1 FETCH (UID 4 FLAGS (\\Seen) ENVELOPE (NIL \"Lunch\" NIL NIL NIL NIL NIL NIL NIL NIL))\r\n" + ok, false
		}
		return ok, false
	})
}

func pop3Server() (string, *tls.Config, func()) {
	secure := false
	return serveTLS("+OK ready\r\n", func(line string) (string, bool) {
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch {
		case verb == "CAPA" && !secure:
			return "+OK\r\nSTLS\r\n.\r\n", false
		case verb == "CAPA":
			return "+OK\r\nSASL PLAIN\r\nUIDL\r\n.\r\n", false
		case verb == "STLS":
			secure = true
			return "+OK\r\n", true
		case verb == "UIDL":
			return "+OK\r\n1 a1\r\n.\r\n", false
		case verb == "RETR":
			return "+OK\r\nSubject: Lunch\r\n\r\nNoon?\r\n.\r\n", false
		}
		return "+OK\r\n", false
	})
}
