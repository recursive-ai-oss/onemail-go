package dkim

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

// reply answers a query with one TXT record.
func reply(query []byte, text string) []byte {
	_, end, _ := readName(query, 12)
	msg := append([]byte(nil), query[:end+4]...)
	msg[2], msg[3] = 0x81, 0x80
	copy(msg[6:], []byte{0, 1, 0, 0, 0, 0})
	msg = append(msg, 0xC0, 12, 0, typeTXT, 0, classIN, 0, 0, 0, 60)
	msg = binary.BigEndian.AppendUint16(msg, uint16(len(text)+1))
	return append(append(msg, byte(len(text))), text...)
}

func TestClientDropsForeignReplies(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		buf := make([]byte, 1500)
		n, peer, err := server.ReadFrom(buf)
		if err != nil {
			return
		}
		wrong := reply(buf[:n], "forged")
		wrong[0] ^= 0xFF
		server.WriteTo(wrong, peer)
		server.WriteTo(reply(buf[:n], "right"), peer)
	}()
	c := NewDNSClient(WithServers(server.LocalAddr().String()), WithAttempts(1))
	records, ttl, err := c.LookupTXTWithTTL(context.Background(), "Sel._domainkey.Example.com")
	if err != nil || !slices.Equal(records, []string{"right"}) || ttl != time.Minute {
		t.Fatal(records, ttl, err)
	}
}

func TestClientHonoursContext(t *testing.T) {
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	_, err = NewDNSClient(WithServers(server.LocalAddr().String())).LookupTXT(ctx, "a.example")
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCompressionLoops(t *testing.T) {
	for _, name := range [][]byte{{0xC0, 0}, {0xC0, 2, 0xC0, 0}, {1, 'a', 0xC0, 0}} {
		if _, _, err := readName(name, 0); err == nil {
			t.Errorf("%x: read", name)
		}
	}
}

func TestCache(t *testing.T) {
	now := testClock()
	table := NewTable()
	table.Add("a.example", "v")
	c := NewCache(table, WithMaxEntries(2), WithCacheClock(func() time.Time { return now }))
	ctx := context.Background()
	for _, name := range []string{"a.example", "A.Example.", "b.example", "b.example"} {
		c.LookupTXT(ctx, name)
	}
	if table.Lookups() != 2 || c.Len() != 2 {
		t.Fatal(table.Lookups(), c.Len())
	}
	// The missing name is kept a minute, the record without a TTL five.
	now = now.Add(2 * time.Minute)
	c.LookupTXT(ctx, "a.example")
	c.LookupTXT(ctx, "b.example")
	c.LookupTXT(ctx, "c.example")
	if table.Lookups() != 4 || c.Len() != 2 {
		t.Fatal(table.Lookups(), c.Len())
	}
}

func FuzzDNSReply(f *testing.F) {
	name, _ := dnsName("a.example")
	f.Add(reply(dnsQuery(1, name, 1232), "v=DKIM1; p="))
	f.Fuzz(func(t *testing.T, msg []byte) {
		if off, ok := replyMatches(msg, 1, "a.example"); ok {
			parseReply(msg, off, "a.example")
		}
		// Parse the answers whatever the question says.
		if len(msg) >= 12 {
			parseReply(msg, 12, "a.example")
		}
		readName(msg, 0)
	})
}
