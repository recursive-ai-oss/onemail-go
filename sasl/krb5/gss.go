package krb5

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onemail/sasl"
)

// Object identifiers, DER encoded with their tags.
var (
	oidKerberos = []byte{tagOID, 9, 0x2a, 0x86, 0x48, 0x86, 0xf7, 0x12, 0x01, 0x02, 0x02} // 1.2.840.113554.1.2.2
	oidMSKrb5   = []byte{tagOID, 9, 0x2a, 0x86, 0x48, 0x82, 0xf7, 0x12, 0x01, 0x02, 0x02} // 1.2.840.48018.1.2.2, Windows
	oidSPNEGO   = []byte{tagOID, 6, 0x2b, 0x06, 0x01, 0x05, 0x05, 0x02}                   // 1.3.6.1.5.5.2
)

// Token identifiers (RFC 4121 sections 4.1 and 4.2.6).
const (
	tokAPReq = 0x0100
	tokAPRep = 0x0200
	tokError = 0x0300
	tokMIC   = 0x0404
	tokWrap  = 0x0504
)

// Flags of per-message tokens (RFC 4121 section 4.2.2).
const (
	flagAcceptor       = 1
	flagSealed         = 2
	flagAcceptorSubkey = 4
)

// The context flags asked for (RFC 4121 section 4.1.1.1): mutual
// authentication, replay and sequence detection, and integrity.
const gssFlags = 2 | 4 | 8 | 32

const checksumGSS = 0x8003

// Negotiation states (RFC 4178 section 4.2.2).
const (
	negCompleted = 0
	negReject    = 2
)

type contextState int

const (
	stateNew contextState = iota
	stateSent
	stateMIC // SPNEGO: our MIC sent, completion awaited
	stateDone
	stateFailed
)

// Context is the initiator's side of one GSS-API security context with the
// Kerberos mechanism, always with mutual authentication. It is a
// sasl.GSSContext and is not safe for concurrent use.
type Context struct {
	client *Client
	spnego bool
	cred   Credential
	state  contextState
	sent   authenticator

	key            Key // protects the messages
	acceptorSubkey bool
	seqOut, seqIn  uint64
}

var _ sasl.GSSContext = (*Context)(nil)
var _ sasl.GSSSource = (*Client)(nil)

// NewContext implements sasl.GSSSource. It obtains the service's ticket, within
// the client's timeout; use Source to bound it with a context.Context.
func (c *Client) NewContext(target sasl.GSSTarget) (sasl.GSSContext, error) {
	return c.Source(context.Background()).NewContext(target)
}

// Source returns a sasl.GSSSource whose exchanges end when ctx does.
func (c *Client) Source(ctx context.Context) sasl.GSSSource { return source{c, ctx} }

type source struct {
	c   *Client
	ctx context.Context
}

func (s source) NewContext(target sasl.GSSTarget) (sasl.GSSContext, error) {
	gss, err := s.c.NewSecurityContext(s.ctx, target)
	if err != nil {
		return nil, err
	}
	return gss, nil
}

// NewSecurityContext obtains a ticket for the target and returns the context
// that will use it. The service principal is the target's service and host, in
// lower case; the host is not looked up to find a canonical name.
func (c *Client) NewSecurityContext(ctx context.Context, target sasl.GSSTarget) (*Context, error) {
	host := strings.ToLower(strings.TrimSuffix(target.Host, "."))
	if target.Service == "" || host == "" {
		return nil, fmt.Errorf("%w: a service and a host are needed", ErrFormat)
	}
	cred, err := c.Ticket(ctx, Principal{NameType: NameTypeHost, Components: []string{target.Service, host}})
	if err != nil {
		return nil, err
	}
	return &Context{client: c, spnego: target.SPNEGO, cred: cred}, nil
}

func mutualError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrMutual}, args...)...)
}

// Step implements sasl.GSSContext: nil first, then each token from the server.
// The context is established, with the server's identity proved, when done is
// true. After an error the context is unusable.
func (g *Context) Step(token []byte) (reply []byte, done bool, err error) {
	switch g.state {
	case stateNew:
		if len(token) != 0 {
			err = mutualError("a token before ours was sent")
			break
		}
		if reply, err = g.first(); err == nil {
			g.state = stateSent
			return reply, false, nil
		}
	case stateSent:
		if !g.spnego {
			if err = g.accept(token); err == nil {
				g.state = stateDone
				return nil, true, nil
			}
			break
		}
		if reply, done, err = g.negotiate(token); err == nil {
			g.state = stateMIC
			if done {
				g.state = stateDone
			}
			return reply, done, nil
		}
	case stateMIC:
		if err = g.complete(token); err == nil {
			g.state = stateDone
			return nil, true, nil
		}
	default:
		err = mutualError("a token after the context ended")
	}
	g.state = stateFailed
	return nil, false, err
}

// mechTypes is the list offered in SPNEGO, which its MIC protects.
func mechTypes() []byte { return sequence(oidKerberos) }

func gssFrame(oid, inner []byte) []byte { return application(0, append(slices.Clone(oid), inner...)) }

func (g *Context) first() ([]byte, error) {
	a := newAuthenticator(g.cred.Client, g.client.authTime())
	// RFC 4121 section 4.1.1: length of the channel bindings, the bindings
	// (none) and the flags, little-endian.
	sum := make([]byte, 24)
	sum[0] = 16
	binary.LittleEndian.PutUint32(sum[20:], gssFlags)
	a.sumType, a.checksum = checksumGSS, sum
	var err error
	if a.subkey, err = randomKey(g.cred.Key.Type); err != nil {
		return nil, err
	}
	seq := nonce() >> 1
	a.seq = &seq
	apReq, err := encodeAPReq(optMutualRequired, g.cred.Ticket, g.cred.Key, usageAPAuthenticator, a)
	if err != nil {
		return nil, err
	}
	g.sent, g.key, g.seqOut = a, a.subkey, uint64(seq)
	token := gssFrame(oidKerberos, append([]byte{tokAPReq >> 8, 0}, apReq...))
	if g.spnego {
		init := sequence(field(0, mechTypes()), field(2, octets(token)))
		token = gssFrame(oidSPNEGO, field(0, init))
	}
	return token, nil
}

// accept checks the server's answer to the AP request.
func (g *Context) accept(token []byte) error {
	body, err := expect(token, tagApplication)
	if err != nil {
		return mutualError("not a GSS-API token")
	}
	_, _, inner, err := next(body)
	oid := body[:len(body)-len(inner)]
	if err != nil || !bytes.Equal(oid, oidKerberos) && !bytes.Equal(oid, oidMSKrb5) || len(inner) < 2 {
		return mutualError("not a Kerberos token")
	}
	switch id, message := binary.BigEndian.Uint16(inner), inner[2:]; id {
	case tokAPRep:
		return g.apRep(message)
	case tokError:
		e, err := parseError(message)
		if err != nil {
			return mutualError("an unreadable error token")
		}
		if e.Code == codeTicketExpired {
			g.client.discard(g.cred.Server)
		}
		return fmt.Errorf("krb5: the server refused the ticket: %w", &e.KDCError)
	default:
		return mutualError("token type %#04x", id)
	}
}

func (g *Context) apRep(message []byte) error {
	sealed, err := parseAPRep(message)
	if err != nil || sealed.etype != g.cred.Key.Type {
		return mutualError("an unreadable reply")
	}
	plain, err := g.cred.Key.decrypt(usageAPRep, sealed.cipher)
	if err != nil {
		return mutualError("%w", err)
	}
	rep, err := parseEncAPRep(plain)
	if err != nil {
		return mutualError("%w", err)
	}
	// The echo of our timestamp shows that the reply was made for this
	// request by someone who could read the ticket.
	if !rep.ctime.Equal(g.sent.ctime) || rep.cusec != g.sent.cusec {
		return mutualError("the reply answers another request")
	}
	if rep.subkey != nil {
		if _, err := rep.subkey.profile(); err != nil {
			return mutualError("%w", err)
		}
		g.key, g.acceptorSubkey = *rep.subkey, true
	}
	g.seqIn = uint64(rep.seq)
	return nil
}

func negTokenResp(token []byte) (state int64, mech, response, mic []byte, err error) {
	body, err := expect(token, tagContext|1)
	if err != nil {
		return 0, nil, nil, nil, mutualError("not a negotiation reply")
	}
	r := parseRecord(body)
	state = -1
	if r.has(0) {
		state = r.number(0, tagEnumerated)
	}
	mech = r.f[1]
	if r.has(2) {
		response = r.octets(2)
	}
	if r.has(3) {
		mic = r.octets(3)
	}
	if r.err != nil {
		return 0, nil, nil, nil, mutualError("an unreadable negotiation reply")
	}
	return state, mech, response, mic, nil
}

// negotiate reads the server's SPNEGO answer (RFC 4178).
func (g *Context) negotiate(token []byte) (reply []byte, done bool, err error) {
	state, mech, response, mic, err := negTokenResp(token)
	if err != nil {
		return nil, false, err
	}
	if mech != nil && !bytes.Equal(mech, oidKerberos) && !bytes.Equal(mech, oidMSKrb5) {
		return nil, false, mutualError("the server chose a mechanism that was not offered")
	}
	if response == nil {
		if state == negReject {
			return nil, false, mutualError("the server rejected the negotiation")
		}
		return nil, false, mutualError("the server sent no proof of its identity")
	}
	if err := g.accept(response); err != nil {
		return nil, false, err
	}
	if state == negReject {
		return nil, false, mutualError("the server rejected the negotiation")
	}
	if mic != nil {
		if err := g.verify(mechTypes(), mic); err != nil {
			return nil, false, err
		}
	}
	if state == negCompleted {
		return nil, true, nil
	}
	ownMIC, err := g.mic(mechTypes())
	if err != nil {
		return nil, false, err
	}
	return field(1, sequence(field(3, octets(ownMIC)))), false, nil
}

func (g *Context) complete(token []byte) error {
	state, _, _, mic, err := negTokenResp(token)
	if err != nil {
		return err
	}
	if state != negCompleted {
		return mutualError("the negotiation was not completed")
	}
	if mic != nil {
		return g.verify(mechTypes(), mic)
	}
	return nil
}

var errNotDone = errors.New("krb5: the security context is not established")

func (g *Context) established() error {
	if g.state != stateDone {
		return errNotDone
	}
	return nil
}

func tokenHeader(id uint16, flags byte, seq uint64) []byte {
	h := []byte{byte(id >> 8), byte(id), flags, 0xff, 0, 0, 0, 0}
	if id == tokMIC {
		h = []byte{byte(id >> 8), byte(id), flags, 0xff, 0xff, 0xff, 0xff, 0xff}
	}
	return binary.BigEndian.AppendUint64(h, seq)
}

func (g *Context) sendFlags() byte {
	if g.acceptorSubkey {
		return flagAcceptorSubkey
	}
	return 0
}

// Wrap protects a message's integrity without encrypting it, as a Wrap token
// (RFC 4121 section 4.2.6.2).
func (g *Context) Wrap(message []byte) ([]byte, error) {
	if err := g.established(); err != nil {
		return nil, err
	}
	header := tokenHeader(tokWrap, g.sendFlags(), g.seqOut)
	sum, err := g.key.checksum(usageInitiatorSeal, append(slices.Clone(message), header...))
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(header[4:], uint16(len(sum)))
	g.seqOut++
	return append(append(header, message...), sum...), nil
}

// Seal encrypts a message and protects its integrity, as a Wrap token. SASL
// does not use it.
func (g *Context) Seal(message []byte) ([]byte, error) {
	if err := g.established(); err != nil {
		return nil, err
	}
	header := tokenHeader(tokWrap, g.sendFlags()|flagSealed, g.seqOut)
	sealed, err := g.key.encryptRandom(usageInitiatorSeal, append(slices.Clone(message), header...))
	if err != nil {
		return nil, err
	}
	g.seqOut++
	return append(header, sealed...), nil
}

// checkHeader verifies what both kinds of token say about their origin.
func (g *Context) checkHeader(token []byte, id uint16) error {
	if len(token) < 16 || binary.BigEndian.Uint16(token) != id || token[3] != 0xff {
		return mutualError("not the expected token")
	}
	// The direction flag stops our own tokens being sent back to us.
	if token[2]&flagAcceptor == 0 || (token[2]&flagAcceptorSubkey != 0) != g.acceptorSubkey {
		return mutualError("a token under the wrong key or direction")
	}
	if binary.BigEndian.Uint64(token[8:]) != g.seqIn {
		return mutualError("a token replayed or out of order")
	}
	return nil
}

// Unwrap checks a Wrap token from the server, whether it is encrypted or not,
// and returns the message. Tokens must arrive in order.
func (g *Context) Unwrap(token []byte) ([]byte, error) {
	if err := g.established(); err != nil {
		return nil, err
	}
	if err := g.checkHeader(token, tokWrap); err != nil {
		return nil, err
	}
	header := slices.Clone(token[:16])
	extra := int(binary.BigEndian.Uint16(header[4:]))
	body := token[16:]
	if len(body) == 0 {
		return nil, mutualError("an empty token")
	}
	// Undo the right rotation of RFC 4121 section 4.2.5.
	n := int(binary.BigEndian.Uint16(header[6:])) % len(body)
	body = append(slices.Clone(body[n:]), body[:n]...)
	header[6], header[7] = 0, 0
	var message []byte
	if header[2]&flagSealed != 0 {
		plain, err := g.key.decrypt(usageAcceptorSeal, body)
		if err != nil {
			return nil, mutualError("%w", err)
		}
		// The header is repeated inside the encryption, after the filler.
		if len(plain) < extra+16 || !bytes.Equal(plain[len(plain)-16:], header) {
			return nil, mutualError("an altered token header")
		}
		message = plain[:len(plain)-16-extra]
	} else {
		if extra != profiles[g.key.Type].macLen || extra > len(body) {
			return nil, mutualError("a checksum of the wrong length")
		}
		message = body[:len(body)-extra]
		header[4], header[5] = 0, 0
		sum, err := g.key.checksum(usageAcceptorSeal, append(slices.Clone(message), header...))
		if err != nil {
			return nil, err
		}
		if !hmac.Equal(sum, body[len(message):]) {
			return nil, mutualError("%w", ErrIntegrity)
		}
	}
	g.seqIn++
	return message, nil
}

// MIC returns a token that proves a message's integrity without carrying it
// (RFC 4121 section 4.2.6.1).
func (g *Context) MIC(message []byte) ([]byte, error) {
	if err := g.established(); err != nil {
		return nil, err
	}
	return g.mic(message)
}

func (g *Context) mic(message []byte) ([]byte, error) {
	header := tokenHeader(tokMIC, g.sendFlags(), g.seqOut)
	sum, err := g.key.checksum(usageInitiatorSign, append(slices.Clone(message), header...))
	if err != nil {
		return nil, err
	}
	g.seqOut++
	return append(header, sum...), nil
}

// VerifyMIC checks the server's MIC token for a message.
func (g *Context) VerifyMIC(message, token []byte) error {
	if err := g.established(); err != nil {
		return err
	}
	return g.verify(message, token)
}

func (g *Context) verify(message, token []byte) error {
	if err := g.checkHeader(token, tokMIC); err != nil {
		return err
	}
	sum, err := g.key.checksum(usageAcceptorSign, append(slices.Clone(message), token[:16]...))
	if err != nil {
		return err
	}
	if !hmac.Equal(sum, token[16:]) {
		return mutualError("%w", ErrIntegrity)
	}
	g.seqIn++
	return nil
}

func (c *Client) authTime() time.Time {
	c.lock <- struct{}{}
	defer func() { <-c.lock }()
	return c.freshTime()
}

// freshTime is the time for an authenticator, at least a microsecond after the
// last one. A server's reply proves itself by repeating it, so two that are
// equal, which a coarse clock gives, would let the reply to one answer the
// other (RFC 4120 section 5.5.1). The caller holds c.lock.
func (c *Client) freshTime() time.Time {
	now := c.now().Truncate(time.Microsecond)
	// A clock that was set back starts again.
	if d := c.stamp.Sub(now); d >= 0 && d < time.Second {
		now = c.stamp.Add(time.Microsecond)
	}
	c.stamp = now
	return now
}

func (c *Client) discard(server Principal) {
	c.lock <- struct{}{}
	defer func() { <-c.lock }()
	c.forget(server)
}
