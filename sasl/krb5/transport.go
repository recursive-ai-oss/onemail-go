package krb5

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const (
	kdcPort         = "88"
	defaultUDPLimit = 1465
	maxKDCs         = 16
)

type kdcAddress struct {
	host     string // "host:port"
	udp, tcp bool
}

func parseKDCAddress(s string) kdcAddress {
	a := kdcAddress{udp: true, tcp: true}
	if rest, ok := strings.CutPrefix(s, "tcp/"); ok {
		s, a.udp = rest, false
	} else if rest, ok := strings.CutPrefix(s, "udp/"); ok {
		s, a.tcp = rest, false
	}
	if _, _, err := net.SplitHostPort(s); err != nil {
		s = net.JoinHostPort(strings.Trim(s, "[]"), kdcPort)
	}
	a.host = s
	return a
}

// addresses lists the key distribution centres of a realm: those named by
// WithKDC, else the configuration's, else what DNS says when a resolver was
// given.
func (c *Client) addresses(ctx context.Context, realm string) ([]kdcAddress, error) {
	names := c.o.kdcs[realm]
	if len(names) == 0 {
		names = c.o.config.Realms[realm]
	}
	var out []kdcAddress
	for _, n := range names {
		// Proxies over HTTPS are not spoken.
		if !strings.Contains(n, "://") && n != "" {
			out = append(out, parseKDCAddress(n))
		}
	}
	if len(names) == 0 && c.o.resolver != nil && !c.o.config.NoDNSLookupKDC && dnsName(realm) {
		for _, proto := range []string{"udp", "tcp"} {
			_, records, err := c.o.resolver.LookupSRV(ctx, "kerberos", proto, realm)
			if err != nil {
				continue
			}
			for _, r := range records {
				// RFC 2782: a target of "." says there is no service.
				if r.Target == "." || r.Target == "" {
					continue
				}
				host := net.JoinHostPort(strings.TrimSuffix(r.Target, "."), fmt.Sprint(r.Port))
				out = append(out, kdcAddress{host: host, udp: proto == "udp", tcp: proto == "tcp"})
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w known for realm %.100q", ErrNoKDC, realm)
	}
	return out[:min(len(out), maxKDCs)], nil
}

// dnsName reports whether a realm, which may have come from the network, is
// fit to be looked up.
func dnsName(s string) bool {
	return s != "" && len(s) <= 253 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._") == ""
}

// send carries one request to a key distribution centre of the realm and
// returns its reply, trying each in turn. UDP is used for small requests and
// TCP when the request or the reply is too big for it, or UDP gets no answer.
func (c *Client) send(ctx context.Context, realm string, request []byte) ([]byte, error) {
	addresses, err := c.addresses(ctx, realm)
	if err != nil {
		return nil, err
	}
	limit := c.o.config.UDPLimit
	if limit == 0 {
		limit = defaultUDPLimit
	}
	var last error
	var busy []byte
	for _, a := range addresses {
		var reply []byte
		if a.udp && (len(request) <= limit && limit > 1 || !a.tcp) {
			reply, last = c.attempt(ctx, "udp", a.host, request)
			if last == nil && errorCode(reply) == codeResponseTooBig {
				reply = nil
			}
		}
		if reply == nil && a.tcp {
			reply, last = c.attempt(ctx, "tcp", a.host, request)
		}
		if ctx.Err() != nil {
			break
		}
		switch {
		case reply == nil:
		case errorCode(reply) == codeServiceDown:
			busy = reply
		default:
			return reply, nil
		}
	}
	if busy != nil {
		return busy, nil
	}
	if err := ctx.Err(); err != nil {
		last = err
	}
	if last == nil {
		last = errors.New("reply too big for UDP")
	}
	return nil, fmt.Errorf("%w of realm %.100q answered: %w", ErrNoKDC, realm, last)
}

// errorCode is the code of a KRB-ERROR reply, or -1 for anything else.
func errorCode(reply []byte) int32 {
	if len(reply) == 0 || reply[0] != tagApplication|msgError {
		return -1
	}
	e, err := parseError(reply)
	if err != nil {
		return -1
	}
	return e.Code
}

func (c *Client) attempt(ctx context.Context, network, address string, request []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.kdcTimeout)
	defer cancel()
	conn, err := c.o.dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// A deadline in the past unblocks reads and writes when ctx ends.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if network == "udp" {
		if _, err := conn.Write(request); err != nil {
			return nil, err
		}
		buf := make([]byte, min(1<<16, c.o.limits.MaxReplySize))
		n, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
	// RFC 4120 section 7.2.2: each message follows its length.
	if _, err := conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(request))), request...)); err != nil {
		return nil, err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || uint64(n) > uint64(c.o.limits.MaxReplySize) {
		return nil, fmt.Errorf("%w: length %d", ErrReply, n)
	}
	// The buffer grows with what arrives, not with what was announced.
	reply, err := io.ReadAll(io.LimitReader(conn, int64(n)))
	if err != nil {
		return nil, err
	}
	if len(reply) != int(n) {
		return nil, io.ErrUnexpectedEOF
	}
	return reply, nil
}
