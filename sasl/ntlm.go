package sasl

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"strings"
	"time"
	"unicode/utf16"
)

// NTLMOption changes an NTLM mechanism.
type NTLMOption func(*ntlm)

// WithWorkstation sets the name of the client's machine. None is sent by
// default.
func WithWorkstation(name string) NTLMOption { return func(m *ntlm) { m.workstation = name } }

// WithClientChallenge sets the eight random bytes of the response. They must
// never be used twice; this is for tests.
func WithClientChallenge(c [8]byte) NTLMOption { return func(m *ntlm) { m.challenge = &c } }

// WithTime sets the time put in the response when the server sends none. The
// default is now.
func WithTime(t time.Time) NTLMOption { return func(m *ntlm) { m.time = &t } }

// NTLM returns the NTLM mechanism (MS-NLMP), with NTLMv2 responses only: LM and
// NTLMv1 are never sent, and no signing or sealing is negotiated. When domain is
// empty and username has the form `DOMAIN\user`, it is split. It is a
// [Info.Legacy] mechanism that needs encryption.
func NTLM(domain, username, password string, opts ...NTLMOption) Mechanism {
	if domain == "" {
		if d, u, ok := strings.Cut(username, `\`); ok {
			domain, username = d, u
		}
	}
	m := &ntlm{domain: domain, username: username, password: password}
	for _, o := range opts {
		o(m)
	}
	return m
}

type ntlm struct {
	domain, username, password, workstation string
	challenge                               *[8]byte
	time                                    *time.Time
	negotiate                               []byte
	done                                    bool
}

const (
	ntlmSignature = "NTLMSSP\x00"
	// Unicode, OEM, request target, NTLM, always sign, extended session
	// security, 128-bit and 56-bit keys (MS-NLMP section 2.2.2.5).
	ntlmFlags           = 0xa0088207
	ntlmUnicode         = 0x00000001
	ntlmTargetInfo      = 0x00800000
	ntlmMaxMessage      = 1 << 16
	ntlmFlagsPairID     = 6
	ntlmTimestampPairID = 7
)

func (*ntlm) Info() Info { return Info{Name: "NTLM", Legacy: true} }

func (m *ntlm) Start() ([]byte, error) {
	m.done = false
	for _, s := range []string{m.domain, m.username, m.workstation} {
		if len(s) > 1024 || check("\x00", s) != nil {
			return nil, ErrCredentials
		}
	}
	msg := make([]byte, 32)
	copy(msg, ntlmSignature)
	binary.LittleEndian.PutUint32(msg[8:], 1)
	binary.LittleEndian.PutUint32(msg[12:], ntlmFlags)
	m.negotiate = msg
	return msg, nil
}

// field returns the payload that the descriptor at offset at of msg points to.
func field(msg []byte, at int) ([]byte, bool) {
	n := int(binary.LittleEndian.Uint16(msg[at:]))
	offset := binary.LittleEndian.Uint32(msg[at+4:])
	if n == 0 {
		return nil, true
	}
	if uint64(offset)+uint64(n) > uint64(len(msg)) {
		return nil, false
	}
	return msg[offset : int(offset)+n], true
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

func hmacMD5(key []byte, data ...[]byte) []byte {
	h := hmac.New(md5.New, key)
	for _, d := range data {
		h.Write(d)
	}
	return h.Sum(nil)
}

// filetime counts 100 nanosecond intervals since 1601.
func filetime(t time.Time) uint64 {
	return uint64(t.Unix()+11644473600)*10_000_000 + uint64(t.Nanosecond()/100)
}

// Next answers the CHALLENGE_MESSAGE with an AUTHENTICATE_MESSAGE.
func (m *ntlm) Next(challenge []byte) ([]byte, error) {
	bad := func(what string) ([]byte, error) { return nil, exchangeError("NTLM", "%s", what) }
	if m.done || m.negotiate == nil {
		return bad("unexpected challenge")
	}
	if len(challenge) < 32 || len(challenge) > ntlmMaxMessage ||
		string(challenge[:8]) != ntlmSignature || binary.LittleEndian.Uint32(challenge[8:]) != 2 {
		return bad("not a challenge message")
	}
	flags := binary.LittleEndian.Uint32(challenge[20:])
	if flags&ntlmUnicode == 0 {
		return bad("the server does not take Unicode")
	}
	if _, ok := field(challenge, 12); !ok {
		return bad("target name outside the message")
	}
	var info []byte
	if flags&ntlmTargetInfo != 0 {
		var ok bool
		if len(challenge) < 48 {
			return bad("truncated challenge message")
		}
		if info, ok = field(challenge, 40); !ok {
			return bad("target information outside the message")
		}
	}

	// Copy the server's attribute pairs, noting its timestamp.
	var pairs []byte
	var stamp []byte
	for len(info) > 0 {
		if len(info) < 4 {
			return bad("truncated target information")
		}
		id, n := binary.LittleEndian.Uint16(info), int(binary.LittleEndian.Uint16(info[2:]))
		if id == 0 {
			break
		}
		if len(info) < 4+n {
			return bad("truncated target information")
		}
		if id == ntlmTimestampPairID && n == 8 {
			stamp = info[4:12]
		}
		if id != ntlmFlagsPairID {
			pairs = append(pairs, info[:4+n]...)
		}
		info = info[4+n:]
	}
	mic := stamp != nil
	if mic {
		// Says that the message carries an integrity code.
		pairs = append(pairs, ntlmFlagsPairID, 0, 4, 0, 2, 0, 0, 0)
	}
	pairs = append(pairs, 0, 0, 0, 0)

	var client [8]byte
	if m.challenge != nil {
		client = *m.challenge
	} else {
		rand.Read(client[:])
	}
	at := stamp
	if at == nil {
		t := time.Now()
		if m.time != nil {
			t = *m.time
		}
		at = binary.LittleEndian.AppendUint64(nil, filetime(t))
	}

	server := challenge[24:32]
	ntHash := MD4(utf16le(m.password))
	key := hmacMD5(ntHash[:], utf16le(strings.ToUpper(m.username)+m.domain))
	temp := []byte{1, 1, 0, 0, 0, 0, 0, 0}
	temp = append(temp, at...)
	temp = append(temp, client[:]...)
	temp = append(temp, 0, 0, 0, 0)
	temp = append(temp, pairs...)
	temp = append(temp, 0, 0, 0, 0)
	proof := hmacMD5(key, server, temp)
	nt := append(append([]byte{}, proof...), temp...)
	// With a server timestamp the LMv2 response is left zero (MS-NLMP section
	// 3.1.5.1.2).
	lm := make([]byte, 24)
	if !mic {
		copy(lm, hmacMD5(key, server, client[:]))
		copy(lm[16:], client[:])
	}

	const header = 88
	msg := make([]byte, header)
	copy(msg, ntlmSignature)
	binary.LittleEndian.PutUint32(msg[8:], 3)
	for _, f := range []struct {
		at    int
		value []byte
	}{
		{28, utf16le(m.domain)}, {36, utf16le(m.username)}, {44, utf16le(m.workstation)},
		{12, lm}, {20, nt}, {52, nil},
	} {
		if len(f.value) > 0xffff {
			return bad("response too long")
		}
		binary.LittleEndian.PutUint16(msg[f.at:], uint16(len(f.value)))
		binary.LittleEndian.PutUint16(msg[f.at+2:], uint16(len(f.value)))
		binary.LittleEndian.PutUint32(msg[f.at+4:], uint32(len(msg)))
		msg = append(msg, f.value...)
	}
	binary.LittleEndian.PutUint32(msg[60:], flags&ntlmFlags&^0x00000002|ntlmUnicode)
	if mic {
		// Without key exchange the session key is that of the response
		// (MS-NLMP section 3.3.2).
		session := hmacMD5(key, proof)
		copy(msg[72:88], hmacMD5(session, m.negotiate, challenge, msg))
	}
	m.done = true
	return msg, nil
}

func (m *ntlm) Done() error {
	if !m.done {
		return exchangeError("NTLM", "success before the challenge")
	}
	return nil
}
