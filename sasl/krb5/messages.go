package krb5

import "time"

// Message types, which are also the application tags (RFC 4120 section 5.10).
const (
	msgTicket        = 1
	msgAuthenticator = 2
	msgASReq         = 10
	msgASRep         = 11
	msgTGSReq        = 12
	msgTGSRep        = 13
	msgAPReq         = 14
	msgAPRep         = 15
	encASRepPart     = 25
	encTGSRepPart    = 26
	encAPRepPart     = 27
	msgError         = 30
)

// Pre-authentication data types.
const (
	paTGSReq       = 1
	paEncTimestamp = 2
	paETypeInfo2   = 19
)

// Key usage numbers (RFC 4120 section 7.5.1, RFC 4121 section 2).
const (
	usagePATimestamp      = 1
	usageTicket           = 2
	usageASRep            = 3
	usageTGSChecksum      = 6
	usageTGSAuthenticator = 7
	usageTGSRepSession    = 8
	usageTGSRepSubkey     = 9
	usageAPAuthenticator  = 11
	usageAPRep            = 12
	usageAcceptorSeal     = 22
	usageAcceptorSign     = 23
	usageInitiatorSeal    = 24
	usageInitiatorSign    = 25
)

// KDC option and AP option bits.
const (
	optForwardable    = uint32(1) << (31 - 1)
	optCanonicalize   = uint32(1) << (31 - 15)
	optMutualRequired = uint32(1) << (31 - 2)
)

func principalName(p Principal) []byte {
	var parts []byte
	for _, c := range p.Components {
		parts = append(parts, generalString(c)...)
	}
	return sequence(field(0, integer(int64(p.NameType))), field(1, sequence(parts)))
}

func (r *record) principal(n int, realm string) Principal {
	p := Principal{Realm: realm}
	in := parseRecord(r.f[n])
	p.NameType = int32(in.int(0))
	names, err := elements(in.f[1])
	for _, e := range names {
		body, e2 := expect(e, tagString)
		if e2 != nil {
			err = e2
		}
		p.Components = append(p.Components, string(body))
	}
	if r.err == nil {
		if in.err != nil {
			r.err = in.err
		} else {
			r.err = err
		}
	}
	return p
}

type encryptedData struct {
	etype  EncryptionType
	kvno   uint32 // 0 when absent
	cipher []byte
}

func (e encryptedData) encode() []byte {
	var kvno []byte
	if e.kvno != 0 {
		kvno = integer(int64(e.kvno))
	}
	return sequence(field(0, integer(int64(e.etype))), field(1, kvno), field(2, octets(e.cipher)))
}

func (r *record) encrypted(n int) encryptedData {
	in := parseRecord(r.f[n])
	e := encryptedData{etype: EncryptionType(in.int(0))}
	if in.has(1) {
		e.kvno = uint32(in.int(1))
	}
	e.cipher = in.octets(2)
	if r.err == nil {
		r.err = in.err
	}
	return e
}

func encodeKey(k Key) []byte {
	return sequence(field(0, integer(int64(k.Type))), field(1, octets(k.Value)))
}

func (r *record) key(n int) Key {
	in := parseRecord(r.f[n])
	k := Key{Type: EncryptionType(in.int(0))}
	k.Value = in.octets(1)
	if r.err == nil {
		r.err = in.err
	}
	return k
}

type paData struct {
	kind  int32
	value []byte
}

func encodePAData(list []paData) []byte {
	if len(list) == 0 {
		return nil
	}
	var parts []byte
	for _, p := range list {
		parts = append(parts, sequence(field(1, integer(int64(p.kind))), field(2, octets(p.value)))...)
	}
	return sequence(parts)
}

func parsePAData(b []byte) ([]paData, error) {
	items, err := elements(b)
	var out []paData
	for _, e := range items {
		r := parseRecord(e)
		p := paData{kind: int32(r.int(1)), value: r.octets(2)}
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, p)
	}
	return out, err
}

type etypeInfo struct {
	etype  EncryptionType
	salt   *string
	params []byte
}

func parseETypeInfo2(b []byte) ([]etypeInfo, error) {
	items, err := elements(b)
	var out []etypeInfo
	for _, e := range items {
		r := parseRecord(e)
		i := etypeInfo{etype: EncryptionType(r.int(0))}
		if r.has(1) {
			s := r.str(1)
			i.salt = &s
		}
		if r.has(2) {
			i.params = r.octets(2)
		}
		if r.err != nil {
			return nil, r.err
		}
		out = append(out, i)
	}
	return out, err
}

type kdcBody struct {
	options uint32
	client  *Principal // AS only
	realm   string
	server  Principal
	till    time.Time
	nonce   uint32
	etypes  []EncryptionType
}

func (b kdcBody) encode() []byte {
	var client, types []byte
	if b.client != nil {
		client = principalName(*b.client)
	}
	for _, t := range b.etypes {
		types = append(types, integer(int64(t))...)
	}
	return sequence(field(0, flagBits(b.options)), field(1, client), field(2, generalString(b.realm)),
		field(3, principalName(b.server)), field(5, kerberosTime(b.till)),
		field(7, integer(int64(b.nonce))), field(8, sequence(types)))
}

func encodeKDCReq(msgType int, pa []paData, body []byte) []byte {
	return application(msgType, sequence(field(1, integer(5)), field(2, integer(int64(msgType))),
		field(3, encodePAData(pa)), field(4, body)))
}

type kdcRep struct {
	padata []paData
	client Principal
	ticket []byte // the whole Ticket, kept as received
	enc    encryptedData
}

func parseKDCRep(b []byte, msgType int) (*kdcRep, error) {
	r := applicationRecord(b, msgType)
	if r.int(0) != 5 || r.int(1) != int64(msgType) {
		return nil, errDER
	}
	rep := &kdcRep{client: r.principal(4, r.str(3)), ticket: r.f[5], enc: r.encrypted(6)}
	if _, err := expect(rep.ticket, tagApplication|msgTicket); err != nil {
		return nil, err
	}
	if r.has(2) && r.err == nil {
		rep.padata, r.err = parsePAData(r.f[2])
	}
	return rep, r.err
}

type encKDCRep struct {
	key                                     Key
	nonce                                   uint32
	flags                                   uint32
	authTime, startTime, endTime, renewTill time.Time
	server                                  Principal
}

func parseEncKDCRep(b []byte) (*encKDCRep, error) {
	// RFC 4120 section 5.4.2: some KDCs tag an AS reply's part as a TGS one,
	// so both are accepted for either.
	tag := encASRepPart
	if len(b) > 0 && b[0] == tagApplication|encTGSRepPart {
		tag = encTGSRepPart
	}
	r := applicationRecord(b, tag)
	e := &encKDCRep{key: r.key(0), nonce: uint32(r.int(2)), flags: r.flags(4),
		authTime: r.time(5), endTime: r.time(7), server: r.principal(10, r.str(9))}
	e.startTime = e.authTime
	if r.has(6) {
		e.startTime = r.time(6)
	}
	if r.has(8) {
		e.renewTill = r.time(8)
	}
	return e, r.err
}

type krbError struct {
	KDCError
	serverTime time.Time
	realm      string // crealm, when given
	data       []byte
}

func parseError(b []byte) (*krbError, error) {
	r := applicationRecord(b, msgError)
	if r.int(0) != 5 || r.int(1) != msgError {
		return nil, errDER
	}
	e := &krbError{serverTime: r.time(4), KDCError: KDCError{Code: int32(r.int(6))}}
	if r.has(7) {
		e.realm = r.str(7)
	}
	if r.has(11) {
		e.Text = r.str(11)
	}
	if r.has(12) {
		e.data = r.octets(12)
	}
	return e, r.err
}

type authenticator struct {
	client   Principal
	sumType  int32
	checksum []byte
	ctime    time.Time // whole seconds
	cusec    int
	subkey   Key
	seq      *uint32
}

func newAuthenticator(client Principal, now time.Time) authenticator {
	return authenticator{client: client, ctime: now.UTC().Truncate(time.Second), cusec: now.Nanosecond() / 1000}
}

func (a authenticator) encode() []byte {
	var seq []byte
	if a.seq != nil {
		seq = integer(int64(*a.seq))
	}
	return application(msgAuthenticator, sequence(field(0, integer(5)),
		field(1, generalString(a.client.Realm)), field(2, principalName(a.client)),
		field(3, sequence(field(0, integer(int64(a.sumType))), field(1, octets(a.checksum)))),
		field(4, integer(int64(a.cusec))), field(5, kerberosTime(a.ctime)),
		field(6, encodeKey(a.subkey)), field(7, seq)))
}

// encodeAPReq seals the authenticator under the ticket's session key.
func encodeAPReq(options uint32, ticket []byte, session Key, usage uint32, a authenticator) ([]byte, error) {
	sealed, err := session.encryptRandom(usage, a.encode())
	if err != nil {
		return nil, err
	}
	return application(msgAPReq, sequence(field(0, integer(5)), field(1, integer(msgAPReq)),
		field(2, flagBits(options)), field(3, ticket),
		field(4, encryptedData{etype: session.Type, cipher: sealed}.encode()))), nil
}

func parseAPRep(b []byte) (encryptedData, error) {
	r := applicationRecord(b, msgAPRep)
	if r.int(0) != 5 || r.int(1) != msgAPRep {
		return encryptedData{}, errDER
	}
	e := r.encrypted(2)
	return e, r.err
}

type encAPRep struct {
	ctime  time.Time
	cusec  int
	subkey *Key
	seq    uint32
}

func parseEncAPRep(b []byte) (*encAPRep, error) {
	r := applicationRecord(b, encAPRepPart)
	e := &encAPRep{ctime: r.time(0), cusec: int(r.int(1))}
	if r.has(2) {
		k := r.key(2)
		e.subkey = &k
	}
	if r.has(3) {
		e.seq = uint32(r.int(3))
	}
	return e, r.err
}
