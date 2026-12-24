package krb5

// A key distribution centre and an accepting server, written for these tests
// from RFC 4120, 4121 and 4178.

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type account struct {
	key  Key
	salt string
}

type kdc struct {
	mu    sync.Mutex
	keys  map[string]account // by principal, with realm
	refer map[string]string  // "realm service/host" to the next realm

	noPreauth  bool
	offset     time.Duration // of the KDC's clock
	lifetime   time.Duration
	iterations uint32 // announced, when not zero
	noUDP      bool
	udpTooBig  bool
	// reply may change what is about to be sent.
	reply func(request, reply []byte) []byte
	// part may change the encrypted part of a reply before it is sealed.
	part func(*repPart)

	address string
	log     []string // "udp AS", "tcp TGS" ...
}

type repPart struct {
	nonce      uint32
	start, end time.Time
	server     Principal
	client     Principal // of the cleartext
	session    Key
}

func (k *kdc) add(t testing.TB, name, password string, typ EncryptionType) account {
	t.Helper()
	p, err := ParsePrincipal(name)
	if err != nil {
		t.Fatal(err)
	}
	a := account{salt: p.salt()}
	if password == "" {
		a.key, err = randomKey(typ)
	} else {
		a.key, err = stringToKey(typ, password, a.salt, int(k.iterations))
	}
	if err != nil {
		t.Fatal(err)
	}
	k.keys[p.String()] = a
	return a
}

// newKDC serves the realm EXAMPLE.TEST, with alice (password "secret") and the
// SMTP server of mail.example.test.
func newKDC(t testing.TB) *kdc {
	t.Helper()
	k := &kdc{keys: map[string]account{}, refer: map[string]string{}, lifetime: 10 * time.Hour}
	k.add(t, "alice@EXAMPLE.TEST", "secret", AES256SHA1)
	k.add(t, "krbtgt/EXAMPLE.TEST@EXAMPLE.TEST", "", AES256SHA384)
	k.add(t, "smtp/mail.example.test@EXAMPLE.TEST", "", AES256SHA1)

	// One port for both. Windows reserves ranges of ports for one protocol only,
	// and hands out neighbours in turn, so each protocol gets to choose.
	var udp net.PacketConn
	var tcp net.Listener
	for try := 0; ; try++ {
		var err error
		if try%2 == 0 {
			if tcp, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			if udp, err = net.ListenPacket("udp", tcp.Addr().String()); err == nil {
				break
			}
			tcp.Close()
		} else {
			if udp, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			if tcp, err = net.Listen("tcp", udp.LocalAddr().String()); err == nil {
				break
			}
			udp.Close()
		}
		if try == 40 {
			t.Fatal(err)
		}
	}
	k.address = tcp.Addr().String()
	var wg sync.WaitGroup
	t.Cleanup(func() { tcp.Close(); udp.Close(); wg.Wait() })
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 1<<16)
		for {
			n, from, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			if reply := k.handle("udp", bytes.Clone(buf[:n])); reply != nil {
				udp.WriteTo(reply, from)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(5 * time.Second))
			var head [4]byte
			if _, err := io.ReadFull(c, head[:]); err == nil {
				request := make([]byte, binary.BigEndian.Uint32(head[:]))
				if _, err := io.ReadFull(c, request); err == nil {
					reply := k.handle("tcp", request)
					c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(reply))), reply...))
				}
			}
			c.Close()
		}
	}()
	return k
}

func (k *kdc) config(realms ...string) *Config {
	c := &Config{DefaultRealm: "EXAMPLE.TEST", Realms: map[string][]string{}, DomainRealm: map[string]string{}}
	for _, r := range append(realms, "EXAMPLE.TEST") {
		c.Realms[r] = []string{k.address}
	}
	return c
}

// change runs f between requests. It also hands what the test set in k's fields
// before to the goroutines that serve requests.
func (k *kdc) change(f func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f()
}

func (k *kdc) client(t testing.TB, password string, opts ...Option) *Client {
	k.change(func() {})
	t.Helper()
	c, err := NewWithPassword("alice", password, append([]Option{WithConfig(k.config())}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (k *kdc) requests() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return strings.Join(k.log, ", ")
}

func (k *kdc) now() time.Time { return time.Now().Add(k.offset) }

func (k *kdc) failure(code int32, realm string, data []byte) []byte {
	now := k.now()
	var crealm, edata []byte
	if code == codeWrongRealm {
		crealm = generalString(realm)
	}
	if data != nil {
		edata = octets(data)
	}
	name := Principal{Components: []string{"krbtgt", realm}}
	return application(msgError, sequence(field(0, integer(5)), field(1, integer(msgError)),
		field(4, kerberosTime(now)), field(5, integer(0)), field(6, integer(int64(code))),
		field(7, crealm), field(9, generalString(realm)), field(10, principalName(name)), field(12, edata)))
}

func (k *kdc) handle(network string, request []byte) []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	var reply []byte
	if len(request) > 0 {
		switch request[0] {
		case tagApplication | msgASReq:
			k.log = append(k.log, network+" AS")
			reply = k.as(request)
		case tagApplication | msgTGSReq:
			k.log = append(k.log, network+" TGS")
			reply = k.tgs(request)
		}
	}
	if network == "udp" && k.noUDP {
		return nil
	}
	if network == "udp" && k.udpTooBig {
		return k.failure(codeResponseTooBig, "EXAMPLE.TEST", nil)
	}
	if k.reply != nil {
		reply = k.reply(request, reply)
	}
	return reply
}

type kdcRequest struct {
	padata  []paData
	body    *record
	rawBody []byte
	realm   string
	server  Principal
	nonce   uint32
	types   []EncryptionType
	options uint32
}

func readRequest(b []byte, msgType int) *kdcRequest {
	r := applicationRecord(b, msgType)
	q := &kdcRequest{rawBody: r.f[4]}
	if r.has(3) {
		q.padata, _ = parsePAData(r.f[3])
	}
	q.body = parseRecord(r.f[4])
	q.options = q.body.flags(0)
	q.realm = q.body.str(2)
	q.server = q.body.principal(3, q.realm)
	q.nonce = uint32(q.body.int(7))
	types, _ := elements(q.body.f[8])
	for _, e := range types {
		body, _ := expect(e, tagInteger)
		q.types = append(q.types, EncryptionType(body[len(body)-1]))
	}
	return q
}

func (k *kdc) as(b []byte) []byte {
	q := readRequest(b, msgASReq)
	client := q.body.principal(1, q.realm)
	a, ok := k.keys[client.String()]
	if !ok {
		return k.failure(codeClientUnknown, q.realm, nil)
	}
	if !slices.Contains(q.types, a.key.Type) {
		return k.failure(codeNoSuchEtype, q.realm, nil)
	}
	if !k.noPreauth {
		stamp := -1
		for i, p := range q.padata {
			if p.kind == paEncTimestamp {
				stamp = i
			}
		}
		if stamp < 0 {
			var params []byte
			if k.iterations != 0 {
				params = octets(binary.BigEndian.AppendUint32(nil, k.iterations))
			}
			info := sequence(sequence(field(0, integer(int64(a.key.Type))), field(1, generalString(a.salt)), field(2, params)))
			return k.failure(codePreauthRequired, q.realm, encodePAData([]paData{{paETypeInfo2, info}, {paEncTimestamp, []byte{}}}))
		}
		r := &record{}
		r.f[0] = q.padata[stamp].value
		sealed := r.encrypted(0)
		plain, err := a.key.decrypt(usagePATimestamp, sealed.cipher)
		if err != nil {
			return k.failure(codePreauthFailed, q.realm, nil)
		}
		at := parseRecord(plain).time(0)
		if d := at.Sub(k.now()); d > 5*time.Minute || d < -5*time.Minute {
			return k.failure(codeSkew, q.realm, nil)
		}
	}
	session, _ := randomKey(a.key.Type)
	return k.issue(msgASRep, q, client, q.server, a.key, usageASRep, session)
}

// issue builds a ticket for server and the reply that carries it.
func (k *kdc) issue(msgType int, q *kdcRequest, client, server Principal, replyKey Key, usage uint32, session Key) []byte {
	service, ok := k.keys[server.String()]
	if !ok {
		return k.failure(codeServerUnknown, q.realm, nil)
	}
	now := k.now().UTC()
	part := &repPart{nonce: q.nonce, start: now, end: now.Add(k.lifetime), server: server, client: client, session: session}
	inTicket := *part
	if k.part != nil {
		k.part(part)
	}
	secret := application(3, sequence(field(0, flagBits(0)), field(1, encodeKey(session)),
		field(2, generalString(client.Realm)), field(3, principalName(client)), field(4, sequence()),
		field(5, kerberosTime(now)), field(7, kerberosTime(inTicket.end))))
	sealedTicket, _ := service.key.encryptRandom(usageTicket, secret)
	ticket := application(msgTicket, sequence(field(0, integer(5)), field(1, generalString(server.Realm)),
		field(2, principalName(server)), field(3, encryptedData{etype: service.key.Type, kvno: 1, cipher: sealedTicket}.encode())))

	tag := encASRepPart
	if msgType == msgTGSRep {
		tag = encTGSRepPart
	}
	encPart := application(tag, sequence(field(0, encodeKey(part.session)), field(1, sequence()),
		field(2, integer(int64(part.nonce))), field(4, flagBits(1<<30)), field(5, kerberosTime(now)),
		field(6, kerberosTime(part.start)), field(7, kerberosTime(part.end)),
		field(9, generalString(part.server.Realm)), field(10, principalName(part.server))))
	sealed, _ := replyKey.encryptRandom(usage, encPart)
	return application(msgType, sequence(field(0, integer(5)), field(1, integer(int64(msgType))),
		field(3, generalString(part.client.Realm)), field(4, principalName(part.client)), field(5, ticket),
		field(6, encryptedData{etype: replyKey.Type, cipher: sealed}.encode())))
}

// opened is what a server learns from an AP request.
type opened struct {
	client  Principal
	session Key
	end     time.Time
	auth    *record
	options uint32
}

func openAPReq(apReq []byte, keys map[string]account, usage uint32) (*opened, int32) {
	r := applicationRecord(apReq, msgAPReq)
	options := r.flags(2)
	ticket := applicationRecord(r.f[3], msgTicket)
	server := ticket.principal(2, ticket.str(1))
	service, ok := keys[server.String()]
	if r.err != nil || !ok {
		return nil, codeServerUnknown
	}
	plain, err := service.key.decrypt(usageTicket, ticket.encrypted(3).cipher)
	if err != nil {
		return nil, codeBadIntegrity
	}
	secret := applicationRecord(plain, 3)
	o := &opened{session: secret.key(1), client: secret.principal(3, secret.str(2)), end: secret.time(7), options: options}
	plain, err = o.session.decrypt(usage, r.encrypted(4).cipher)
	if err != nil {
		return nil, codeBadIntegrity
	}
	o.auth = applicationRecord(plain, msgAuthenticator)
	if !o.auth.principal(2, o.auth.str(1)).same(o.client) {
		return nil, codeBadIntegrity
	}
	return o, 0
}

func (k *kdc) tgs(b []byte) []byte {
	q := readRequest(b, msgTGSReq)
	if len(q.padata) != 1 || q.padata[0].kind != paTGSReq {
		return k.failure(60, q.realm, nil)
	}
	o, code := openAPReq(q.padata[0].value, k.keys, usageTGSAuthenticator)
	if code != 0 {
		return k.failure(code, q.realm, nil)
	}
	if o.end.Before(k.now()) {
		return k.failure(codeTicketExpired, q.realm, nil)
	}
	cksum := parseRecord(o.auth.f[3])
	sum, _ := o.session.checksum(usageTGSChecksum, q.rawBody)
	if !bytes.Equal(sum, cksum.octets(1)) || cksum.int(0) != int64(profiles[o.session.Type].checksum) {
		return k.failure(41, q.realm, nil)
	}
	if d := o.auth.time(5).Sub(k.now()); d > 5*time.Minute || d < -5*time.Minute {
		return k.failure(codeSkew, q.realm, nil)
	}
	server := q.server
	if _, ok := k.keys[server.String()]; !ok {
		if next := k.refer[q.realm+" "+strings.Join(server.Components, "/")]; next != "" {
			server = tgsName(next, q.realm)
		}
	}
	session, _ := randomKey(o.session.Type)
	return k.issue(msgTGSRep, q, o.client, server, o.auth.key(6), usageTGSRepSubkey, session)
}

// acceptor is the server's side of a security context.
type acceptor struct {
	keys   map[string]account
	subkey bool // assert one

	client  Principal
	key     Key
	seq     uint64 // next of ours
	peer    uint64 // next of the initiator's
	badEcho bool
}

func (k *kdc) acceptor() *acceptor { return &acceptor{keys: k.keys} }

// accept answers the initiator's first token, unframed from SPNEGO already.
func (s *acceptor) accept(t testing.TB, token []byte) []byte {
	t.Helper()
	body, err := expect(token, tagApplication)
	if err != nil || !bytes.HasPrefix(body, oidKerberos) {
		t.Fatalf("not a Kerberos token: %x", token)
	}
	inner := body[len(oidKerberos):]
	if binary.BigEndian.Uint16(inner) != tokAPReq {
		t.Fatalf("not an AP request")
	}
	o, code := openAPReq(inner[2:], s.keys, usageAPAuthenticator)
	if code != 0 {
		failure := (&kdc{}).failure(code, "EXAMPLE.TEST", nil)
		return gssFrame(oidKerberos, append([]byte{tokError >> 8, 0}, failure...))
	}
	if o.options&optMutualRequired == 0 {
		t.Error("mutual authentication was not required")
	}
	cksum := parseRecord(o.auth.f[3])
	if sum := cksum.octets(1); cksum.int(0) != checksumGSS || len(sum) != 24 || sum[20] != gssFlags {
		t.Errorf("authenticator checksum = %x", sum)
	}
	s.client, s.key, s.peer = o.client, o.auth.key(6), uint64(uint32(o.auth.int(7)))
	ctime, cusec := o.auth.time(5), o.auth.int(4)
	if s.badEcho {
		cusec++
	}
	s.seq = 1000
	var subkey []byte
	if s.subkey {
		k, _ := randomKey(AES128SHA256)
		s.key, subkey = k, encodeKey(k)
	}
	part := application(encAPRepPart, sequence(field(0, kerberosTime(ctime)), field(1, integer(cusec)),
		field(2, subkey), field(3, integer(int64(s.seq)))))
	sealed, _ := o.session.encryptRandom(usageAPRep, part)
	rep := application(msgAPRep, sequence(field(0, integer(5)), field(1, integer(msgAPRep)),
		field(2, encryptedData{etype: o.session.Type, cipher: sealed}.encode())))
	return gssFrame(oidKerberos, append([]byte{tokAPRep >> 8, 0}, rep...))
}

func (s *acceptor) flags() byte {
	if s.subkey {
		return flagAcceptor | flagAcceptorSubkey
	}
	return flagAcceptor
}

// wrap makes the server's Wrap token, encrypted or not, rotated by rrc.
func (s *acceptor) wrap(message []byte, sealed bool, extra, rrc int) []byte {
	flags := s.flags()
	if sealed {
		flags |= flagSealed
	}
	header := tokenHeader(tokWrap, flags, s.seq)
	s.seq++
	var body []byte
	if sealed {
		binary.BigEndian.PutUint16(header[4:], uint16(extra))
		plain := append(append(slices.Clone(message), make([]byte, extra)...), header...)
		body, _ = s.key.encryptRandom(usageAcceptorSeal, plain)
	} else {
		sum, _ := s.key.checksum(usageAcceptorSeal, append(slices.Clone(message), header...))
		binary.BigEndian.PutUint16(header[4:], uint16(len(sum)))
		body = append(slices.Clone(message), sum...)
	}
	binary.BigEndian.PutUint16(header[6:], uint16(rrc))
	n := len(body) - rrc%len(body)
	return append(header, append(slices.Clone(body[n:]), body[:n]...)...)
}

func (s *acceptor) mic(message []byte) []byte {
	header := tokenHeader(tokMIC, s.flags(), s.seq)
	s.seq++
	sum, _ := s.key.checksum(usageAcceptorSign, append(slices.Clone(message), header...))
	return append(header, sum...)
}

// unwrap checks an integrity-only Wrap token of the initiator.
func (s *acceptor) unwrap(t testing.TB, token []byte) []byte {
	t.Helper()
	if len(token) < 16 || binary.BigEndian.Uint16(token) != tokWrap || token[2]&(flagAcceptor|flagSealed) != 0 ||
		(token[2]&flagAcceptorSubkey != 0) != s.subkey || binary.BigEndian.Uint64(token[8:]) != s.peer {
		t.Fatalf("bad Wrap token %x (expected sequence %d)", token, s.peer)
	}
	extra := int(binary.BigEndian.Uint16(token[4:]))
	header := slices.Clone(token[:16])
	header[4], header[5] = 0, 0
	message := token[16 : len(token)-extra]
	sum, _ := s.key.checksum(usageInitiatorSeal, append(slices.Clone(message), header...))
	if !bytes.Equal(sum, token[len(token)-extra:]) {
		t.Fatal("bad checksum from the initiator")
	}
	s.peer++
	return message
}

func (s *acceptor) checkMIC(t testing.TB, message, token []byte) {
	t.Helper()
	sum, _ := s.key.checksum(usageInitiatorSign, append(slices.Clone(message), token[:16]...))
	if binary.BigEndian.Uint16(token) != tokMIC || binary.BigEndian.Uint64(token[8:]) != s.peer || !bytes.Equal(sum, token[16:]) {
		t.Fatalf("bad MIC token %x", token)
	}
	s.peer++
}

// mechToken takes the Kerberos token out of a SPNEGO first token.
func mechToken(t testing.TB, token []byte) []byte {
	t.Helper()
	body, err := expect(token, tagApplication)
	if err != nil || !bytes.HasPrefix(body, oidSPNEGO) {
		t.Fatalf("not a SPNEGO token: %x", token)
	}
	init, err := expect(body[len(oidSPNEGO):], tagContext)
	if err != nil {
		t.Fatal(err)
	}
	r := parseRecord(init)
	if !bytes.Equal(r.f[0], mechTypes()) {
		t.Fatalf("mechanisms = %x", r.f[0])
	}
	return r.octets(2)
}

func negResp(state int, mech, response, mic []byte) []byte {
	var s, r, m []byte
	if state >= 0 {
		s = derEncode(tagEnumerated, []byte{byte(state)})
	}
	if response != nil {
		r = octets(response)
	}
	if mic != nil {
		m = octets(mic)
	}
	return field(1, sequence(field(0, s), field(1, mech), field(2, r), field(3, m)))
}
