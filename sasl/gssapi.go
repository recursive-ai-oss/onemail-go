package sasl

import "bytes"

// GSSTarget says what a security context is for.
type GSSTarget struct {
	// Service and Host name the server, as in "smtp" and "mail.example.com".
	Service, Host string
	// SPNEGO asks for negotiation tokens (RFC 4178), as GSS-SPNEGO carries
	// them, instead of the Kerberos mechanism's own.
	SPNEGO bool
}

// GSSSource makes GSS-API security contexts. The caller supplies it: a Kerberos
// library (package sasl/krb5 is one, and its NewFromDefaultCache is the
// current user's ticket), or the operating system's security
// interface.
type GSSSource interface {
	NewContext(target GSSTarget) (GSSContext, error)
}

// GSSContext is the client's side of one security context (RFC 2743).
type GSSContext interface {
	// Step takes the server's token, nil at first, and returns the token to
	// send, which may be empty. done reports that the context is established.
	Step(token []byte) (reply []byte, done bool, err error)
	// Wrap protects a message's integrity, without encrypting it.
	Wrap(message []byte) ([]byte, error)
	// Unwrap checks and removes that protection.
	Unwrap(token []byte) ([]byte, error)
}

// GSSAPI returns the GSSAPI mechanism (RFC 4752), with a context from source.
// authzid is the identity to act as, "" for the context's own. No security
// layer is negotiated: use TLS to protect the session.
func GSSAPI(source GSSSource, service, host, authzid string) Mechanism {
	return &gss{name: "GSSAPI", source: source, target: GSSTarget{Service: service, Host: host}, authzid: authzid}
}

// GSSSPNEGO returns the GSS-SPNEGO mechanism, which carries the context's
// negotiation tokens unchanged. When the server then offers security layers, as
// GSSAPI servers do, none is chosen.
func GSSSPNEGO(source GSSSource, service, host string) Mechanism {
	return &gss{name: "GSS-SPNEGO", source: source, target: GSSTarget{Service: service, Host: host, SPNEGO: true}}
}

type gss struct {
	name    string
	source  GSSSource
	target  GSSTarget
	authzid string

	context  GSSContext
	complete bool
	waited   bool // an empty response has followed completion
	layered  bool // the security layer has been agreed
}

// Info reports a mechanism that sends no secret, and so may run without
// encryption.
func (m *gss) Info() Info { return Info{Name: m.name, Cleartext: true} }

func (m *gss) Start() ([]byte, error) {
	m.context, m.complete, m.waited, m.layered = nil, false, false, false
	if err := check("\x00", m.authzid); err != nil {
		return nil, err
	}
	if m.source == nil {
		return nil, exchangeError(m.name, "no source of security contexts")
	}
	c, err := m.source.NewContext(m.target)
	if err != nil {
		return nil, exchangeError(m.name, "%w", err)
	}
	m.context = c
	return m.step(nil)
}

func (m *gss) step(token []byte) ([]byte, error) {
	out, done, err := m.context.Step(token)
	if err != nil {
		return nil, exchangeError(m.name, "%w", err)
	}
	m.complete = done
	if out == nil {
		out = []byte{}
	}
	return out, nil
}

func (m *gss) Next(challenge []byte) ([]byte, error) {
	if m.context == nil || m.layered {
		return nil, exchangeError(m.name, "unexpected challenge")
	}
	if !m.complete {
		return m.step(challenge)
	}
	// GSS-SPNEGO has no registered specification: some servers report success
	// once the context is established, others go on with the security layer
	// exchange of GSSAPI. Only an offer that passes the context's integrity
	// check is answered.
	offer, err := m.context.Unwrap(bytes.Clone(challenge))
	if err == nil && len(offer) == 4 {
		// RFC 4752 section 3.1: the first octet lists the layers offered,
		// 1 meaning none; the reply chooses none, with a size of zero.
		if offer[0]&1 == 0 {
			return nil, exchangeError(m.name, "the server requires a security layer")
		}
		reply, err := m.context.Wrap(append([]byte{1, 0, 0, 0}, m.authzid...))
		if err != nil {
			return nil, exchangeError(m.name, "%w", err)
		}
		m.layered = true
		return reply, nil
	}
	if m.target.SPNEGO {
		return nil, exchangeError(m.name, "challenge after the context was established")
	}
	// A server's last context token can follow the client's completion; it
	// is answered with nothing.
	if !m.waited {
		m.waited = true
		return []byte{}, nil
	}
	if err != nil {
		return nil, exchangeError(m.name, "%w", err)
	}
	return nil, exchangeError(m.name, "the security layer offer is not four octets")
}

func (m *gss) Done() error {
	if m.context == nil || !m.complete || !m.target.SPNEGO && !m.layered {
		return exchangeError(m.name, "success before the exchange was complete")
	}
	return nil
}
