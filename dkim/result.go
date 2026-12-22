package dkim

import (
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
)

// Status is the outcome of a signature (RFC 8601 section 2.7.1).
type Status string

// The statuses.
const (
	StatusPass      Status = "pass"
	StatusFail      Status = "fail"      // usable but wrong or refused
	StatusNeutral   Status = "neutral"   // the signature itself is unusable
	StatusTempError Status = "temperror" // the key lookup failed for now
	StatusPermError Status = "permerror" // no usable key
)

// Reason says why a signature did not pass.
type Reason string

// The reasons. ReasonNone goes with a pass.
const (
	ReasonNone                        Reason = "none"
	ReasonMalformedSignature          Reason = "malformed-signature"
	ReasonDuplicateTag                Reason = "duplicate-tag"
	ReasonMissingTag                  Reason = "missing-tag"
	ReasonUnsupportedVersion          Reason = "unsupported-version"
	ReasonUnsupportedAlgorithm        Reason = "unsupported-algorithm"
	ReasonUnsupportedCanonicalization Reason = "unsupported-canonicalization"
	ReasonUnsupportedQueryMethod      Reason = "unsupported-query-method"
	ReasonInvalidTagValue             Reason = "invalid-tag-value"
	ReasonFromNotSigned               Reason = "from-not-signed"
	ReasonIdentityNotInDomain         Reason = "identity-not-in-domain"
	ReasonStrictIdentityMismatch      Reason = "strict-identity-mismatch"
	ReasonInvalidDomain               Reason = "invalid-domain"
	ReasonDNSTemporaryFailure         Reason = "dns-temporary-failure"
	ReasonKeyNotFound                 Reason = "key-not-found"
	ReasonKeyRecordInvalid            Reason = "key-record-invalid"
	ReasonKeyRevoked                  Reason = "key-revoked"
	ReasonKeyTooWeak                  Reason = "key-too-weak"
	ReasonKeyAlgorithmMismatch        Reason = "key-algorithm-mismatch"
	ReasonServiceTypeMismatch         Reason = "service-type-mismatch"
	ReasonBodyHashMismatch            Reason = "body-hash-mismatch"
	ReasonSignatureMismatch           Reason = "signature-mismatch"
	ReasonBodyLengthExceedsBody       Reason = "body-length-exceeds-body"
	ReasonBodyLengthLimited           Reason = "body-length-limited"
	ReasonUnsignedFromHeader          Reason = "unsigned-from-header"
	ReasonExpired                     Reason = "expired"
	ReasonSHA1Refused                 Reason = "sha1-refused"
	ReasonTooManySignatures           Reason = "too-many-signatures"
	ReasonTooManyHeaders              Reason = "too-many-headers"
	ReasonForbiddenHeader             Reason = "forbidden-header"
)

// Algorithm is a signature algorithm, the a= tag.
type Algorithm string

// The algorithms. RSASHA1 is verified only when allowed and never used to sign
// (RFC 8301).
const (
	RSASHA256     Algorithm = "rsa-sha256"
	RSASHA1       Algorithm = "rsa-sha1"
	Ed25519SHA256 Algorithm = "ed25519-sha256"
)

// Timing places a signature's t= and x= against the clock.
type Timing string

// The timings.
const (
	TimeValid       Timing = "valid"
	TimeNotYetValid Timing = "not-yet-valid"
	TimeExpired     Timing = "expired"
)

// Warning is a weakness noted on a signature, whether or not it passes.
type Warning uint16

// The warnings.
const (
	WarnWeakAlgorithm           Warning = 1 << iota // rsa-sha1
	WarnWeakKey                                     // RSA under 2048 bits
	WarnTestingKey                                  // the key record has t=y
	WarnBodyLengthLimit                             // l= is used
	WarnSignedInFuture                              // t= is ahead of the clock
	WarnNoExpiry                                    // no x=
	WarnUnsignedHeaderInstances                     // a signed name occurs more often than listed
)

var warningNames = [...]string{"weak-algorithm", "weak-key", "testing-key", "body-length-limit",
	"signed-in-future", "no-expiry", "unsigned-header-instances"}

// Has reports whether every warning in v is set.
func (w Warning) Has(v Warning) bool { return w&v == v }

// Names returns the set warnings as words.
func (w Warning) Names() []string {
	var out []string
	for i, n := range warningNames {
		if w&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

// String joins Names with "|".
func (w Warning) String() string { return strings.Join(w.Names(), "|") }

// Result is the outcome of one DKIM-Signature, ARC-Message-Signature or
// ARC-Seal field. Fields that were not reached keep their zero value.
type Result struct {
	Status Status
	Reason Reason
	// Detail says more about a failure; "" on a pass.
	Detail string
	// Domain, Selector and Identity are d=, s= and i=, untrusted text as
	// written. Identity is "" when there is no i=.
	Domain, Selector, Identity string
	// HeaderName is the signature field's name and Index its position among
	// the fields of that name, from 0.
	HeaderName string
	Index      int
	// Instance is the ARC instance, 0 for DKIM.
	Instance  int
	Algorithm Algorithm
	// KeyBits is the size of the key that was tried.
	KeyBits                                      int
	HeaderCanonicalization, BodyCanonicalization Canonicalization
	// SignedHeaders is h= as written. OversignedHeaders are names listed more
	// often than the message has them, and UnsignedHeaders names the message
	// has more often than listed; both in lower case.
	SignedHeaders, OversignedHeaders, UnsignedHeaders []string
	// Header is the signature field, CoveredHeaders the fields hashed, in
	// hashing order, and CoveredBody the body bytes hashed.
	Header         item.Range
	CoveredHeaders []item.Range
	CoveredBody    item.Range
	// BodyBytes is the number of canonical body bytes hashed.
	BodyBytes int64
	// BodyLength is l=, or -1 when there is none.
	BodyLength int64
	// UnsignedContent reports body content after what l= covers.
	UnsignedContent bool
	// SignedAt and Expires are t= and x=, zero when absent.
	SignedAt, Expires time.Time
	Timing            Timing
	Warnings          Warning
	// Hint is the start of b= (RFC 6008), to tell signatures apart.
	Hint string
}

// Pass reports whether the signature verified and nothing in the policy refused
// it. A pass says that Domain signed the covered bytes; whether Domain may
// speak for the message's author is for the caller, see Alignment.
func (r Result) Pass() bool { return r.Status == StatusPass }

// Alignment relates a signing domain to an address.
type Alignment string

// The alignments.
const (
	AlignNone          Alignment = "none"
	AlignExact         Alignment = "exact"
	AlignParentOrChild Alignment = "parent-or-child"
)

// Alignment compares Domain with the domain of fromAddress. It ignores Status,
// applies no policy and knows no public suffix list, so sibling subdomains are
// AlignNone.
func (r Result) Alignment(fromAddress string) Alignment {
	i := strings.LastIndexByte(fromAddress, '@')
	if i < 0 {
		return AlignNone
	}
	from := lower(strings.TrimSuffix(fromAddress[i+1:], "."))
	d := lower(r.Domain)
	switch {
	case from == "" || d == "":
		return AlignNone
	case from == d:
		return AlignExact
	case strings.HasSuffix(from, "."+d) || strings.HasSuffix(d, "."+from):
		return AlignParentOrChild
	}
	return AlignNone
}

// AuthResult returns the signature as an RFC 8601 method result. Values from the
// message that could not be written safely are left out.
func (r Result) AuthResult() eml.AuthResult {
	a := eml.AuthResult{Method: "dkim", Result: string(r.Status)}
	if r.Status != StatusPass {
		a.Reason = string(r.Reason)
	}
	add := func(name, value string) {
		if value != "" && len(value) <= 256 && !strings.ContainsFunc(value, func(c rune) bool { return c < 0x20 || c == 0x7F }) {
			a.Properties = append(a.Properties, eml.AuthProperty{Type: "header", Name: name, Value: value})
		}
	}
	add("d", r.Domain)
	add("i", r.Identity)
	add("s", r.Selector)
	add("a", string(r.Algorithm))
	add("b", r.Hint)
	return a
}

// String returns the method result as Authentication-Results writes it, such as
// "dkim=pass header.d=example.com".
func (r Result) String() string { return methodString(r.AuthResult()) }

func methodString(a eml.AuthResult) string {
	s, err := eml.AuthenticationResults{AuthServID: "x", Results: []eml.AuthResult{a}}.Format()
	if err != nil {
		return a.Method + "=" + strconv.Quote(a.Result)
	}
	return strings.TrimPrefix(s, "x; ")
}

// AuthResults returns the method results for an Authentication-Results field:
// one per signature, or "dkim=none" when there is none.
func AuthResults(results []Result) []eml.AuthResult {
	if len(results) == 0 {
		return []eml.AuthResult{{Method: "dkim", Result: "none"}}
	}
	out := make([]eml.AuthResult, len(results))
	for i, r := range results {
		out[i] = r.AuthResult()
	}
	return out
}

// span is the bytes from start to end, end excluded.
func span(start, end int) item.Range {
	return item.Range{Offset: int64(start), Length: int64(end - start)}
}
