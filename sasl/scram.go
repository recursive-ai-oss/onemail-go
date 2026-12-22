package sasl

import (
	"crypto"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"hash"
	"strconv"
	"strings"
)

// DefaultMaxIterations is the largest PBKDF2 iteration count a SCRAM server may
// ask for unless [WithMaxIterations] says otherwise.
const DefaultMaxIterations = 1 << 20

// SCRAMOption changes a SCRAM mechanism.
type SCRAMOption func(*scram)

// WithChannelBinding binds the exchange to the TLS session and makes the
// mechanism its -PLUS form (RFC 5802 section 6). See [TLSServerEndPoint] and
// [TLSExporter].
func WithChannelBinding(b ChannelBinding) SCRAMOption {
	return func(m *scram) { m.binding = &b }
}

// Rebind returns the mechanism to try once more after a server refused a -PLUS
// one before answering its first message, which is how a server that does not
// take the type of channel binding answers. Nothing derived from the password
// has been sent at that point. Only mechanisms from [Select] on a session that
// can export keying material have another binding to offer: they start with
// tls-server-end-point, and the result here uses tls-exporter (RFC 9266). The
// protocol clients call it themselves.
func Rebind(m Mechanism) (Mechanism, bool) {
	s, ok := m.(*scram)
	if !ok || s.other == nil || s.step != 0 {
		return nil, false
	}
	next := *s
	next.binding, next.other = s.other, nil
	return &next, true
}

func withOtherBinding(b ChannelBinding) SCRAMOption { return func(m *scram) { m.other = &b } }

// WithBindingNotOffered tells the server that the client could have bound the
// exchange to the TLS session but saw no -PLUS mechanism offered, so that a
// server can tell when someone removed the offer (RFC 5802 section 6).
func WithBindingNotOffered() SCRAMOption { return func(m *scram) { m.unused = true } }

// WithNonce sets the client's nonce instead of a random one. It must be
// printable ASCII without commas, and must never be used twice: it is for tests
// and for callers with their own source of randomness.
func WithNonce(nonce string) SCRAMOption { return func(m *scram) { m.fixedNonce = nonce } }

// WithMaxIterations sets the largest iteration count accepted from the server,
// which bounds the work it can demand. Zero keeps [DefaultMaxIterations]; a
// negative value removes the limit.
func WithMaxIterations(n int) SCRAMOption { return func(m *scram) { m.maxIterations = n } }

// SCRAMSHA1 returns SCRAM-SHA-1 (RFC 5802), or SCRAM-SHA-1-PLUS with
// [WithChannelBinding]. See [SCRAMSHA256].
func SCRAMSHA1(authzid, username, password string, opts ...SCRAMOption) Mechanism {
	return newSCRAM("SCRAM-SHA-1", crypto.SHA1, sha1.New, authzid, username, password, opts)
}

// SCRAMSHA256 returns SCRAM-SHA-256 (RFC 7677), or SCRAM-SHA-256-PLUS with
// [WithChannelBinding]. The password does not cross the wire and the server
// has to prove that it knows it, so the mechanism may run without encryption.
// Name and password are prepared with SASLprep (RFC 4013).
func SCRAMSHA256(authzid, username, password string, opts ...SCRAMOption) Mechanism {
	return newSCRAM("SCRAM-SHA-256", crypto.SHA256, sha256.New, authzid, username, password, opts)
}

func newSCRAM(name string, h crypto.Hash, newHash func() hash.Hash, authzid, username, password string, opts []SCRAMOption) *scram {
	m := &scram{name: name, hash: h, newHash: newHash, authzid: authzid, username: username, password: password}
	for _, o := range opts {
		o(m)
	}
	if m.binding != nil {
		m.name += "-PLUS"
	}
	if m.maxIterations == 0 {
		m.maxIterations = DefaultMaxIterations
	}
	return m
}

type scram struct {
	name                        string
	hash                        crypto.Hash
	newHash                     func() hash.Hash
	authzid, username, password string
	binding, other              *ChannelBinding
	unused                      bool
	fixedNonce                  string
	maxIterations               int

	step             int
	nonce, gs2, bare string
	prepared         string
	serverSignature  []byte
}

func (m *scram) Info() Info { return Info{Name: m.name, Cleartext: true} }

func (m *scram) Start() ([]byte, error) {
	m.step, m.serverSignature = 0, nil
	user, err := saslPrep(m.username)
	if err != nil || user == "" {
		return nil, ErrCredentials
	}
	if m.prepared, err = saslPrep(m.password); err != nil {
		return nil, err
	}
	if err := check("\x00", m.authzid); err != nil {
		return nil, err
	}
	m.nonce = m.fixedNonce
	if m.nonce == "" {
		var b [18]byte
		rand.Read(b[:])
		m.nonce = base64.StdEncoding.EncodeToString(b[:])
	}
	for i := 0; i < len(m.nonce); i++ {
		if c := m.nonce[i]; c <= ' ' || c >= 0x7f || c == ',' {
			return nil, ErrCredentials
		}
	}
	switch {
	case m.binding != nil:
		if err := check("\x00,=", m.binding.Type); err != nil {
			return nil, err
		}
		m.gs2 = "p=" + m.binding.Type + ","
	case m.unused:
		m.gs2 = "y,"
	default:
		m.gs2 = "n,"
	}
	if m.authzid != "" {
		m.gs2 += "a=" + saslName(m.authzid)
	}
	m.gs2 += ","
	m.bare = "n=" + saslName(user) + ",r=" + m.nonce
	return []byte(m.gs2 + m.bare), nil
}

func (m *scram) Next(challenge []byte) ([]byte, error) {
	m.step++
	switch m.step {
	case 1:
		return m.proof(string(challenge))
	case 2:
		return m.verify(string(challenge))
	}
	return nil, exchangeError(m.name, "unexpected challenge")
}

// proof answers the server's first message.
func (m *scram) proof(serverFirst string) ([]byte, error) {
	if m.bare == "" {
		return nil, exchangeError(m.name, "not started")
	}
	fields := strings.Split(serverFirst, ",")
	// A first field "m=" is a mandatory extension, which must fail the
	// exchange (RFC 5802 section 5.1).
	if len(fields) < 3 || !strings.HasPrefix(fields[0], "r=") ||
		!strings.HasPrefix(fields[1], "s=") || !strings.HasPrefix(fields[2], "i=") {
		return nil, exchangeError(m.name, "malformed server message")
	}
	nonce := fields[0][2:]
	if len(nonce) <= len(m.nonce) || !strings.HasPrefix(nonce, m.nonce) {
		return nil, exchangeError(m.name, "the server did not extend the client's nonce")
	}
	salt, err := base64.StdEncoding.Strict().DecodeString(fields[1][2:])
	if err != nil || len(salt) == 0 {
		return nil, exchangeError(m.name, "bad salt")
	}
	count := fields[2][2:]
	iterations, err := strconv.ParseUint(count, 10, 31)
	if err != nil || count[0] == '0' {
		return nil, exchangeError(m.name, "bad iteration count")
	}
	if m.maxIterations > 0 && iterations > uint64(m.maxIterations) {
		return nil, exchangeError(m.name, "the server asks for %d iterations, over the limit of %d", iterations, m.maxIterations)
	}
	salted, err := pbkdf2.Key(m.newHash, m.prepared, salt, int(iterations), m.hash.Size())
	if err != nil {
		return nil, exchangeError(m.name, "%v", err)
	}
	binding := []byte(m.gs2)
	if m.binding != nil {
		binding = append(binding, m.binding.Data...)
	}
	final := "c=" + base64.StdEncoding.EncodeToString(binding) + ",r=" + nonce
	auth := []byte(m.bare + "," + serverFirst + "," + final)

	clientKey := m.mac(salted, []byte("Client Key"))
	h := m.newHash()
	h.Write(clientKey)
	proof := m.mac(h.Sum(nil), auth)
	subtle.XORBytes(proof, proof, clientKey)
	m.serverSignature = m.mac(m.mac(salted, []byte("Server Key")), auth)
	return []byte(final + ",p=" + base64.StdEncoding.EncodeToString(proof)), nil
}

func (m *scram) mac(key, data []byte) []byte {
	h := hmac.New(m.newHash, key)
	h.Write(data)
	return h.Sum(nil)
}

// verify checks the server's proof.
func (m *scram) verify(serverFinal string) ([]byte, error) {
	expected := m.serverSignature
	m.serverSignature = nil // kept only once the server's proof is checked
	first, _, _ := strings.Cut(serverFinal, ",")
	if e, ok := strings.CutPrefix(first, "e="); ok {
		return nil, exchangeError(m.name, "the server reports %q", e)
	}
	v, ok := strings.CutPrefix(first, "v=")
	got, err := base64.StdEncoding.DecodeString(v)
	if !ok || err != nil || expected == nil || !hmac.Equal(got, expected) {
		return nil, exchangeError(m.name, "the server did not prove that it knows the password")
	}
	m.serverSignature = expected
	return []byte{}, nil
}

// Done fails when the server reports success without having sent its proof.
func (m *scram) Done() error {
	if m.step < 2 || m.serverSignature == nil {
		return exchangeError(m.name, "success before the server proved that it knows the password")
	}
	return nil
}
