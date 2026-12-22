package krb5

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemail/sasl"
)

var (
	ctx    = context.Background()
	target = sasl.GSSTarget{Service: "smtp", Host: "Mail.Example.Test."}
	smtpAt = Principal{NameType: NameTypeHost, Components: []string{"smtp", "mail.example.test"}}
)

func ticket(t *testing.T, c *Client) Credential {
	t.Helper()
	cred, err := c.Ticket(ctx, smtpAt)
	if err != nil {
		t.Fatal(err)
	}
	return cred
}

func TestPassword(t *testing.T) {
	k := newKDC(t)
	c := k.client(t, "secret")
	cred := ticket(t, c)
	if got := cred.Server.String(); got != "smtp/mail.example.test@EXAMPLE.TEST" {
		t.Errorf("server = %s", got)
	}
	if cred.Client.String() != "alice@EXAMPLE.TEST" || cred.Key.Type != AES256SHA384 && cred.Key.Type != AES256SHA1 {
		t.Errorf("credential = %v %v", cred.Client, cred.Key)
	}
	ticket(t, c) // held, not asked for again
	if got := k.requests(); got != "udp AS, udp AS, udp TGS" {
		t.Errorf("requests = %s", got)
	}
}

func TestWrongPassword(t *testing.T) {
	for _, noPreauth := range []bool{false, true} {
		k := newKDC(t)
		k.noPreauth = noPreauth
		err := k.client(t, "Secret").Login(ctx)
		if !errors.Is(err, ErrPassword) {
			t.Errorf("without pre-authentication %v: %v", noPreauth, err)
		}
		if err := k.client(t, "secret").Login(ctx); err != nil {
			t.Errorf("without pre-authentication %v: %v", noPreauth, err)
		}
	}
	k := newKDC(t)
	c, err := NewWithPassword("bob@EXAMPLE.TEST", "x", WithConfig(k.config()))
	if err != nil {
		t.Fatal(err)
	}
	var kerr *KDCError
	if err := c.Login(ctx); !errors.As(err, &kerr) || kerr.Code != codeClientUnknown {
		t.Errorf("unknown client: %v", err)
	}
}

func TestClockSkew(t *testing.T) {
	for _, c := range []struct {
		offset    time.Duration
		noPreauth bool
	}{{2 * time.Hour, false}, {-3 * time.Hour, false}, {26 * time.Hour, true}} {
		k := newKDC(t)
		k.offset, k.noPreauth = c.offset, c.noPreauth
		client := k.client(t, "secret")
		g, err := client.NewSecurityContext(ctx, target)
		if err != nil {
			t.Fatalf("offset %v: %v", c.offset, err)
		}
		// The authenticator carries the KDC's time, not ours.
		token, _, err := g.Step(nil)
		if err != nil {
			t.Fatal(err)
		}
		k.acceptor().accept(t, token)
		if d := g.sent.ctime.Sub(k.now()); d > time.Minute || d < -time.Minute {
			t.Errorf("offset %v: authenticator off by %v", c.offset, d)
		}
	}
}

func TestExpired(t *testing.T) {
	k := newKDC(t)
	k.lifetime = -time.Hour
	if err := k.client(t, "secret").Login(ctx); !errors.Is(err, ErrExpired) {
		t.Errorf("issued expired: %v", err)
	}

	// A client renews its own ticket-granting ticket when it lapses.
	k = newKDC(t)
	k.lifetime = time.Hour
	ahead := time.Duration(0)
	c := k.client(t, "secret", WithClock(func() time.Time { return time.Now().Add(ahead) }))
	ticket(t, c)
	ahead = 2 * time.Hour
	k.change(func() { k.offset = 2 * time.Hour })
	ticket(t, c)
	if n := strings.Count(k.requests(), "TGS"); n != 2 {
		t.Errorf("requests = %s", k.requests())
	}
}

// writeCCache is the file format, version 4.
func writeCCache(owner Principal, offset time.Duration, creds ...Credential) []byte {
	var b []byte
	u16 := func(v int) { b = binary.BigEndian.AppendUint16(b, uint16(v)) }
	u32 := func(v int64) { b = binary.BigEndian.AppendUint32(b, uint32(v)) }
	data := func(v []byte) { u32(int64(len(v))); b = append(b, v...) }
	principal := func(p Principal) {
		u32(int64(p.NameType))
		u32(int64(len(p.Components)))
		data([]byte(p.Realm))
		for _, c := range p.Components {
			data([]byte(c))
		}
	}
	b = append(b, 5, 4)
	u16(12)
	u16(1)
	u16(8)
	u32(int64(offset / time.Second))
	u32(0)
	principal(owner)
	settings := Credential{Client: owner, Server: Principal{Realm: "X-CACHECONF:", Components: []string{"krb5_ccache_conf_data", "pa_type"}}, Ticket: []byte("2")}
	for _, c := range append([]Credential{settings}, creds...) {
		principal(c.Client)
		principal(c.Server)
		u16(int(c.Key.Type))
		data(c.Key.Value)
		u32(c.AuthTime.Unix())
		u32(c.StartTime.Unix())
		u32(c.EndTime.Unix())
		u32(0)
		b = append(b, 0)
		u32(int64(c.Flags))
		u32(1) // one address
		u16(2)
		data([]byte{127, 0, 0, 1})
		u32(0)
		data(c.Ticket)
		data(nil)
	}
	return b
}

func TestCredentialCache(t *testing.T) {
	k := newKDC(t)
	k.offset = time.Hour
	first := k.client(t, "secret")
	if err := first.Login(ctx); err != nil {
		t.Fatal(err)
	}
	tgt := first.tickets[0]
	path := filepath.Join(t.TempDir(), "cc")
	if err := os.WriteFile(path, writeCCache(tgt.Client, time.Hour, tgt), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := LoadCCache("FILE:" + path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cache.Credentials) != 1 || cache.KDCOffset != time.Hour || cache.Principal.String() != "alice@EXAMPLE.TEST" {
		t.Fatalf("cache = %+v", cache)
	}
	c, err := NewFromCCache(cache, WithConfig(k.config()))
	if err != nil {
		t.Fatal(err)
	}
	service := ticket(t, c)

	// A cached service ticket needs no key distribution centre at all.
	only, err := ParseCCache(writeCCache(tgt.Client, time.Hour, service))
	if err != nil {
		t.Fatal(err)
	}
	offline, _ := NewFromCCache(only)
	if got := ticket(t, offline); !bytes.Equal(got.Ticket, service.Ticket) {
		t.Error("another ticket")
	}
	if _, err := offline.Ticket(ctx, Principal{Components: []string{"imap", "mail.example.test"}}); !errors.Is(err, ErrNoCredential) {
		t.Errorf("no ticket-granting ticket: %v", err)
	}

	old := tgt
	old.EndTime = time.Now().Add(-time.Minute)
	cache, _ = ParseCCache(writeCCache(tgt.Client, 0, old))
	lapsed, _ := NewFromCCache(cache, WithConfig(k.config()))
	if _, err := lapsed.Ticket(ctx, smtpAt); !errors.Is(err, ErrExpired) {
		t.Errorf("expired cache: %v", err)
	}
}

// writeKeytab is the file format, version 2, with a hole before the entries.
func writeKeytab(entries ...KeytabEntry) []byte {
	b := []byte{5, 2, 0xff, 0xff, 0xff, 0xfc, 0, 0, 0, 0}
	for _, e := range entries {
		var r []byte
		str := func(s string) { r = append(binary.BigEndian.AppendUint16(r, uint16(len(s))), s...) }
		r = binary.BigEndian.AppendUint16(r, uint16(len(e.Principal.Components)))
		str(e.Principal.Realm)
		for _, c := range e.Principal.Components {
			str(c)
		}
		r = binary.BigEndian.AppendUint32(r, uint32(e.Principal.NameType))
		r = binary.BigEndian.AppendUint32(r, uint32(e.Time.Unix()))
		r = append(r, byte(e.Version))
		r = binary.BigEndian.AppendUint16(r, uint16(e.Key.Type))
		str(string(e.Key.Value))
		r = binary.BigEndian.AppendUint32(r, e.Version)
		b = append(binary.BigEndian.AppendUint32(b, uint32(len(r))), r...)
	}
	return b
}

func TestKeytab(t *testing.T) {
	k := newKDC(t)
	alice, _ := ParsePrincipal("alice@EXAMPLE.TEST")
	stale, _ := randomKey(AES256SHA1)
	rc4 := Key{23, make([]byte, 16)}
	data := writeKeytab(
		KeytabEntry{Principal: alice, Version: 2, Key: stale, Time: time.Unix(1, 0)},
		KeytabEntry{Principal: alice, Version: 300, Key: k.keys[alice.String()].key, Time: time.Unix(1, 0)},
		KeytabEntry{Principal: alice, Version: 300, Key: rc4, Time: time.Unix(1, 0)})
	kt, err := ParseKeytab(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(kt.Entries) != 3 || kt.Entries[1].Version != 300 || !kt.Entries[1].Principal.same(alice) {
		t.Fatalf("keytab = %+v", kt.Entries)
	}
	for _, noPreauth := range []bool{false, true} {
		k.change(func() { k.noPreauth = noPreauth })
		c, err := NewWithKeytab("", kt, WithConfig(k.config()))
		if err != nil {
			t.Fatal(err)
		}
		ticket(t, c)
	}

	old, _ := NewWithKeytab("", &Keytab{kt.Entries[:1]}, WithConfig(k.config()))
	if err := old.Login(ctx); !errors.Is(err, ErrPassword) {
		t.Errorf("stale key: %v", err)
	}
	_, err = NewWithKeytab("", &Keytab{kt.Entries[2:]}, WithConfig(k.config()))
	if !errors.Is(err, ErrEncryptionType) || !strings.Contains(err.Error(), "rc4-hmac") {
		t.Errorf("RC4 only: %v", err)
	}
	if _, err = NewWithKeytab("bob", kt, WithConfig(k.config())); !errors.Is(err, ErrNoCredential) {
		t.Errorf("absent principal: %v", err)
	}
}

func TestAlteredReplies(t *testing.T) {
	var recorded = map[byte][]byte{}
	record := newKDC(t)
	record.noPreauth = true
	record.reply = func(q, r []byte) []byte { recorded[q[0]] = r; return r }
	ticket(t, record.client(t, "secret"))
	record.change(func() {})

	flip := func(msg byte, from int) func(q, r []byte) []byte {
		return func(q, r []byte) []byte {
			if q[0] == msg {
				r = bytes.Clone(r)
				r[len(r)-from] ^= 1
			}
			return r
		}
	}
	as, tgs := byte(tagApplication|msgASReq), byte(tagApplication|msgTGSReq)
	cleartext := func(msg byte) func(q, r []byte) []byte {
		return func(q, r []byte) []byte {
			if q[0] == msg {
				r = bytes.Replace(r, []byte("alice"), []byte("mally"), 1)
			}
			return r
		}
	}
	replay := func(msg byte) func(q, r []byte) []byte {
		return func(q, r []byte) []byte {
			if q[0] == msg {
				return recorded[msg]
			}
			return r
		}
	}
	for name, c := range map[string]struct {
		reply func(q, r []byte) []byte
		part  func(*repPart)
		want  error
	}{
		"AS sealed part":   {reply: flip(as, 3), want: ErrIntegrity},
		"AS client":        {reply: cleartext(as), want: ErrReply},
		"AS replayed":      {reply: replay(as), want: ErrReply},
		"AS truncated":     {reply: func(q, r []byte) []byte { return r[:len(r)/2] }, want: ErrReply},
		"AS another nonce": {part: func(p *repPart) { p.nonce++ }, want: ErrReply},
		"AS another realm": {part: func(p *repPart) { p.server.Realm = "OTHER.TEST" }, want: ErrReply},
		"AS postdated":     {part: func(p *repPart) { p.start = p.start.Add(time.Hour) }, want: ErrReply},
		"AS weak session":  {part: func(p *repPart) { p.session = Key{23, make([]byte, 16)} }, want: ErrEncryptionType},
		"TGS sealed part":  {reply: flip(tgs, 3), want: ErrIntegrity},
		"TGS client":       {reply: cleartext(tgs), want: ErrReply},
		"TGS replayed":     {reply: replay(tgs), want: ErrReply},
		"TGS other service": {part: func(p *repPart) {
			if !p.server.isTGS() {
				p.server.Components = []string{"smtp", "evil.example.test"}
			}
		}, want: ErrReply},
	} {
		k := newKDC(t)
		k.keys = record.keys
		k.noPreauth, k.reply, k.part = true, c.reply, c.part
		_, err := k.client(t, "secret").Ticket(ctx, smtpAt)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestIterationLimits(t *testing.T) {
	for _, n := range []uint32{1, 4095, 1<<20 + 1, 0xffffffff} {
		k := newKDC(t)
		k.iterations = n
		err := k.client(t, "secret").Login(ctx)
		if !errors.Is(err, ErrReply) || !strings.Contains(err.Error(), "iterations") {
			t.Errorf("%d iterations: %v", n, err)
		}
	}
	k := newKDC(t)
	k.iterations = 8192
	k.add(t, "alice@EXAMPLE.TEST", "secret", AES256SHA1)
	if err := k.client(t, "secret").Login(ctx); err != nil {
		t.Error(err)
	}
}

func TestTransport(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*kdc, *Config)
		want  string
	}{
		{"too big for UDP", func(k *kdc, c *Config) { k.udpTooBig, k.noPreauth = true, true }, "udp AS, tcp AS"},
		{"UDP unanswered", func(k *kdc, c *Config) { k.noUDP, k.noPreauth = true, true }, "udp AS, tcp AS"},
		{"TCP preferred", func(k *kdc, c *Config) { c.UDPLimit, k.noPreauth = 1, true }, "tcp AS"},
		{"dead centre first", func(k *kdc, c *Config) {
			k.noPreauth = true
			c.Realms["EXAMPLE.TEST"] = []string{"tcp/127.0.0.1:1", k.address}
		}, "udp AS"},
	} {
		k := newKDC(t)
		config := k.config()
		c.setup(k, config)
		client := k.client(t, "secret", WithConfig(config), WithKDCTimeout(200*time.Millisecond))
		if err := client.Login(ctx); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if got := k.requests(); got != c.want {
			t.Errorf("%s: requests = %s, want %s", c.name, got, c.want)
		}
	}

	k := newKDC(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := k.client(t, "secret").Login(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if err := k.client(t, "secret", WithConfig(&Config{DefaultRealm: "EXAMPLE.TEST"})).Login(ctx); !errors.Is(err, ErrNoKDC) {
		t.Errorf("nothing configured: %v", err)
	}
	big := k.client(t, "secret", WithConfig(&Config{DefaultRealm: "EXAMPLE.TEST", UDPLimit: 1}),
		WithKDC("EXAMPLE.TEST", k.address), WithLimits(Limits{MaxReplySize: 20}))
	if err := big.Login(ctx); !errors.Is(err, ErrReply) {
		t.Errorf("oversized reply: %v", err)
	}
}

type srv struct {
	address string
	asked   []string
}

func (s *srv) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	s.asked = append(s.asked, service+" "+proto+" "+name)
	host, port, _ := net.SplitHostPort(s.address)
	n, _ := strconv.Atoi(port)
	return "", []*net.SRV{{Target: host, Port: uint16(n)}}, nil
}

func TestDNS(t *testing.T) {
	k := newKDC(t)
	dns := &srv{address: k.address}
	c := k.client(t, "secret", WithConfig(&Config{DefaultRealm: "EXAMPLE.TEST"}), WithResolver(dns))
	if err := c.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dns.asked[:2], ", "); got != "kerberos udp EXAMPLE.TEST, kerberos tcp EXAMPLE.TEST" {
		t.Errorf("asked %s", got)
	}
	dns.asked = nil
	off := k.client(t, "secret", WithConfig(&Config{DefaultRealm: "EXAMPLE.TEST", NoDNSLookupKDC: true}), WithResolver(dns))
	if err := off.Login(ctx); !errors.Is(err, ErrNoKDC) || dns.asked != nil {
		t.Errorf("lookup off: %v, asked %v", err, dns.asked)
	}
}

func TestReferrals(t *testing.T) {
	setup := func() *kdc {
		k := newKDC(t)
		k.add(t, "krbtgt/MID.TEST@EXAMPLE.TEST", "", AES256SHA1)
		k.add(t, "krbtgt/OTHER.TEST@MID.TEST", "", AES256SHA1)
		k.add(t, "smtp/mail.other.test@OTHER.TEST", "", AES128SHA256)
		k.refer["EXAMPLE.TEST smtp/mail.other.test"] = "MID.TEST"
		k.refer["MID.TEST smtp/mail.other.test"] = "OTHER.TEST"
		// How a centre points towards a realm it has no direct key for.
		k.refer["EXAMPLE.TEST krbtgt/OTHER.TEST"] = "MID.TEST"
		return k
	}
	service := Principal{Components: []string{"smtp", "mail.other.test"}}
	for _, mapped := range []bool{false, true} {
		k := setup()
		config := k.config("MID.TEST", "OTHER.TEST")
		if mapped {
			config.DomainRealm[".other.test"] = "OTHER.TEST"
		}
		cred, err := k.client(t, "secret", WithConfig(config)).Ticket(ctx, service)
		if err != nil {
			t.Fatalf("mapped %v: %v", mapped, err)
		}
		if got := cred.Server.String(); got != "smtp/mail.other.test@OTHER.TEST" {
			t.Errorf("mapped %v: server = %s", mapped, got)
		}
		if n := strings.Count(k.requests(), "TGS"); n != 3 {
			t.Errorf("mapped %v: requests = %s", mapped, k.requests())
		}
	}

	k := setup()
	k.add(t, "krbtgt/EXAMPLE.TEST@MID.TEST", "", AES256SHA1)
	k.refer["MID.TEST smtp/mail.other.test"] = "EXAMPLE.TEST"
	_, err := k.client(t, "secret", WithConfig(k.config("MID.TEST"))).Ticket(ctx, service)
	if !errors.Is(err, ErrReply) || !strings.Contains(err.Error(), "loop") {
		t.Errorf("loop: %v", err)
	}
	k = setup()
	_, err = k.client(t, "secret", WithConfig(k.config("MID.TEST", "OTHER.TEST")), WithLimits(Limits{MaxReferrals: 1})).Ticket(ctx, service)
	if !errors.Is(err, ErrReply) || !strings.Contains(err.Error(), "referrals") {
		t.Errorf("limit: %v", err)
	}
}

// The client's own referral (RFC 6806 section 7).
func TestClientReferral(t *testing.T) {
	k := newKDC(t)
	k.add(t, "alice@OTHER.TEST", "secret", AES256SHA1)
	k.add(t, "krbtgt/OTHER.TEST@OTHER.TEST", "", AES256SHA1)
	k.add(t, "smtp/mail.example.test@OTHER.TEST", "", AES256SHA1)
	k.reply = func(q, r []byte) []byte {
		if q[0] == tagApplication|msgASReq && readRequest(q, msgASReq).realm == "EXAMPLE.TEST" {
			return k.failure(codeWrongRealm, "OTHER.TEST", nil)
		}
		return r
	}
	config := k.config("OTHER.TEST")
	config.Canonicalize = true
	c := k.client(t, "secret", WithConfig(config))
	if got := ticket(t, c).Server.Realm; got != "OTHER.TEST" {
		t.Errorf("realm = %s", got)
	}
	before := k.requests()
	if _, err := c.Ticket(ctx, Principal{Components: []string{"smtp", "mail.example.test"}}); err != nil || k.requests() != before {
		t.Errorf("not held: %v, %s", err, k.requests())
	}
}
