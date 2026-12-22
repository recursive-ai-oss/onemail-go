package dkim

import (
	"context"
	"crypto"
	"strconv"
	"strings"
)

// Sealer adds ARC sets (RFC 8617 section 5.1).
type Sealer struct{ signer Signer }

// NewSealer returns a sealer for the key published at
// selector._domainkey.domain. It takes the options of NewSigner; identity, body
// length and lifetime do not apply to ARC and are refused.
func NewSealer(domain, selector string, key crypto.Signer, opts ...SignOption) (*Sealer, error) {
	s, err := NewSigner(domain, selector, key, opts...)
	if err != nil {
		return nil, err
	}
	if s.identity != "" || s.bodyLength || s.lifetime != 0 {
		return nil, signingError("ARC has no identity, body length or lifetime")
	}
	return &Sealer{*s}, nil
}

// Sealed is the outcome of Seal.
type Sealed struct {
	// Sealed is false when no set may be added: the chain already says fail, or
	// has 50 sets.
	Sealed bool
	// Instance is the new set's, 0 when none was added.
	Instance int
	// ChainStatus is what the new seal states as cv=.
	ChainStatus ChainStatus
	// Message is the message with the new fields on top, or as it was.
	Message []byte
	// Seal, MessageSignature and AuthenticationResults are the added fields,
	// line endings included.
	Seal, MessageSignature, AuthenticationResults string
}

// Seal adds an ARC set recording authResults, the value of an
// Authentication-Results field without line breaks, such as
// "mx.example.org; spf=pass".
//
// status is the chain's status as found when the message arrived, before it was
// changed; it is written into the seal as given, because the changed message
// cannot confirm it. With "" the sealer validates msg itself, using opts, which
// is right only when nothing changed since arrival.
func (s *Sealer) Seal(ctx context.Context, msg []byte, authResults string, status ChainStatus, opts ...Option) (Sealed, error) {
	out := Sealed{Message: msg}
	if authResults == "" || len(authResults) > 65536 || strings.ContainsFunc(authResults, func(c rune) bool { return c < 0x20 && c != '\t' || c == 0x7F }) {
		return out, signingError("authentication results are empty, too long or hold control characters")
	}
	m, _ := splitMessage(msg, -1)
	if len(m.byName["from"]) == 0 {
		return out, signingError("the message has no From field")
	}
	highest, count, failed := 0, 0, false
	for kind, name := range arcNames {
		count = max(count, len(m.byName[name]))
		if count > maxSets {
			break
		}
		for _, at := range m.byName[name] {
			n, tags, _, ok, _ := instanceOf(m, at, kind)
			if !ok {
				continue
			}
			if n > highest {
				highest, failed = n, false
			}
			if kind == 0 && n == highest {
				cv, _ := tags.Get("cv")
				failed = failed || cv == "fail"
			}
		}
	}
	switch status {
	case "", ChainNone, ChainPass, ChainFail:
	default:
		return out, signingError("unknown chain status %q", status)
	}
	switch {
	case count == 0:
		if status == ChainPass || status == ChainFail {
			return out, signingError("the message has no chain to be %q", status)
		}
		status = ChainNone
	case failed || highest >= maxSets || count >= maxSets:
		out.ChainStatus = ChainFail
		return out, nil
	case status == ChainNone:
		return out, signingError("the message already has a chain")
	case status == "":
		c := newConfig(opts)
		if c.noValidation {
			return out, signingError("the chain's status is neither given nor to be found")
		}
		limited, ok := splitMessage(msg, c.limits.MaxHeaderFields)
		status = verifyChain(ctx, c, limited, ok).Status
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if status == ChainNone {
			status = ChainFail
		}
	}
	n := highest + 1
	eol := m.eol()

	aar := folder{eol: eol}
	aar.start("ARC-Authentication-Results:")
	aar.tag("i=" + strconv.Itoa(n))
	for i, part := range strings.SplitAfter(authResults, "; ") {
		part = strings.TrimSuffix(part, " ")
		// A line may not exceed 998 bytes (RFC 5322 section 2.1.1).
		if len(part) > 960 {
			return out, signingError("a result of the authentication results is too long for one line")
		}
		if i == 0 || aar.line+1+len(part) <= 77 || part == "" || part[0] == ' ' || part[0] == '\t' {
			aar.b = append(append(aar.b, ' '), part...)
			aar.line += 1 + len(part)
		} else {
			aar.piece(" ", part)
		}
	}
	results := append(aar.b, eol...)

	headers := s.signer.headers
	if headers == nil {
		headers = append(DefaultHeaders(), "DKIM-Signature")
	}
	var wanted []string
	for _, h := range headers {
		if l := lower(h); l != "authentication-results" && !strings.HasPrefix(l, "arc-") {
			wanted = append(wanted, h)
		}
	}
	signature, err := s.signer.messageSignature(m, wanted, "", n)
	if err != nil {
		return out, err
	}

	// The seal covers every set in instance order, or only the new one when the
	// chain has failed (RFC 8617 section 5.1.2).
	added := append(append(append([]byte(nil), signature...), results...), msg...)
	sm, _ := splitMessage(added, -1)
	var picked []int
	newResults, newSignature := -1, -1
	var earlier [maxSets][3]int
	for kind, name := range [...]string{arcNames[2], arcNames[1], arcNames[0]} {
		for _, at := range sm.byName[name] {
			i, _, _, ok, _ := instanceOf(sm, at, 2-kind)
			switch {
			case !ok:
			case i == n && kind == 0 && newResults < 0:
				newResults = at
			case i == n && kind == 1 && newSignature < 0:
				newSignature = at
			case i < n && earlier[i][kind] == 0:
				earlier[i][kind] = at + 1
			}
		}
	}
	if status != ChainFail {
		for i := 1; i < n; i++ {
			for _, at := range earlier[i] {
				if at > 0 {
					picked = append(picked, at-1)
				}
			}
		}
	}
	picked = append(picked, newResults, newSignature)

	seal := folder{eol: eol}
	seal.start("ARC-Seal:")
	seal.tag("i=" + strconv.Itoa(n))
	seal.tag("a=" + string(s.signer.algorithm))
	if !s.signer.noTimestamp {
		seal.tag("t=" + strconv.FormatInt(s.signer.now().Unix(), 10))
	}
	seal.tag("cv=" + string(status))
	seal.tag("d=" + s.signer.domain)
	seal.tag("s=" + s.signer.selector)
	field, err := seal.sign(&s.signer, func(own []byte) []byte {
		return signatureHash(sm, crypto.SHA256, picked, own, Relaxed)
	})
	if err != nil {
		return out, err
	}
	return Sealed{
		Sealed: true, Instance: n, ChainStatus: status,
		Message:          append(append([]byte(nil), field...), added...),
		Seal:             string(field),
		MessageSignature: string(signature), AuthenticationResults: string(results),
	}, nil
}
