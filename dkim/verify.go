package dkim

import (
	"context"
	"crypto"
	_ "crypto/sha1" // for rsa-sha1, when allowed
	_ "crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxSignatureBytes = 4096

// Verify checks every DKIM-Signature of a message, given as the bytes received:
// nothing is re-serialised before hashing, and a bare LF counts as the CRLF it
// would be on the wire. The results are in the order of the fields, and empty
// for an unsigned message. A message with more header fields than the limit
// gives one neutral result. The error is only that of ctx.
//
// By default a signature does not pass when l= leaves body content unsigned,
// when a From field is not covered, or when it uses rsa-sha1; see the Allow
// options.
func Verify(ctx context.Context, msg []byte, opts ...Option) ([]Result, error) {
	c := newConfig(opts)
	m, ok := splitMessage(msg, c.limits.MaxHeaderFields)
	if !ok {
		return []Result{{Status: StatusNeutral, Reason: ReasonTooManyHeaders, Detail: "too many header fields",
			HeaderName: "DKIM-Signature", Timing: TimeValid, BodyLength: -1}}, nil
	}
	v := &verifier{config: c, m: m}
	out := []Result{}
	for index, at := range m.byName["dkim-signature"] {
		r := Result{HeaderName: "DKIM-Signature", Index: index, Timing: TimeValid, BodyLength: -1,
			Header: Range{m.fields[at].start, m.fields[at].end}}
		if c.limits.MaxSignatures >= 0 && index >= c.limits.MaxSignatures {
			r.fail(StatusNeutral, ReasonTooManySignatures, "not examined")
		} else {
			v.signature(ctx, &r, at, false)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (r *Result) fail(s Status, why Reason, detail string) {
	r.Status, r.Reason, r.Detail = s, why, detail
}

type bodyKey struct {
	c     Canonicalization
	hash  crypto.Hash
	limit int64
}

type bodyHash struct {
	sum           []byte
	total, hashed int64
	until         int
}

type verifier struct {
	*config
	m      *message
	bodies map[bodyKey]bodyHash
}

// body hashes the canonical body once for each way it is asked for.
func (v *verifier) body(k bodyKey) bodyHash {
	if b, ok := v.bodies[k]; ok {
		return b
	}
	b := hashBody(v.m.data[v.m.body:], k)
	if v.bodies == nil {
		v.bodies = map[bodyKey]bodyHash{}
	}
	v.bodies[k] = b
	return b
}

func hashBody(body []byte, k bodyKey) bodyHash {
	s := bodySink{h: k.hash.New(), limit: k.limit}
	canonicalBody(&s, body, k.c)
	b := bodyHash{s.h.Sum(nil), s.total, s.hashed, s.coveredUntil}
	if k.limit < 0 {
		b.until = len(body)
	}
	return b
}

// signatureHash hashes the covered fields and then the signature field with its
// b= value emptied and no line ending (RFC 6376 section 3.7).
func signatureHash(m *message, h crypto.Hash, picked []int, own []byte, c Canonicalization) []byte {
	d := h.New()
	var buf []byte
	for _, i := range picked {
		buf = appendHeader(buf[:0], m.raw(i), c)
		d.Write(buf)
	}
	buf = appendHeader(buf[:0], own, c)
	d.Write(buf[:len(buf)-2])
	return d.Sum(nil)
}

// emptied returns the field without the value of its b= tag.
func emptied(raw []byte, valueAt int, b Tag) []byte {
	raw = trimEOL(raw)
	out := make([]byte, 0, len(raw))
	out = append(out, raw[:valueAt+b.start]...)
	return append(out, raw[valueAt+b.end:]...)
}

func (t Tags) find(name string) (Tag, bool) {
	for _, tag := range t {
		if tag.Name == name {
			return tag, true
		}
	}
	return Tag{}, false
}

func tagFailure(r *Result, err error) {
	if errors.Is(err, ErrDuplicateTag) {
		r.fail(StatusNeutral, ReasonDuplicateTag, "a tag appears twice")
	} else {
		r.fail(StatusNeutral, ReasonMalformedSignature, "malformed tag list")
	}
}

func decimal(s string) (int64, bool) {
	if s == "" || len(s) > 76 || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n > 1<<60 {
		n = 1 << 60 // beyond any body or date
	}
	return n, true
}

// isDomain reports a name made of plain ASCII labels.
func isDomain(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// identityInDomain returns the part of i= after the last "@" when it is d or a
// subdomain of it.
func identityInDomain(identity, d string) (domain string, ok bool) {
	i := strings.LastIndexByte(identity, '@')
	if i < 0 {
		return "", false
	}
	domain = lower(identity[i+1:])
	d = lower(d)
	return domain, domain == d || strings.HasSuffix(domain, "."+d) && isDomain(domain)
}

// qpDecode decodes dkim-quoted-printable (RFC 6376 section 2.11).
func qpDecode(s string) string {
	s = stripFWS(s)
	if !strings.Contains(s, "=") {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '=' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b = append(b, byte(n))
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

func hint(b string) string { return b[:min(len(b), 8)] }

// signature verifies the DKIM-Signature, or with arc the ARC-Message-Signature,
// that is field at.
func (v *verifier) signature(ctx context.Context, r *Result, at int, arc bool) {
	raw := v.m.raw(at)
	value, valueAt := v.m.value(at)
	tags, err := ParseTags(value)
	if err != nil {
		tagFailure(r, err)
		return
	}
	get := func(n string) string { s, _ := tags.Get(n); return s }
	r.Domain, r.Selector = get("d"), get("s")
	bTag, _ := tags.find("b")
	b64 := stripFWS(bTag.Value)
	r.Hint = hint(b64)
	if i, ok := tags.Get("i"); ok && !arc {
		r.Identity = qpDecode(i)
	}
	required := []string{"v", "a", "b", "bh", "d", "h", "s"}
	if arc {
		required = []string{"a", "b", "bh", "d", "h", "i", "s"}
	}
	for _, n := range required {
		if _, ok := tags.Get(n); !ok {
			r.fail(StatusNeutral, ReasonMissingTag, "no "+n+"= tag")
			return
		}
	}
	if !arc && get("v") != "1" {
		r.fail(StatusNeutral, ReasonUnsupportedVersion, "v= is not 1")
		return
	}
	var h crypto.Hash
	switch a := Algorithm(get("a")); a {
	case RSASHA256, Ed25519SHA256:
		r.Algorithm, h = a, crypto.SHA256
	case RSASHA1:
		r.Algorithm, h = a, crypto.SHA1
		r.Warnings |= WarnWeakAlgorithm
	default:
		r.fail(StatusNeutral, ReasonUnsupportedAlgorithm, "unknown a= algorithm")
		return
	}
	hc, bc := Simple, Simple
	if arc {
		// The tag may be left out; signers in use mean relaxed by that.
		hc, bc = Relaxed, Relaxed
	}
	if c, ok := tags.Get("c"); ok {
		head, body, both := strings.Cut(c, "/")
		hc, bc = Canonicalization(head), Simple
		if both {
			bc = Canonicalization(body)
		}
	}
	if hc != Simple && hc != Relaxed || bc != Simple && bc != Relaxed {
		r.fail(StatusNeutral, ReasonUnsupportedCanonicalization, "unknown c= canonicalisation")
		return
	}
	r.HeaderCanonicalization, r.BodyCanonicalization = hc, bc
	if q, ok := tags.Get("q"); ok && !slices.Contains(strings.Split(stripFWS(q), ":"), "dns/txt") {
		r.fail(StatusNeutral, ReasonUnsupportedQueryMethod, "q= does not offer dns/txt")
		return
	}
	if !isDomain(r.Domain) || !isDomain(r.Selector) {
		r.fail(StatusNeutral, ReasonInvalidDomain, "d= or s= is not a domain name")
		return
	}
	list := stripFWS(get("h"))
	if v.limits.MaxSignedHeaders >= 0 && strings.Count(list, ":") >= v.limits.MaxSignedHeaders {
		r.fail(StatusNeutral, ReasonInvalidTagValue, "h= names too many fields")
		return
	}
	names := strings.Split(list, ":")
	if arc {
		// RFC 8617 section 4.1.2 sets no fields a message signature must cover,
		// and signers in use write empty names, which select nothing.
		names = slices.DeleteFunc(names, func(n string) bool { return n == "" })
	}
	r.SignedHeaders = names
	signsFrom := false
	for _, n := range names {
		switch {
		case n == "":
			r.fail(StatusNeutral, ReasonInvalidTagValue, "h= has an empty name")
			return
		case strings.EqualFold(n, "from"):
			signsFrom = true
		case arc && lower(n) == "arc-seal":
			r.fail(StatusNeutral, ReasonForbiddenHeader, "h= names ARC-Seal")
			return
		}
	}
	if !signsFrom && !arc {
		r.fail(StatusNeutral, ReasonFromNotSigned, "h= does not name From")
		return
	}
	identityDomain := ""
	if _, ok := tags.Get("i"); ok && !arc {
		if identityDomain, ok = identityInDomain(r.Identity, r.Domain); !ok {
			r.fail(StatusNeutral, ReasonIdentityNotInDomain, "i= is outside d=")
			return
		}
	}
	numbers := map[string]int64{}
	for _, n := range []string{"l", "t", "x"} {
		if s, ok := tags.Get(n); ok {
			num, ok := decimal(s)
			if !ok {
				r.fail(StatusNeutral, ReasonInvalidTagValue, n+"= is not a number")
				return
			}
			numbers[n] = num
		}
	}
	t, hasT := numbers["t"]
	x, hasX := numbers["x"]
	if hasT {
		r.SignedAt = time.Unix(t, 0).UTC()
	}
	if hasX {
		r.Expires = time.Unix(x, 0).UTC()
	} else {
		r.Warnings |= WarnNoExpiry
	}
	if hasT && hasX && x <= t {
		r.fail(StatusNeutral, ReasonInvalidTagValue, "x= is not after t=")
		return
	}
	var sig, wantBody []byte
	if len(b64) <= base64.StdEncoding.EncodedLen(maxSignatureBytes) {
		sig, err = base64.StdEncoding.DecodeString(b64)
	}
	if err != nil || len(sig) == 0 || len(sig) > maxSignatureBytes {
		r.fail(StatusNeutral, ReasonMalformedSignature, "b= is not a signature")
		return
	}
	if wantBody, err = base64.StdEncoding.DecodeString(stripFWS(get("bh"))); err != nil || len(wantBody) != h.Size() {
		r.fail(StatusNeutral, ReasonMalformedSignature, "bh= is not a hash")
		return
	}

	// What is covered.
	limit := int64(-1)
	if l, ok := numbers["l"]; ok {
		limit, r.BodyLength = l, l
		r.Warnings |= WarnBodyLengthLimit
	}
	picked, over, unsigned := v.m.selection(names, at)
	r.OversignedHeaders, r.UnsignedHeaders = over, unsigned
	if unsigned != nil {
		r.Warnings |= WarnUnsignedHeaderInstances
	}
	for _, i := range picked {
		r.CoveredHeaders = append(r.CoveredHeaders, Range{v.m.fields[i].start, v.m.fields[i].end})
	}
	body := v.body(bodyKey{bc, h, limit})
	r.BodyBytes, r.UnsignedContent = body.hashed, limit >= 0 && body.total > limit
	r.CoveredBody = Range{v.m.body, v.m.body + body.until}

	now := v.now()
	if hasT && r.SignedAt.After(now.Add(v.skew)) {
		r.Timing = TimeNotYetValid
		r.Warnings |= WarnSignedInFuture
	}
	if hasX && now.After(r.Expires) {
		r.Timing = TimeExpired
		r.fail(StatusFail, ReasonExpired, "x= is past")
		return
	}
	if r.Algorithm == RSASHA1 && (arc || !v.allowSHA1) {
		r.fail(StatusFail, ReasonSHA1Refused, "rsa-sha1 is not accepted")
		return
	}

	keys := v.keys(ctx, r, h, identityDomain)
	if keys == nil {
		return
	}
	if limit > body.total {
		r.fail(StatusFail, ReasonBodyLengthExceedsBody, "l= is larger than the body")
		return
	}
	if subtle.ConstantTimeCompare(body.sum, wantBody) != 1 {
		r.fail(StatusFail, ReasonBodyHashMismatch, "the body was changed")
		return
	}
	digest := signatureHash(v.m, h, picked, emptied(raw, valueAt, bTag), hc)
	for _, k := range keys {
		r.KeyBits = k.Bits
		if k.Testing {
			r.Warnings |= WarnTestingKey
		}
		if k.Type == "rsa" && k.Bits < 2048 {
			r.Warnings |= WarnWeakKey
		}
		if !verifyDigest(k.key, h, digest, sig) {
			continue
		}
		switch {
		case r.UnsignedContent && !v.allowBodyLength:
			r.fail(StatusFail, ReasonBodyLengthLimited, "content after l= is not signed")
		case !arc && !v.allowUnsignedFrom && slices.Contains(unsigned, "from"):
			r.fail(StatusFail, ReasonUnsignedFromHeader, "a From field is not signed")
		default:
			r.Status, r.Reason = StatusPass, ReasonNone
		}
		return
	}
	r.fail(StatusFail, ReasonSignatureMismatch, "the signature does not match")
}

// keys looks up the records at s._domainkey.d and returns those that may check
// this signature. When there is none it fails r with the first record's trouble.
func (v *verifier) keys(ctx context.Context, r *Result, h crypto.Hash, identityDomain string) []KeyRecord {
	records, err := v.resolver.LookupTXT(ctx, r.Selector+"._domainkey."+r.Domain)
	if err != nil {
		if isNotFound(err) {
			r.fail(StatusPermError, ReasonKeyNotFound, "no key record")
		} else {
			r.fail(StatusTempError, ReasonDNSTemporaryFailure, "the key lookup failed")
		}
		return nil
	}
	if len(records) == 0 {
		r.fail(StatusPermError, ReasonKeyNotFound, "no key record")
		return nil
	}
	var usable []KeyRecord
	var first Result
	refuse := func(s Status, why Reason, detail string) {
		if first.Status == "" {
			first.fail(s, why, detail)
		}
	}
	hashName := "sha256"
	if h == crypto.SHA1 {
		hashName = "sha1"
	}
	// A name with very many records is not worth trying them all.
	for _, text := range records[:min(len(records), 10)] {
		k, err := ParseKeyRecord(text)
		if err != nil {
			refuse(StatusPermError, ReasonKeyRecordInvalid, err.Error())
			continue
		}
		r.KeyBits = k.Bits
		wantType := "rsa"
		if r.Algorithm == Ed25519SHA256 {
			wantType = "ed25519"
		}
		switch {
		case k.Type != wantType:
			refuse(StatusPermError, ReasonKeyAlgorithmMismatch, "the key is of another type")
		case k.Revoked:
			refuse(StatusFail, ReasonKeyRevoked, "the key is revoked")
		case k.HashAlgorithms != nil && !slices.Contains(k.HashAlgorithms, hashName):
			refuse(StatusPermError, ReasonKeyAlgorithmMismatch, "h= of the key does not allow the hash")
		case !k.AppliesToEmail():
			refuse(StatusPermError, ReasonServiceTypeMismatch, "the key is not for mail")
		case k.Strict && identityDomain != "" && identityDomain != lower(r.Domain):
			refuse(StatusFail, ReasonStrictIdentityMismatch, "the key requires i= to be in d= itself")
		case k.Type == "rsa" && k.Bits < v.minBits:
			refuse(StatusFail, ReasonKeyTooWeak, "the RSA key is too short")
		default:
			usable = append(usable, k)
		}
	}
	if usable == nil {
		r.fail(first.Status, first.Reason, first.Detail)
	}
	return usable
}
