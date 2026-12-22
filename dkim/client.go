package dkim

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"time"
)

// Client is a DNS TXT client that asks recursive name servers over UDP, and over
// TCP when a reply is truncated (RFC 1035, RFC 7766). Query IDs are random,
// each query has its own connected socket with a port the system picks, and a
// reply is taken only from the server asked and with the ID and question sent
// (RFC 5452). There is no DNSSEC: the server is trusted. It is safe for
// concurrent use.
type DNSClient struct {
	servers  []string
	timeout  time.Duration
	attempts int
	payload  int
	maxTCP   int
}

// ClientOption configures a Client. A zero value keeps the default.
type DNSClientOption func(*DNSClient)

// WithServers sets the name servers, as "host:port" or an IP address for port
// 53, in the order tried.
func WithServers(servers ...string) DNSClientOption {
	return func(c *DNSClient) {
		c.servers = nil
		for _, s := range servers {
			if _, _, err := net.SplitHostPort(s); err != nil {
				s = net.JoinHostPort(strings.Trim(s, "[]"), "53")
			}
			c.servers = append(c.servers, s)
		}
	}
}

// WithTimeout sets how long one attempt may take. Default 3 seconds.
func WithTimeout(d time.Duration) DNSClientOption {
	return func(c *DNSClient) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithAttempts sets how often each server is tried. Default 2.
func WithAttempts(n int) DNSClientOption {
	return func(c *DNSClient) {
		if n > 0 {
			c.attempts = min(n, 10)
		}
	}
}

// WithUDPPayloadSize sets the reply size offered by EDNS0. Default 1232.
func WithUDPPayloadSize(n int) DNSClientOption {
	return func(c *DNSClient) {
		if n > 0 {
			c.payload = max(512, min(n, 65535))
		}
	}
}

// WithMaxTCPResponse sets the largest reply read over TCP. Default 65,535, the
// most the framing allows.
func WithMaxTCPResponse(n int) DNSClientOption {
	return func(c *DNSClient) {
		if n > 0 {
			c.maxTCP = min(n, 65535)
		}
	}
}

// NewClient returns a client of the system's name servers, as SystemServers
// gives them. Where the system lists none in a file, as on Windows, lookups go
// through net.DefaultResolver and the options other than WithServers have no
// effect.
func NewDNSClient(opts ...DNSClientOption) *DNSClient {
	c := &DNSClient{timeout: 3 * time.Second, attempts: 2, payload: 1232, maxTCP: 65535}
	for _, o := range opts {
		o(c)
	}
	if c.servers == nil {
		c.servers = SystemServers()
	}
	return c
}

var defaultClient Resolver = lazyClient{}

// lazyClient reads the system's servers when first needed.
type lazyClient struct{}

func (lazyClient) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return NewDNSClient().LookupTXT(ctx, name)
}

// Servers returns the servers the client asks.
func (c *DNSClient) Servers() []string { return slices.Clone(c.servers) }

// SystemServers returns the name servers of /etc/resolv.conf as "host:port", at
// most three, or nil.
func SystemServers() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(string(data), "\n") {
		w := strings.Fields(line)
		if len(w) < 2 || w[0] != "nameserver" || len(out) == 3 {
			continue
		}
		ip, _, _ := strings.Cut(w[1], "%")
		if net.ParseIP(ip) != nil {
			out = append(out, net.JoinHostPort(w[1], "53"))
		}
	}
	return out
}

// isNotFound reports an error that says there is no record.
func isNotFound(err error) bool {
	var dns *net.DNSError
	return errors.Is(err, ErrNameNotFound) || errors.Is(err, ErrNoRecords) ||
		errors.As(err, &dns) && dns.IsNotFound
}

// LookupTXT implements Resolver.
func (c *DNSClient) LookupTXT(ctx context.Context, name string) ([]string, error) {
	records, _, err := c.LookupTXTWithTTL(ctx, name)
	return records, err
}

// LookupTXTWithTTL implements TTLResolver. The duration is the smallest TTL of
// the records and aliases used. Errors are ErrNameNotFound, ErrNoRecords, the
// context's, or one matching ErrDNS.
func (c *DNSClient) LookupTXTWithTTL(ctx context.Context, name string) ([]string, time.Duration, error) {
	if len(c.servers) == 0 {
		records, err := net.DefaultResolver.LookupTXT(ctx, name)
		return records, -1, err
	}
	wire, ok := dnsName(name)
	if !ok {
		return nil, -1, fmt.Errorf("%w: invalid name", ErrDNS)
	}
	asked, _, err := readName(wire, 0)
	if err != nil {
		return nil, -1, fmt.Errorf("%w: invalid name", ErrDNS)
	}
	var last error
	for _, server := range c.servers {
		for range c.attempts {
			a, err := c.exchange(ctx, server, wire, asked)
			if ctx.Err() != nil {
				return nil, -1, ctx.Err()
			}
			switch {
			case err == nil:
				return a.records, a.ttl, nil
			case errors.Is(err, ErrNameNotFound), errors.Is(err, ErrNoRecords):
				return nil, -1, err
			}
			last = err
		}
	}
	return nil, -1, fmt.Errorf("%w: %v", ErrDNS, last)
}

func (c *DNSClient) exchange(ctx context.Context, server string, name []byte, asked string) (dnsAnswer, error) {
	var id [2]byte
	if _, err := rand.Read(id[:]); err != nil {
		return dnsAnswer{}, err
	}
	qid := binary.BigEndian.Uint16(id[:])
	query := dnsQuery(qid, name, c.payload)
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	conn, stop, err := dial(ctx, "udp", server)
	if err != nil {
		return dnsAnswer{}, err
	}
	defer stop()
	if _, err := conn.Write(query); err != nil {
		return dnsAnswer{}, err
	}
	buf := make([]byte, 65535)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return dnsAnswer{}, err
		}
		// A datagram that is not the answer is dropped, not believed: the real
		// one may still come (RFC 5452 section 9.1).
		off, ok := replyMatches(buf[:n], qid, asked)
		if !ok {
			continue
		}
		a, err := parseReply(buf[:n], off, asked)
		if err != nil || !a.truncated {
			return a, err
		}
		break
	}
	return c.exchangeTCP(ctx, server, query, qid, asked)
}

func dial(ctx context.Context, network, server string) (net.Conn, func(), error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, server)
	if err != nil {
		return nil, nil, err
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	// Cancelling unblocks a pending read.
	after := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	return conn, func() { after(); conn.Close() }, nil
}

func (c *DNSClient) exchangeTCP(ctx context.Context, server string, query []byte, qid uint16, asked string) (dnsAnswer, error) {
	conn, stop, err := dial(ctx, "tcp", server)
	if err != nil {
		return dnsAnswer{}, err
	}
	defer stop()
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)); err != nil {
		return dnsAnswer{}, err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return dnsAnswer{}, err
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n > c.maxTCP {
		return dnsAnswer{}, fmt.Errorf("%w: reply of %d bytes", ErrDNS, n)
	}
	msg := make([]byte, n)
	if _, err := io.ReadFull(conn, msg); err != nil {
		return dnsAnswer{}, err
	}
	off, ok := replyMatches(msg, qid, asked)
	if !ok {
		return dnsAnswer{}, errDNSMessage
	}
	a, err := parseReply(msg, off, asked)
	if err == nil && a.truncated {
		err = errDNSMessage
	}
	return a, err
}
