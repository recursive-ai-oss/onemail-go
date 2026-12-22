package krb5

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ticketLifetime is what is asked for; the key distribution centre shortens it
// to its own policy.
const ticketLifetime = 24 * time.Hour

// Client obtains tickets for one principal and keeps them until they expire. It
// is safe for concurrent use; one exchange runs at a time.
type Client struct {
	o         options
	principal Principal
	password  string
	keytab    *Keytab
	cached    bool // nothing but the tickets of a cache

	lock    chan struct{} // guards what follows
	offset  time.Duration // of the key distribution centre's clock
	tickets []Credential
	home    string    // realm of the ticket-granting ticket
	stamp   time.Time // of the last authenticator
}

func newClient(opts []Option) *Client {
	c := &Client{o: newOptions(opts), lock: make(chan struct{}, 1)}
	if c.o.config == nil {
		c.o.config = &Config{}
	}
	return c
}

func (c *Client) setPrincipal(name string) error {
	p, err := ParsePrincipal(name)
	if err != nil {
		return err
	}
	if p.Realm == "" {
		p.Realm = c.o.config.DefaultRealm
	}
	if p.Realm == "" {
		return fmt.Errorf("%w: %q names no realm and no default is configured", ErrFormat, name)
	}
	c.principal, c.home = p, p.Realm
	return nil
}

// NewWithPassword returns a client that signs in with a password. The
// principal is written "name@REALM"; without a realm the configuration's
// default is used. Nothing is sent until a ticket is needed.
func NewWithPassword(principal, password string, opts ...Option) (*Client, error) {
	c := newClient(opts)
	if password == "" {
		return nil, fmt.Errorf("%w: empty password", ErrNoCredential)
	}
	c.password = password
	if err := c.setPrincipal(principal); err != nil {
		return nil, err
	}
	return c, nil
}

// NewWithKeytab returns a client that signs in with a key from a keytab. An
// empty principal means that of the keytab's first entry.
func NewWithKeytab(principal string, keytab *Keytab, opts ...Option) (*Client, error) {
	c := newClient(opts)
	if keytab == nil || len(keytab.Entries) == 0 {
		return nil, fmt.Errorf("%w: empty keytab", ErrNoCredential)
	}
	c.keytab = keytab
	if principal == "" {
		principal = keytab.Entries[0].Principal.String()
	}
	if err := c.setPrincipal(principal); err != nil {
		return nil, err
	}
	if len(c.keytabTypes(c.principal)) == 0 {
		for _, e := range keytab.Entries {
			if e.Principal.same(c.principal) {
				return nil, fmt.Errorf("%w: the keytab's key for %s is %s", ErrEncryptionType, c.principal, e.Key.Type)
			}
		}
		return nil, fmt.Errorf("%w: the keytab has no key for %s", ErrNoCredential, c.principal)
	}
	return c, nil
}

// NewFromCCache returns a client that uses the tickets of a credential cache.
// It can reach new services while the cache's ticket-granting ticket lasts,
// and cannot renew that. The cache file is not written.
func NewFromCCache(cache *CCache, opts ...Option) (*Client, error) {
	c := newClient(opts)
	if cache == nil || len(cache.Credentials) == 0 {
		return nil, fmt.Errorf("%w: empty credential cache", ErrNoCredential)
	}
	c.cached, c.principal, c.offset = true, cache.Principal, cache.KDCOffset
	c.home = cache.Principal.Realm
	c.tickets = slices.Clone(cache.Credentials)
	return c, nil
}

// String names the principal, so that printing a client shows no secret.
func (c *Client) String() string { return "krb5 client for " + c.principal.String() }

// Principal returns whom the client signs in as.
func (c *Client) Principal() Principal { return c.principal }

func (c *Client) acquire(ctx context.Context) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.timeout)
	select {
	case c.lock <- struct{}{}:
		return ctx, func() { <-c.lock; cancel() }, nil
	case <-ctx.Done():
		cancel()
		return nil, nil, fmt.Errorf("krb5: %w", ctx.Err())
	}
}

func (c *Client) now() time.Time { return c.o.now().Add(c.offset) }

func (c *Client) skew() time.Duration {
	if s := c.o.config.ClockSkew; s > 0 {
		return s
	}
	return 5 * time.Minute
}

func (c *Client) types() ([]EncryptionType, error) {
	if len(c.o.config.EncryptionTypes) == 0 {
		return defaultTypes, nil
	}
	var out []EncryptionType
	for _, t := range c.o.config.EncryptionTypes {
		if profiles[t] != nil {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: the configuration allows only types that are refused", ErrEncryptionType)
	}
	return out, nil
}

func (c *Client) keytabTypes(p Principal) []EncryptionType {
	types, _ := c.types()
	var out []EncryptionType
	for _, t := range types {
		if _, ok := c.keytab.find(p, t, 0); ok {
			out = append(out, t)
		}
	}
	return out
}

// Login obtains the ticket-granting ticket now, to find out early whether the
// password or key is accepted.
func (c *Client) Login(ctx context.Context) error {
	ctx, release, err := c.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, err = c.tgt(ctx)
	return err
}

// Ticket returns a ticket for a service, such as smtp/mail.example.com, from
// those held or from the key distribution centres. A service without a realm
// is placed by the configuration's domain_realm, and otherwise sought from the
// client's own realm, following its referrals.
func (c *Client) Ticket(ctx context.Context, service Principal) (Credential, error) {
	if len(service.Components) == 0 {
		return Credential{}, fmt.Errorf("%w: no service name", ErrFormat)
	}
	ctx, release, err := c.acquire(ctx)
	if err != nil {
		return Credential{}, err
	}
	defer release()

	target := service.Realm
	if target == "" && len(service.Components) == 2 {
		target = c.o.config.realmFor(service.Components[1])
	}
	cred, expired := c.find(service.Components, target)
	if cred != nil {
		return *cred, nil
	}
	current, err := c.tgt(ctx)
	if err != nil {
		if expired {
			err = fmt.Errorf("%w: %s", ErrExpired, service)
		}
		return Credential{}, err
	}
	realm := current.Server.Components[1]
	visited := []string{realm}
	for range c.o.limits.MaxReferrals + 1 {
		want := Principal{Realm: realm, NameType: service.NameType, Components: service.Components}
		if target != "" && target != realm {
			want = tgsName(target, realm)
		}
		got, err := c.tgsExchange(ctx, current, want)
		if err != nil {
			return Credential{}, err
		}
		c.keep(*got)
		if !got.Server.isTGS() || slices.Equal(got.Server.Components, service.Components) {
			return *got, nil
		}
		// A ticket-granting ticket for another realm: go there.
		current, realm = got, got.Server.Components[1]
		if slices.Contains(visited, realm) {
			return Credential{}, fmt.Errorf("%w: referrals loop at realm %.100q", ErrReply, realm)
		}
		visited = append(visited, realm)
	}
	return Credential{}, fmt.Errorf("%w: more than %d referrals", ErrReply, c.o.limits.MaxReferrals)
}

// find returns a ticket still valid for the service, and whether only an
// expired one is held.
func (c *Client) find(components []string, realm string) (cred *Credential, expired bool) {
	for i := range c.tickets {
		t := &c.tickets[i]
		// Caches file a ticket found by referral under an empty realm.
		if !slices.Equal(t.Server.Components, components) || realm != "" && t.Server.Realm != "" && t.Server.Realm != realm {
			continue
		}
		if t.EndTime.After(c.now()) {
			found := *t
			return &found, false
		}
		expired = true
	}
	return nil, expired
}

func (c *Client) keep(cred Credential) {
	c.forget(cred.Server)
	// Referrals cannot grow the list without bound.
	if len(c.tickets) >= 256 {
		c.tickets = slices.Delete(c.tickets, 0, 1)
	}
	c.tickets = append(c.tickets, cred)
}

func (c *Client) forget(server Principal) {
	c.tickets = slices.DeleteFunc(c.tickets, func(t Credential) bool { return t.Server.same(server) })
}

// tgt returns the ticket-granting ticket of the client's realm.
func (c *Client) tgt(ctx context.Context) (*Credential, error) {
	realm := c.home
	cred, expired := c.find([]string{"krbtgt", realm}, realm)
	switch {
	case cred != nil:
		return cred, nil
	case c.cached && expired:
		return nil, fmt.Errorf("%w: the ticket-granting ticket of the cache", ErrExpired)
	case c.cached:
		return nil, fmt.Errorf("%w: the cache has no ticket-granting ticket", ErrNoCredential)
	}
	cred, err := c.asExchange(ctx)
	if err != nil {
		return nil, err
	}
	// Canonicalizing may have moved the client to another realm.
	c.home = cred.Client.Realm
	c.keep(*cred)
	return cred, nil
}

func nonce() uint32 {
	// Kept below 2^31: some key distribution centres read it as signed.
	return binary.BigEndian.Uint32(randomBytes(4)) >> 1
}

// reply sends a request and separates an error message from a reply.
func (c *Client) reply(ctx context.Context, realm string, request []byte) ([]byte, *krbError, error) {
	b, err := c.send(ctx, realm, request)
	if err != nil {
		return nil, nil, err
	}
	if len(b) > 0 && b[0] == tagApplication|msgError {
		e, err := parseError(b)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrReply, err)
		}
		return nil, e, nil
	}
	return b, nil, nil
}

// preauth is what the key distribution centre asked the request to prove.
type preauth struct {
	key Key
}

// asExchange obtains a ticket-granting ticket (RFC 4120 section 3.1).
func (c *Client) asExchange(ctx context.Context) (*Credential, error) {
	client := c.principal
	types, err := c.types()
	if err != nil {
		return nil, err
	}
	if c.keytab != nil {
		types = c.keytabTypes(client)
	}
	var pre *preauth
	adjusted := false
	referrals := 0
	for {
		service := tgsName(client.Realm, client.Realm)
		body := kdcBody{options: optForwardable, client: &client, realm: client.Realm, server: service,
			till: c.now().Add(ticketLifetime), nonce: nonce(), etypes: types}
		if c.o.config.Canonicalize {
			body.options |= optCanonicalize
		}
		var pa []paData
		if pre != nil {
			now := c.now().UTC()
			stamp := sequence(field(0, kerberosTime(now)), field(1, integer(int64(now.Nanosecond()/1000))))
			sealed, err := pre.key.encryptRandom(usagePATimestamp, stamp)
			if err != nil {
				return nil, err
			}
			pa = []paData{{paEncTimestamp, encryptedData{etype: pre.key.Type, cipher: sealed}.encode()}}
		}
		b, kerr, err := c.reply(ctx, client.Realm, encodeKDCReq(msgASReq, pa, body.encode()))
		switch {
		case err != nil:
			return nil, err
		case kerr == nil:
			return c.asReply(b, client, body, pre)
		case kerr.Code == codePreauthRequired && pre == nil:
			// The key distribution centre's time is taken for the
			// timestamp, so that a wrong local clock does not matter.
			c.offset = kerr.serverTime.Sub(c.o.now())
			if pre, err = c.preauthKey(client, types, kerr.data); err != nil {
				return nil, err
			}
		case kerr.Code == codeSkew && !adjusted:
			c.offset, adjusted = kerr.serverTime.Sub(c.o.now()), true
		case kerr.Code == codeWrongRealm && c.o.config.Canonicalize && kerr.realm != "" &&
			kerr.realm != client.Realm && referrals < c.o.limits.MaxReferrals:
			client.Realm, pre = kerr.realm, nil
			referrals++
		default:
			return nil, &kerr.KDCError
		}
	}
}

// preauthKey chooses the type and salt from the key distribution centre's
// METHOD-DATA and derives the client's key.
func (c *Client) preauthKey(client Principal, types []EncryptionType, data []byte) (*preauth, error) {
	var infos []etypeInfo
	if len(data) > 0 {
		list, err := parsePAData(data)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrReply, err)
		}
		for _, p := range list {
			if p.kind == paETypeInfo2 {
				if infos, err = parseETypeInfo2(p.value); err != nil {
					return nil, fmt.Errorf("%w: %w", ErrReply, err)
				}
			}
		}
	}
	if len(infos) == 0 {
		infos = []etypeInfo{{etype: types[0]}}
	}
	for _, info := range infos {
		if slices.Contains(types, info.etype) {
			key, err := c.longTermKey(client, info, 0)
			if err != nil {
				return nil, err
			}
			return &preauth{key}, nil
		}
	}
	return nil, fmt.Errorf("%w: the key distribution centre offers %s", ErrEncryptionType, infos[0].etype)
}

func (c *Client) longTermKey(client Principal, info etypeInfo, version uint32) (Key, error) {
	if c.keytab != nil {
		key, ok := c.keytab.find(client, info.etype, version)
		if !ok {
			return Key{}, fmt.Errorf("%w: the keytab has no %s key of version %d for %s", ErrNoCredential, info.etype, version, client)
		}
		return key, nil
	}
	salt := client.salt()
	if info.salt != nil {
		salt = *info.salt
	}
	iterations := 0
	if info.params != nil {
		if len(info.params) != 4 {
			return Key{}, fmt.Errorf("%w: string-to-key parameters of %d bytes", ErrReply, len(info.params))
		}
		// Zero stands for 2^32.
		n := uint64(binary.BigEndian.Uint32(info.params))
		if n == 0 {
			n = 1 << 32
		}
		if n < uint64(c.o.limits.MinIterations) || n > uint64(c.o.limits.MaxIterations) {
			return Key{}, fmt.Errorf("%w: %d key derivation iterations are outside the limits", ErrReply, n)
		}
		iterations = int(n)
	}
	return stringToKey(info.etype, c.password, salt, iterations)
}

// asReply opens an AS reply and checks that it answers the request.
func (c *Client) asReply(b []byte, client Principal, body kdcBody, pre *preauth) (*Credential, error) {
	rep, err := parseKDCRep(b, msgASRep)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrReply, err)
	}
	canonical := c.o.config.Canonicalize
	if !canonical && !rep.client.same(client) {
		return nil, fmt.Errorf("%w: it names another client", ErrReply)
	}
	if _, err := rep.enc.etype.profile(); err != nil {
		return nil, err
	}
	if !slices.Contains(body.etypes, rep.enc.etype) {
		return nil, fmt.Errorf("%w: it uses a type that was not asked for", ErrReply)
	}
	var key Key
	if pre != nil && pre.key.Type == rep.enc.etype && c.keytab == nil {
		key = pre.key
	} else {
		info := etypeInfo{etype: rep.enc.etype}
		for _, p := range rep.padata {
			if p.kind != paETypeInfo2 {
				continue
			}
			infos, err := parseETypeInfo2(p.value)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrReply, err)
			}
			for _, i := range infos {
				if i.etype == info.etype {
					info = i
				}
			}
		}
		if key, err = c.longTermKey(client, info, rep.enc.kvno); err != nil {
			return nil, err
		}
	}
	plain, err := key.decrypt(usageASRep, rep.enc.cipher)
	if err != nil {
		return nil, fmt.Errorf("%w, or an altered reply: %w", ErrPassword, err)
	}
	enc, err := parseEncKDCRep(plain)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrReply, err)
	}
	realm := rep.client.Realm
	expected := tgsName(client.Realm, client.Realm)
	if realm != client.Realm || enc.server.Realm != realm || !slices.Equal(enc.server.Components, expected.Components) {
		return nil, fmt.Errorf("%w: it is for another service or realm", ErrReply)
	}
	// The reply is now authenticated, and its time is the best there is.
	c.offset = enc.authTime.Sub(c.o.now())
	return c.credential(rep, enc, body)
}

// credential makes the checks common to both replies.
func (c *Client) credential(rep *kdcRep, enc *encKDCRep, body kdcBody) (*Credential, error) {
	if enc.nonce != body.nonce {
		return nil, fmt.Errorf("%w: it answers another request", ErrReply)
	}
	if _, err := enc.key.profile(); err != nil {
		return nil, err
	}
	if !enc.endTime.After(c.now()) {
		return nil, fmt.Errorf("%w: it had ended when it was issued", ErrExpired)
	}
	if enc.startTime.After(c.now().Add(c.skew())) {
		return nil, fmt.Errorf("%w: the ticket is not yet valid", ErrReply)
	}
	return &Credential{Client: rep.client, Server: enc.server, Key: enc.key, AuthTime: enc.authTime,
		StartTime: enc.startTime, EndTime: enc.endTime, RenewTill: enc.renewTill, Flags: enc.flags,
		Ticket: slices.Clone(rep.ticket)}, nil
}

// tgsExchange uses a ticket-granting ticket to obtain a ticket (RFC 4120
// section 3.3). The answer may be a ticket-granting ticket of another realm
// (RFC 6806 section 8).
func (c *Client) tgsExchange(ctx context.Context, tgt *Credential, service Principal) (*Credential, error) {
	types, err := c.types()
	if err != nil {
		return nil, err
	}
	for adjusted := false; ; adjusted = true {
		body := kdcBody{options: optForwardable | optCanonicalize, realm: service.Realm, server: service,
			till: c.now().Add(ticketLifetime), nonce: nonce(), etypes: types}
		encoded := body.encode()
		a := newAuthenticator(tgt.Client, c.freshTime())
		a.sumType, a.checksum, err = checksumFor(tgt.Key, usageTGSChecksum, encoded)
		if err != nil {
			return nil, err
		}
		if a.subkey, err = randomKey(tgt.Key.Type); err != nil {
			return nil, err
		}
		apReq, err := encodeAPReq(0, tgt.Ticket, tgt.Key, usageTGSAuthenticator, a)
		if err != nil {
			return nil, err
		}
		b, kerr, err := c.reply(ctx, service.Realm, encodeKDCReq(msgTGSReq, []paData{{paTGSReq, apReq}}, encoded))
		switch {
		case err != nil:
			return nil, err
		case kerr != nil && kerr.Code == codeSkew && !adjusted:
			c.offset = kerr.serverTime.Sub(c.o.now())
			continue
		case kerr != nil:
			if kerr.Code == codeTicketExpired && !c.cached {
				c.forget(tgt.Server)
			}
			return nil, fmt.Errorf("krb5: ticket for %s: %w", service, &kerr.KDCError)
		}
		rep, err := parseKDCRep(b, msgTGSRep)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrReply, err)
		}
		if !rep.client.same(tgt.Client) {
			return nil, fmt.Errorf("%w: it names another client", ErrReply)
		}
		// RFC 4120 section 3.3.3: a request with a subkey is answered
		// under it.
		if rep.enc.etype != a.subkey.Type {
			return nil, fmt.Errorf("%w: it is not under the request's key", ErrReply)
		}
		plain, err := a.subkey.decrypt(usageTGSRepSubkey, rep.enc.cipher)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrReply, err)
		}
		enc, err := parseEncKDCRep(plain)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrReply, err)
		}
		// Key distribution centres may answer in their own letter case.
		if enc.server.Realm != service.Realm ||
			!enc.server.isTGS() && !slices.EqualFunc(enc.server.Components, service.Components, strings.EqualFold) {
			return nil, fmt.Errorf("%w: it is for another service", ErrReply)
		}
		if !enc.server.isTGS() {
			enc.server.Components = service.Components
		}
		return c.credential(rep, enc, body)
	}
}

func checksumFor(k Key, usage uint32, data []byte) (int32, []byte, error) {
	sum, err := k.checksum(usage, data)
	if err != nil {
		return 0, nil, err
	}
	return profiles[k.Type].checksum, sum, nil
}
